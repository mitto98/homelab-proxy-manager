package traefikupdate_test

import (
	"archive/tar"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tu "github.com/mitto98/homelab-proxy-manager/internal/traefikupdate"
)

// failTimeout is how long the tests of a Traefik that does not come up wait.
const failTimeout = 700 * time.Millisecond

func TestFresh(t *testing.T) {
	e := newEnv(t, "3.7.19")
	r := e.start()
	s := r.Status()
	wantStatus(t, s, tu.Idle, tu.ActionUpdate, "", "")
	wantRevert(t, s, "", "")
	if err := r.Revert(); !errors.Is(err, tu.ErrNothingToRevert) {
		t.Errorf("Revert = %v, want ErrNothingToRevert", err)
	}
}

func TestUpdateRefuses(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "3.9.0")
	u := tu.New(e.cfg)
	refuse := func(version string, want error) {
		t.Helper()
		if err := u.Update(ctx, version); !errors.Is(err, want) {
			t.Errorf("Update(%q) = %v, want %v", version, err, want)
		}
		if p := u.Status().Phase; p != tu.Idle {
			t.Errorf("Update(%q) left phase %q", version, p)
		}
	}
	malformed := []string{"", "3", "3.10", "v3.10.0", "../x", "3.10.0/../x", "../3.10.0", "3.10.0\n", " 3.10.0", "3.010.0", "latest", "2.11.0", "4.0.0"}
	for _, v := range malformed {
		refuse(v, tu.ErrVersion)
	}
	for _, v := range []string{"3.9.0", "3.8.9", "3.9.0-rc.1"} {
		refuse(v, tu.ErrVersion) // not newer than the running one
	}
	e.set(func() {
		e.onRunning = func(context.Context) (string, error) { return "", errors.New("connection refused") }
	})
	refuse("3.10.0", tu.ErrUnreachable)
	refuse("3.8.0", tu.ErrUnreachable) // unreachable comes before "not newer"
	for _, v := range malformed {
		refuse(v, tu.ErrVersion) // the shape is checked before Running
	}
	if n := e.requestCount(); n != 0 {
		t.Errorf("%d downloads for refused versions", n)
	}
}

func TestBusy(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "3.9.0")
	u := tu.New(e.cfg) // no Run: the job stays where Update put it
	if err := u.Update(ctx, "3.10.0"); err != nil {
		t.Fatalf("Update: %v", err)
	}
	wantStatus(t, u.Status(), tu.Downloading, tu.ActionUpdate, "3.9.0", "3.10.0")
	e.set(func() {
		e.onRunning = func(context.Context) (string, error) { return "", errors.New("connection refused") }
	})
	for _, v := range []string{"3.10.0", "3.11.0", "../x", "4.0.0"} {
		if err := u.Update(ctx, v); !errors.Is(err, tu.ErrBusy) {
			t.Errorf("Update(%q) while running = %v, want ErrBusy", v, err)
		}
	}
	if err := u.Revert(); !errors.Is(err, tu.ErrBusy) {
		t.Errorf("Revert while running = %v, want ErrBusy", err)
	}
}

func TestConcurrentUpdate(t *testing.T) {
	e := newEnv(t, "3.7.19")
	e.set(func() {
		e.onRunning = func(context.Context) (string, error) {
			time.Sleep(20 * time.Millisecond) // every caller is inside Update at once
			return "3.7.19", nil
		}
	})
	u := tu.New(e.cfg)
	errs := make([]error, 8)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() {
			errs[i] = u.Update(context.Background(), "3.8.0")
			u.Status()
		})
	}
	wg.Wait()
	won := 0
	for _, err := range errs {
		if err == nil {
			won++
		} else if !errors.Is(err, tu.ErrBusy) {
			t.Errorf("Update = %v, want ErrBusy", err)
		}
	}
	if won != 1 {
		t.Errorf("%d calls won, want exactly 1", won)
	}
}

