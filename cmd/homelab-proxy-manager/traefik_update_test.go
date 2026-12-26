package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/apply"
	"github.com/mitto98/homelab-proxy-manager/internal/lock"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
	"github.com/mitto98/homelab-proxy-manager/internal/traefik"
	"github.com/mitto98/homelab-proxy-manager/internal/traefikupdate"
)

func TestTraefikUpdateSupported(t *testing.T) {
	for _, tc := range []struct {
		name    string
		enabled string
		bin     string
		bundled bool
		arch    string
		want    bool
	}{
		{"amd64", "1", "/usr/local/bin/traefik", false, "amd64", true},
		{"arm64", "1", "/usr/local/bin/traefik", false, "arm64", true},
		{"not enabled", "", "/usr/local/bin/traefik", false, "amd64", false},
		{"disabled", "0", "/usr/local/bin/traefik", false, "amd64", false},
		{"only 1 enables", "true", "/usr/local/bin/traefik", false, "amd64", false},
		{"no TRAEFIK_BIN", "1", "", false, "amd64", false},
		{"bundled (s6)", "1", "/usr/local/bin/traefik", true, "amd64", false},
		{"32-bit arm", "1", "/usr/local/bin/traefik", false, "arm", false},
		{"386", "1", "/usr/local/bin/traefik", false, "386", false},
		{"riscv64", "1", "/usr/local/bin/traefik", false, "riscv64", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{"HPM_TRAEFIK_UPDATE": tc.enabled, "TRAEFIK_BIN": tc.bin}
			got := traefikUpdateSupported(func(k string) string { return env[k] }, tc.bundled, tc.arch)
			if got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// fakeTraefikBin writes an executable script that reports version when asked.
func fakeTraefikBin(t *testing.T, path, version string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf("#!/bin/sh\nif [ \"$1\" = version ]; then echo 'Version:      %s'; exit 0; fi\necho \"pid=$$ args=$*\"\n", version)
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

type execCall struct {
	path      string
	argv, env []string
}

// execHarness records what would replace the process.
func execHarness(t *testing.T, dataDir string) (*harness, *[]execCall) {
	h := newHarness(t, dataDir)
	calls := &[]execCall{}
	h.c.exec = func(path string, argv, env []string) error {
		*calls = append(*calls, execCall{path, slices.Clone(argv), slices.Clone(env)})
		return nil
	}
	return h, calls
}

func TestRunTraefikExecsTheInstalledBinary(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "traefik")
	fakeTraefikBin(t, bin, "3.7.19")
	t.Setenv("TRAEFIK_BIN", bin)
	t.Setenv("HPM_TEST_MARKER", "kept as it is = yes")

	for _, args := range [][]string{
		nil,
		{"--configFile=/var/lib/homelab-proxy-manager/traefik.yml"},
		{"--help"},
		{"-h"},
		{"--", "--log.level=DEBUG", "a b", "", "version", "--force"},
	} {
		h, calls := execHarness(t, t.TempDir())
		env := os.Environ()
		code := h.c.execute(append([]string{"run-traefik"}, args...))
		if code != exitOK || len(*calls) != 1 {
			t.Fatalf("%q: code=%d calls=%d stderr=%q", args, code, len(*calls), h.err)
		}
		got := (*calls)[0]
		if got.path != bin {
			t.Errorf("%q: path = %q, want %q", args, got.path, bin)
		}
		if want := append([]string{bin}, args...); !slices.Equal(got.argv, want) {
			t.Errorf("argv = %q, want %q", got.argv, want)
		}
		if !slices.Equal(got.env, env) {
			t.Errorf("%q: environment changed", args)
		}
		if h.served != 0 {
			t.Errorf("%q: serve ran", args)
		}
	}
}

// Needs traefikupdate.Select: the download named by "active" is newer.
func TestRunTraefikExecsANewerDownload(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "traefik")
	fakeTraefikBin(t, bin, "3.7.19")
	t.Setenv("TRAEFIK_BIN", bin)
	data := t.TempDir()
	download := traefikupdate.BinaryPath(data, "3.8.0")
	fakeTraefikBin(t, download, "3.8.0")
	if err := os.WriteFile(filepath.Join(data, traefikupdate.Dir, traefikupdate.ActiveFile), []byte("3.8.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	h, calls := execHarness(t, data)
	if code := h.c.execute([]string{"run-traefik", "--configFile=x"}); code != exitOK || len(*calls) != 1 {
		t.Fatalf("code=%d calls=%d stderr=%q", code, len(*calls), h.err)
	}
	got := (*calls)[0]
	if got.path != download || !slices.Equal(got.argv, []string{download, "--configFile=x"}) {
		t.Errorf("exec %q %q, want the download %q", got.path, got.argv, download)
	}
}

func TestRunTraefikWithoutTraefikBin(t *testing.T) {
	t.Setenv("TRAEFIK_BIN", "")
	h, calls := execHarness(t, t.TempDir())
	code := h.c.execute([]string{"run-traefik", "--configFile=x"})
	if code != exitError || len(*calls) != 0 {
		t.Fatalf("code=%d calls=%d stderr=%q", code, len(*calls), h.err)
	}
	if !strings.Contains(h.err.String(), "TRAEFIK_BIN") {
		t.Errorf("stderr = %q, want it to name TRAEFIK_BIN", h.err)
	}
}

func TestRunTraefikExecFailure(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "traefik")
	fakeTraefikBin(t, bin, "3.7.19")
	t.Setenv("TRAEFIK_BIN", bin)
	h := newHarness(t, t.TempDir())
	h.c.exec = func(string, []string, []string) error { return errors.New("exec format error") }
	if code := h.c.execute([]string{"run-traefik"}); code != exitError || !strings.Contains(h.err.String(), "exec format error") {
		t.Fatalf("code=%d stderr=%q", code, h.err)
	}
}

func TestRunTraefikTouchesNeitherDatabaseNorLock(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "traefik")
	fakeTraefikBin(t, bin, "3.7.19")
	t.Setenv("TRAEFIK_BIN", bin)

	data := t.TempDir()
	h, calls := execHarness(t, data)
	if code := h.c.execute([]string{"run-traefik"}); code != exitOK || len(*calls) != 1 {
		t.Fatalf("code=%d calls=%d stderr=%q", code, len(*calls), h.err)
	}
	if entries, err := os.ReadDir(data); err != nil || len(entries) != 0 {
		t.Errorf("data directory: %v %v, want it left empty", entries, err)
	}

	// The running Panel holds the lock: Traefik still starts.
	lk, err := lock.Acquire(data)
	if err != nil {
		t.Fatal(err)
	}
	defer lk.Close()
	h, calls = execHarness(t, data)
	if code := h.c.execute([]string{"run-traefik"}); code != exitOK || len(*calls) != 1 {
		t.Fatalf("with the lock held: code=%d calls=%d stderr=%q", code, len(*calls), h.err)
	}
}

func TestUsageListsRunTraefik(t *testing.T) {
	h := newHarness(t, t.TempDir())
	if code := h.c.execute([]string{"help"}); code != exitOK || !strings.Contains(h.out.String(), "run-traefik") {
		t.Fatalf("help: %d %q", code, h.out)
	}
}

// main wires the real exec: the process itself becomes Traefik. The test binary
// runs itself to have a main to replace.
func TestRunTraefikReplacesTheProcess(t *testing.T) {
	if os.Getenv("HPM_TEST_MAIN") == "1" {
		os.Args = []string{"homelab-proxy-manager", "run-traefik", "--configFile=x"}
		main()
		return
	}
	bin := filepath.Join(t.TempDir(), "traefik")
	fakeTraefikBin(t, bin, "3.7.19")
	cmd := exec.Command(os.Args[0], "-test.run=^TestRunTraefikReplacesTheProcess$")
	cmd.Env = append(os.Environ(), "HPM_TEST_MAIN=1", "TRAEFIK_BIN="+bin, "HPM_DATA_DIR="+t.TempDir())
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if want := fmt.Sprintf("pid=%d args=--configFile=x\n", cmd.Process.Pid); string(out) != want {
		t.Errorf("output = %q, want %q (same process)", out, want)
	}
}

// startPanel runs serve until the test ends and returns a way to send signed-in
// requests to it, answering the status and the decoded body.
func startPanel(t *testing.T, dataDir string) (send func(method, path, body string) (int, map[string]any)) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	t.Setenv("HPM_DATA_DIR", dataDir)
	t.Setenv("HPM_LISTEN", addr)
	t.Setenv("HPM_TRAEFIK_CONTROLLER", "none")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("serve: %v", err)
			}
		case <-time.After(20 * time.Second):
			t.Error("serve did not stop")
		}
	})

	base := "http://" + addr
	var res *http.Response
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		res, err = http.Post(base+"/api/setup", "application/json",
			strings.NewReader(`{"username":"admin","password":"correct horse"}`))
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("Panel did not start: %v", err)
		}
	}
	res.Body.Close()
	if res.StatusCode != http.StatusCreated || len(res.Cookies()) == 0 {
		t.Fatalf("setup: %d", res.StatusCode)
	}
	cookie := res.Cookies()[0]

	return func(method, path, body string) (int, map[string]any) {
		t.Helper()
		req, _ := http.NewRequest(method, base+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(cookie)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out map[string]any
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			t.Fatalf("%s %s: %d %v", method, path, res.StatusCode, err)
		}
		return res.StatusCode, out
	}
}