func TestUpdate(t *testing.T) {
	e := newEnv(t, "3.7.19")
	e.publish("3.8.0")
	original, err := os.ReadFile(e.installed)
	if err != nil {
		t.Fatal(err)
	}
	gateFile := filepath.Join(t.TempDir(), "gate")
	write(t, gateFile, "", 0o644)
	t.Cleanup(func() { os.Remove(gateFile) })
	e.serveRelease("3.8.0", tarball(t,
		entry{name: "../evil", body: "x"},
		entry{name: "LICENSE.md", body: "MIT"},
		entry{name: "traefik", body: scriptWith("while [ -e '"+gateFile+"' ]; do sleep 0.01; done\n", "3.8.0")}))

	download, restart := newGate(t), newGate(t)
	var mu sync.Mutex
	var agents []string
	var atRestart string
	polls := 0
	e.set(func() {
		e.onRequest = func(_ http.ResponseWriter, r *http.Request) bool {
			mu.Lock()
			agents = append(agents, r.UserAgent())
			mu.Unlock()
			download.wait(r.Context())
			return false
		}
		e.onRestart = func(ctx context.Context, _ int) error {
			mu.Lock()
			atRestart = e.active()
			mu.Unlock()
			return restart.wait(ctx)
		}
	})
	r := e.start()
	r.update("3.8.0")
	wantStatus(t, r.Status(), tu.Downloading, tu.ActionUpdate, "3.7.19", "3.8.0")

	await(t, "the download", download.reached)
	wantStatus(t, r.Status(), tu.Downloading, tu.ActionUpdate, "3.7.19", "3.8.0")
	download.release()

	waitFor(t, "phase verifying", func() bool { return r.Status().Phase == tu.Verifying })
	e.wantActive("")
	if n := e.restartCount(); n != 0 {
		t.Errorf("%d restarts before the binary was verified", n)
	}
	e.set(func() {
		e.onRunning = func(ctx context.Context) (string, error) {
			mu.Lock()
			polls++
			mu.Unlock()
			return e.selected(ctx)
		}
	})
	if err := os.Remove(gateFile); err != nil {
		t.Fatal(err)
	}

	await(t, "Restart", restart.reached)
	wantStatus(t, r.Status(), tu.Restarting, tu.ActionUpdate, "3.7.19", "3.8.0")
	restart.release()

	s := r.finish(tu.Done)
	wantStatus(t, s, tu.Done, tu.ActionUpdate, "3.7.19", "3.8.0")
	wantRevert(t, s, "3.7.19", "3.8.0")
	mu.Lock()
	defer mu.Unlock()
	if atRestart != "3.8.0\n" {
		t.Errorf("active at Restart = %q, want %q", atRestart, "3.8.0\n")
	}
	if polls < 3 {
		t.Errorf("done after %d polls, want at least 3", polls)
	}
	if n := e.restartCount(); n != 1 {
		t.Errorf("%d restarts, want 1", n)
	}
	want := []string{"/v3.8.0/traefik_v3.8.0_checksums.txt", "/v3.8.0/" + assetName("3.8.0", "amd64")}
	e.set(func() {
		got := slices.Clone(e.requests)
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("requests = %v, want %v", got, want)
		}
	})
	for _, a := range agents {
		if a != "homelab-proxy-manager" {
			t.Errorf("User-Agent = %q", a)
		}
	}
	e.wantActive("3.8.0\n")
	e.wantFiles("3.8.0")
	if _, err := os.Stat(filepath.Join(e.data, "evil")); err == nil {
		t.Error("an entry other than traefik was extracted")
	}
	if info, err := os.Stat(tu.BinaryPath(e.data, "3.8.0")); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("binary: %v, %v; want mode 0755", info, err)
	}
	if b, err := os.ReadFile(e.installed); err != nil || string(b) != string(original) {
		t.Errorf("the installed Traefik was written: %v", err)
	}
	if path, v := tu.Select(context.Background(), e.data, e.installed); path != tu.BinaryPath(e.data, "3.8.0") || v != "3.8.0" {
		t.Errorf("Select = %q, %q", path, v)
	}
}

func TestDownloadDefaults(t *testing.T) {
	e := newEnv(t, "3.7.19")
	e.cfg.Arch = ""
	arch := runtime.GOARCH
	tgz := tarball(t, entry{name: "traefik", body: script("3.8.0")})
	e.files["/v3.8.0/"+assetName("3.8.0", arch)] = tgz
	e.files["/v3.8.0/traefik_v3.8.0_checksums.txt"] = []byte(sum(tgz) + "  " + assetName("3.8.0", arch) + "\n")
	var mu sync.Mutex
	var deadlines []time.Time
	e.cfg.Client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		d, _ := r.Context().Deadline()
		mu.Lock()
		deadlines = append(deadlines, d)
		mu.Unlock()
		return http.DefaultTransport.RoundTrip(r)
	})}
	r := e.start()
	began := time.Now()
	r.update("3.8.0")
	r.finish(tu.Done)
	mu.Lock()
	defer mu.Unlock()
	if len(deadlines) != 2 {
		t.Fatalf("%d requests through Config.Client, want 2", len(deadlines))
	}
	for _, d := range deadlines {
		if d.IsZero() || d.After(time.Now().Add(15*time.Minute)) || d.Before(began.Add(time.Minute)) {
			t.Errorf("request deadline %v, want within 15 minutes", d)
		}
	}
	if deadlines[1].After(deadlines[0]) {
		t.Error("the 15 minutes are for both downloads together")
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Failures while downloading or verifying: active and Traefik are left alone.
func TestUpdateFailsBeforeRestart(t *testing.T) {
	const (
		tgzPath  = "/v3.8.0/traefik_v3.8.0_linux_amd64.tar.gz"
		sumsPath = "/v3.8.0/traefik_v3.8.0_checksums.txt"
		asset    = "traefik_v3.8.0_linux_amd64.tar.gz"
	)
	good := script("3.8.0")
	release := func(entries ...entry) func(*env) {
		return func(e *env) { e.serveRelease("3.8.0", tarball(e.t, entries...)) }
	}
	sums := func(f func(tgz []byte) string) func(*env) {
		return func(e *env) {
			e.publish("3.8.0")
			e.files[sumsPath] = []byte(f(e.files[tgzPath]))
		}
	}
	status := func(path string, code int) func(*env) {
		return func(e *env) {
			e.publish("3.8.0")
			e.onRequest = func(w http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path != path {
					return false
				}
				w.WriteHeader(code)
				w.Write(e.files[path]) // the right body does not make up for the status
				return true
			}
		}
	}
	for _, tc := range []struct {
		name  string
		setup func(*env)
	}{
		{"nothing published", func(*env) {}},
		{"checksums 404", status(sumsPath, http.StatusNotFound)},
		{"checksums 203", status(sumsPath, http.StatusNonAuthoritativeInfo)},
		{"tarball 404", status(tgzPath, http.StatusNotFound)},
		{"tarball 500", status(tgzPath, http.StatusInternalServerError)},
		{"tarball 203", status(tgzPath, http.StatusNonAuthoritativeInfo)},
		{"no checksum line", sums(func(b []byte) string {
			return sum(b) + "  " + assetName("3.8.0", "arm64") + "\n" + sum(b) + "  x" + asset + "\n" + sum(b) + "  " + asset + ".sig\n"
		})},
		{"wrong hash", sums(func([]byte) string { return sum([]byte("tampered")) + "  " + asset + "\n" })},
		{"checksums over 1 MiB", sums(func(b []byte) string {
			return strings.Repeat(strings.Repeat("0", 63)+"\n", 1<<14+1) + sum(b) + "  " + asset + "\n"
		})},
		{"not a tarball", func(e *env) { e.serveRelease("3.8.0", []byte("<html>")) }},
		{"no traefik in it", release(entry{name: "LICENSE.md", body: good})},
		{"traefik in a directory", release(entry{name: "dist/traefik", body: good})},
		{"traefik is a symlink", release(
			entry{name: "real", body: good},
			entry{name: "traefik", typ: tar.TypeSymlink, link: "real"})},
		{"traefik is a hard link", release(
			entry{name: "real", body: good},
			entry{name: "traefik", typ: tar.TypeLink, link: "real"})},
		{"traefik is a directory", release(entry{name: "traefik", typ: tar.TypeDir})},
		{"binary of another version", release(entry{name: "traefik", body: script("3.8.1")})},
		{"binary does not run", release(entry{name: "traefik", body: "#!/bin/sh\nexit 1\n"})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, "3.7.19")
			tc.setup(e)
			r := e.start()
			r.update("3.8.0")
			s := r.finish(tu.Failed)
			wantStatus(t, s, tu.Failed, tu.ActionUpdate, "3.7.19", "3.8.0")
			wantRevert(t, s, "", "")
			if n := e.restartCount(); n != 0 {
				t.Errorf("%d restarts, want none", n)
			}
			if _, err := os.Lstat(e.path(tu.ActiveFile)); err == nil && e.active() != "" {
				t.Errorf("active = %q, want untouched", e.active())
			}
			e.wantFiles()
			// The next attempt is possible.
			if err := r.Update(context.Background(), "3.8.0"); err != nil {
				t.Errorf("Update after a failure: %v", err)
			}
		})
	}
}