func TestServeBuildsTheUpdaterOnlyWhenSupported(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "traefik")
	fakeTraefikBin(t, bin, "3.7.19")
	for _, tc := range []struct {
		name, enabled string
		want          bool
	}{
		{"package install", "1", runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64"},
		{"not enabled", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HPM_TRAEFIK_UPDATE", tc.enabled)
			t.Setenv("TRAEFIK_BIN", bin)
			send := startPanel(t, t.TempDir())
			code, got := send("GET", "/api/system/traefik-update", "")
			if code != 200 || got["supported"] != tc.want {
				t.Errorf("%d supported = %v, want %v (%v)", code, got["supported"], tc.want, got)
			}
		})
	}
}

// The whole wiring: serve runs the Updater's loop and downloads from
// HPM_TRAEFIK_DOWNLOAD. The download is missing, so the update ends as failed.
// Needs internal/traefikupdate.
func TestServeRunsTheUpdater(t *testing.T) {
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("updating Traefik is unsupported on " + runtime.GOARCH)
	}
	traefikAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/version" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"Version":"3.7.19"}`)
	}))
	defer traefikAPI.Close()
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/repos/traefik/traefik/") {
			fmt.Fprint(w, `[{"tag_name":"v3.8.0"}]`)
			return
		}
		fmt.Fprint(w, `[]`)
	}))
	defer github.Close()
	var mu sync.Mutex
	var downloads []string
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		downloads = append(downloads, r.URL.Path)
		mu.Unlock()
		http.NotFound(w, r)
	}))
	defer mirror.Close()

	bin := filepath.Join(t.TempDir(), "traefik")
	fakeTraefikBin(t, bin, "3.7.19")
	t.Setenv("HPM_TRAEFIK_UPDATE", "1")
	t.Setenv("TRAEFIK_BIN", bin)
	t.Setenv("HPM_TRAEFIK_DOWNLOAD", mirror.URL)
	t.Setenv("HPM_UPDATE_API", github.URL)

	// Point the Panel at the fake Traefik API.
	data := t.TempDir()
	st, err := store.Open(t.Context(), filepath.Join(data, "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	settings, err := st.GetSettings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	settings.APIPort = traefikAPI.Listener.Addr().(*net.TCPAddr).Port
	if err := st.UpdateSettings(t.Context(), settings); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	send := startPanel(t, data)
	deadline := time.Now().Add(20 * time.Second)
	// 409 until the first release check has answered.
	for {
		code, got := send("POST", "/api/system/traefik-update", `{"version":"3.8.0"}`)
		if code == http.StatusAccepted {
			break
		}
		if code != http.StatusConflict || time.Now().After(deadline) {
			t.Fatalf("start: %d %v", code, got)
		}
		time.Sleep(50 * time.Millisecond)
	}
	for {
		_, got := send("GET", "/api/system/traefik-update", "")
		if got["phase"] == "failed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("state = %v, want the missing download to fail the update", got)
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(downloads) == 0 || !strings.HasPrefix(downloads[0], "/v3.8.0/") {
		t.Errorf("requests to HPM_TRAEFIK_DOWNLOAD = %q", downloads)
	}
}

// Under systemd the Panel restarts Traefik by replacing traefik.yml, which the path
// unit watches. A switch left behind by an earlier process makes serve do one.
func TestServeRestartsTraefikThroughItsConfigFile(t *testing.T) {
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("updating Traefik is unsupported on " + runtime.GOARCH)
	}
	traefikAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"Version":"3.8.0"}`)
	}))
	defer traefikAPI.Close()
	github := httptest.NewServer(http.NotFoundHandler())
	defer github.Close()
	bin := filepath.Join(t.TempDir(), "traefik")
	fakeTraefikBin(t, bin, "3.7.19")
	t.Setenv("HPM_TRAEFIK_UPDATE", "1")
	t.Setenv("TRAEFIK_BIN", bin)
	t.Setenv("HPM_UPDATE_API", github.URL)

	data := t.TempDir()
	st, err := store.Open(t.Context(), filepath.Join(data, "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	settings, err := st.GetSettings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	settings.APIPort = traefikAPI.Listener.Addr().(*net.TCPAddr).Port
	if err := st.UpdateSettings(t.Context(), settings); err != nil {
		t.Fatal(err)
	}
	// Write traefik.yml as serve will, so that its own start leaves the file alone.
	applier, err := apply.New(st, traefik.None{}, data)
	if err != nil {
		t.Fatal(err)
	}
	if err := applier.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if res, err := applier.Apply(t.Context(), nil); err != nil || res.StaticChanged {
		t.Fatalf("a second start would rewrite traefik.yml: %+v, %v", res, err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(filepath.Join(data, apply.StaticFile))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(data, traefikupdate.Dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, traefikupdate.JournalFile),
		[]byte(`{"phase":"restarting","action":"update","from":"3.7.19","to":"3.8.0"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	send := startPanel(t, data)
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		_, got := send("GET", "/api/system/traefik-update", "")
		if got["phase"] == "done" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("state = %v, want done", got)
		}
	}
	after, err := os.Stat(filepath.Join(data, apply.StaticFile))
	if err != nil || os.SameFile(before, after) {
		t.Errorf("traefik.yml was not replaced (%v), so systemd would not restart Traefik", err)
	}
}