func TestRollback(t *testing.T) {
	for _, tc := range []struct {
		name string
		// fail makes 3.8.0 not come up.
		fail func(*env)
	}{
		{"does not answer", func(e *env) { e.broken["3.8.0"] = true }},
		{"answers another version", func(e *env) {
			e.onRunning = func(ctx context.Context) (string, error) {
				v, err := e.selected(ctx)
				if v == "3.8.0" {
					return "3.7.19", nil
				}
				return v, err
			}
		}},
		{"never three good polls in a row", func(e *env) {
			var mu sync.Mutex
			n := 0
			e.onRunning = func(ctx context.Context) (string, error) {
				v, err := e.selected(ctx)
				mu.Lock()
				defer mu.Unlock()
				if n++; v == "3.8.0" && n%3 == 0 {
					return "", errors.New("connection refused")
				}
				return v, err
			}
		}},
		{"Restart fails", func(e *env) {
			e.onRestart = func(_ context.Context, n int) error {
				if n == 1 {
					return errors.New("supervisor said no")
				}
				return nil
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, "3.7.19")
			e.cfg.Timeout = failTimeout
			e.publish("3.8.0")
			u := tu.New(e.cfg)
			// Update asks Running too: the hooks start once it has accepted.
			if err := u.Update(context.Background(), "3.8.0"); err != nil {
				t.Fatalf("Update: %v", err)
			}
			var mu sync.Mutex
			var phases []tu.Phase
			var actives []string
			e.set(func() {
				tc.fail(e)
				inner := e.onRestart
				e.onRestart = func(ctx context.Context, n int) error {
					mu.Lock()
					phases = append(phases, u.Status().Phase)
					actives = append(actives, e.active())
					mu.Unlock()
					if inner != nil {
						return inner(ctx, n)
					}
					return nil
				}
			})
			s := run(t, u).finish(tu.Failed)
			wantStatus(t, s, tu.Failed, tu.ActionUpdate, "3.7.19", "3.8.0")
			wantRevert(t, s, "", "")
			if strings.Contains(strings.ToLower(s.Error), "not answering") {
				t.Errorf("Error %q: the previous Traefik did come back", s.Error)
			}
			mu.Lock()
			defer mu.Unlock()
			if want := []tu.Phase{tu.Restarting, tu.RollingBack}; !slices.Equal(phases, want) {
				t.Errorf("phases at Restart = %v, want %v", phases, want)
			}
			if want := []string{"3.8.0\n", ""}; !slices.Equal(actives, want) {
				t.Errorf("active at Restart = %q, want %q", actives, want)
			}
			e.wantActive("")
			e.wantFiles()
		})
	}
}

func TestTwoGoodPollsThenThree(t *testing.T) {
	e := newEnv(t, "3.7.19")
	e.publish("3.8.0")
	u := tu.New(e.cfg)
	if err := u.Update(context.Background(), "3.8.0"); err != nil {
		t.Fatalf("Update: %v", err)
	}
	var mu sync.Mutex
	n := 0
	e.set(func() {
		e.onRunning = func(context.Context) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			if n++; n == 3 {
				return "", errors.New("connection refused")
			}
			return "3.8.0", nil
		}
	})
	run(t, u).finish(tu.Done)
	mu.Lock()
	defer mu.Unlock()
	if n < 6 {
		t.Errorf("done after %d polls, want 6: the count starts again after a failed poll", n)
	}
}

func TestRollbackFails(t *testing.T) {
	e := newEnv(t, "3.7.19")
	e.cfg.Timeout = failTimeout
	e.publish("3.8.0")
	r := e.start()
	r.update("3.8.0")
	e.set(func() {
		e.onRunning = func(context.Context) (string, error) { return "", errors.New("connection refused") }
	})
	s := r.finish(tu.Failed)
	contains(t, s.Error, "not answering")
	if n := e.restartCount(); n != 2 {
		t.Errorf("%d restarts, want 2", n)
	}
	e.wantActive("")
	e.wantFiles()
}

func TestRevert(t *testing.T) {
	e := newEnv(t, "3.7.19")
	r := e.start()
	e.updated(r, "3.8.0")

	down := true
	restart := newGate(t)
	e.set(func() {
		e.restarts = 0
		// Traefik is unreachable until it has been restarted.
		e.onRunning = func(ctx context.Context) (string, error) {
			e.mu.Lock()
			d := down
			e.mu.Unlock()
			if d {
				return "", errors.New("connection refused")
			}
			return e.selected(ctx)
		}
		e.onRestart = func(ctx context.Context, _ int) error {
			err := restart.wait(ctx)
			e.set(func() { down = false })
			return err
		}
	})
	if err := r.Revert(); err != nil {
		t.Fatalf("Revert: %v", err)
	}
	wantStatus(t, r.Status(), tu.Restarting, tu.ActionRevert, "3.8.0", "3.7.19")
	await(t, "Restart", restart.reached)
	e.wantActive("")
	for name, err := range map[string]error{"Revert": r.Revert(), "Update": r.Update(context.Background(), "3.9.0")} {
		if !errors.Is(err, tu.ErrBusy) {
			t.Errorf("%s during a revert = %v, want ErrBusy", name, err)
		}
	}
	restart.release()
	s := r.finish(tu.Done)
	wantStatus(t, s, tu.Done, tu.ActionRevert, "3.8.0", "3.7.19")
	wantRevert(t, s, "", "")
	e.wantActive("")
	if n := e.restartCount(); n != 1 {
		t.Errorf("%d restarts, want 1", n)
	}
	if err := r.Revert(); !errors.Is(err, tu.ErrNothingToRevert) {
		t.Errorf("second Revert = %v, want ErrNothingToRevert", err)
	}
	after := tu.New(e.cfg).Status()
	wantRevert(t, after, "", "")
}

func TestRevertToEarlierDownload(t *testing.T) {
	e := newEnv(t, "3.7.19")
	r := e.start()
	e.updated(r, "3.7.20")
	e.updated(r, "3.8.0")
	wantRevert(t, r.Status(), "3.7.20", "3.8.0")
	if err := r.Revert(); err != nil {
		t.Fatalf("Revert: %v", err)
	}
	wantStatus(t, r.finish(tu.Done), tu.Done, tu.ActionRevert, "3.8.0", "3.7.20")
	e.wantActive("3.7.20\n")
	if _, v := tu.Select(context.Background(), e.data, e.installed); v != "3.7.20" {
		t.Errorf("Select version = %q, want 3.7.20", v)
	}
}

func TestRevertToUpgradedInstalled(t *testing.T) {
	e := newEnv(t, "3.7.19")
	r := e.start()
	e.updated(r, "3.8.0")
	write(t, e.installed, script("3.7.25"), 0o755)
	if err := r.Revert(); err != nil {
		t.Fatalf("Revert: %v", err)
	}
	wantStatus(t, r.finish(tu.Done), tu.Done, tu.ActionRevert, "3.8.0", "3.7.25")
	e.wantActive("")
}

func TestRevertFails(t *testing.T) {
	e := newEnv(t, "3.7.19")
	e.cfg.Timeout = failTimeout
	r := e.start()
	e.updated(r, "3.8.0")
	var phases []tu.Phase
	e.set(func() {
		e.broken["3.7.19"] = true
		e.restarts = 0
		e.onRestart = func(context.Context, int) error {
			phase := r.Status().Phase
			e.set(func() { phases = append(phases, phase) })
			return nil
		}
	})
	if err := r.Revert(); err != nil {
		t.Fatalf("Revert: %v", err)
	}
	s := r.finish(tu.Failed)
	wantStatus(t, s, tu.Failed, tu.ActionRevert, "3.8.0", "3.7.19")
	e.wantActive("3.8.0\n")
	e.wantFiles("3.8.0")
	if s.RevertTo != "3.7.19" || s.RevertFrom != "3.8.0" {
		t.Errorf("revert target after a failed revert = %q from %q, want it kept", s.RevertTo, s.RevertFrom)
	}
	e.set(func() {
		if want := []tu.Phase{tu.Restarting, tu.RollingBack}; !slices.Equal(phases, want) {
			t.Errorf("phases at Restart = %v, want %v", phases, want)
		}
	})
}

func TestFailedUpdateKeepsRevertTarget(t *testing.T) {
	for _, tc := range []struct {
		name string
		fail func(*env)
	}{
		{"download", func(e *env) { delete(e.files, "/v3.8.0/"+assetName("3.8.0", "amd64")) }},
		{"rollback", func(e *env) { e.broken["3.8.0"] = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, "3.7.19")
			e.cfg.Timeout = 2 * time.Second
			r := e.start()
			e.updated(r, "3.7.20")
			e.updated(r, "3.7.21")
			e.publish("3.8.0")
			e.set(func() { tc.fail(e) })
			r.update("3.8.0")
			if to := r.Status().RevertTo; to != "" {
				t.Errorf("RevertTo = %q while an update runs, want empty", to)
			}
			wantRevert(t, r.finish(tu.Failed), "3.7.20", "3.7.21")
			e.wantActive("3.7.21\n")
			e.wantFiles("3.7.20", "3.7.21")
			wantRevert(t, tu.New(e.cfg).Status(), "3.7.20", "3.7.21")
			if err := r.Revert(); err != nil {
				t.Fatalf("Revert: %v", err)
			}
			r.finish(tu.Done)
			e.wantActive("3.7.20\n")
		})
	}
}

func TestPruning(t *testing.T) {
	e := newEnv(t, "3.7.19")
	r := e.start()
	e.updated(r, "3.7.20")
	e.updated(r, "3.7.21")
	for _, v := range []string{"3.0.0", "3.9.0-rc.1"} {
		write(t, tu.BinaryPath(e.data, v), script(v), 0o755)
	}
	e.publish("3.8.0")
	download := newGate(t)
	e.set(func() {
		e.onRequest = func(_ http.ResponseWriter, r *http.Request) bool {
			download.wait(r.Context())
			return false
		}
	})
	r.update("3.8.0")
	await(t, "the download", download.reached)
	for v, want := range map[string]bool{"3.0.0": false, "3.9.0-rc.1": false, "3.7.20": true, "3.7.21": true} {
		if e.has(v) != want {
			t.Errorf("while downloading, %s exists = %v, want %v", v, !want, want)
		}
	}
	download.release()
	wantRevert(t, r.finish(tu.Done), "3.7.21", "3.8.0")
	// 3.7.20 is neither active nor the revert target when the next one starts.
	e.updated(r, "3.8.1")
	e.wantFiles("3.7.21", "3.8.0", "3.8.1")
}

func TestRevertTargetSurvivesRestart(t *testing.T) {
	e := newEnv(t, "3.7.19")
	r := e.start()
	e.updated(r, "3.8.0")
	r.stop()
	r = e.start()
	wantRevert(t, r.Status(), "3.7.19", "3.8.0")
	if err := r.Revert(); err != nil {
		t.Fatalf("Revert: %v", err)
	}
	r.finish(tu.Done)
	e.wantActive("")
}

func TestRunStopsDuringDownload(t *testing.T) {
	e := newEnv(t, "3.7.19")
	e.publish("3.8.0")
	download := newGate(t)
	e.set(func() {
		e.onRequest = func(_ http.ResponseWriter, r *http.Request) bool {
			download.wait(r.Context())
			return true
		}
	})
	r := e.start()
	r.update("3.8.0")
	await(t, "the download", download.reached)
	r.stop() // bounded: fails when Run does not return
	e.wantActive("")
}

// A full disk or a damaged journal must not keep a broken Traefik running.
func TestRollbackWithoutJournal(t *testing.T) {
	e := newEnv(t, "3.7.19")
	e.cfg.Timeout = failTimeout
	r := e.start()
	e.publish("3.8.0")
	journal := filepath.Join(e.cfg.DataDir, tu.Dir, tu.JournalFile)
	e.set(func() {
		e.broken["3.8.0"] = true
		e.onRestart = func(_ context.Context, n int) error {
			if n == 1 { // a directory in the way: every later write of the journal fails
				if err := os.Remove(journal); err != nil {
					return err
				}
				return os.MkdirAll(filepath.Join(journal, "x"), 0o755)
			}
			return nil
		}
	})
	r.update("3.8.0")
	r.finish(tu.Failed)
	e.wantActive("")
}

// active names a download that does not run, so the installed Traefik does. A
// failed update must return to what ran, not to what active said.
func TestRollbackReturnsToWhatRan(t *testing.T) {
	e := newEnv(t, "3.7.19")
	e.cfg.Timeout = failTimeout
	dir := filepath.Join(e.cfg.DataDir, tu.Dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, tu.ActiveFile), []byte("3.8.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := e.start()
	e.publish("3.8.0")
	e.set(func() { e.broken["3.8.0"] = true })
	r.update("3.8.0")
	s := r.finish(tu.Failed)
	e.wantActive("")
	if strings.Contains(strings.ToLower(s.Error), "not answering") {
		t.Errorf("the rollback did not come up: %s", s.Error)
	}
}
