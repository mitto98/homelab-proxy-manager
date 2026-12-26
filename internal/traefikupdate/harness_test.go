package traefikupdate_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tu "github.com/mitto98/homelab-proxy-manager/internal/traefikupdate"
)

// patience bounds every wait, so that a missing behaviour fails instead of hanging.
const patience = 10 * time.Second

// script is a fake Traefik: it answers "version" like the real one.
func script(version string) string { return scriptWith("", version) }

func scriptWith(before, version string) string {
	return "#!/bin/sh\n[ \"$1\" = version ] || exit 2\n" + before +
		"echo 'Go version:   go1.26.0'\necho 'Version:      " + version + "'\necho 'Codename:     fake'\n"
}

func write(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

type entry struct {
	name, body, link string
	typ              byte
}

func tarball(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		if e.typ == 0 {
			e.typ = tar.TypeReg
		}
		h := &tar.Header{Name: e.name, Typeflag: e.typ, Linkname: e.link, Mode: 0o755, Size: int64(len(e.body))}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(tw.Close(), gz.Close()); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func assetName(version, arch string) string {
	return "traefik_v" + version + "_linux_" + arch + ".tar.gz"
}

// env is one fake installation: data directory, installed Traefik, download
// server and supervisor.
type env struct {
	t         *testing.T
	data      string
	installed string
	cfg       tu.Config
	srv       *httptest.Server

	mu       sync.Mutex
	files    map[string][]byte // URL path to body; anything else is a 404
	broken   map[string]bool   // versions that do not come up
	restarts int
	requests []string
	// Hooks; nil means the normal behaviour.
	onRequest func(w http.ResponseWriter, r *http.Request) (handled bool)
	onRestart func(ctx context.Context, n int) error
	onRunning func(ctx context.Context) (string, error)
}

// newEnv installs a fake Traefik of the given version and publishes nothing.
func newEnv(t *testing.T, installed string) *env {
	t.Helper()
	e := &env{
		t: t, data: t.TempDir(), installed: filepath.Join(t.TempDir(), "traefik"),
		files: map[string][]byte{}, broken: map[string]bool{},
	}
	write(t, e.installed, script(installed), 0o755)
	e.srv = httptest.NewServer(http.HandlerFunc(e.serve))
	t.Cleanup(e.srv.Close)
	e.cfg = tu.Config{
		DataDir: e.data, Installed: e.installed, BaseURL: e.srv.URL, Arch: "amd64",
		Running: e.running, Restart: e.restart,
		PollInterval: 5 * time.Millisecond, Timeout: patience,
	}
	return e
}

func (e *env) serve(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	e.requests = append(e.requests, r.URL.Path)
	hook := e.onRequest
	body, ok := e.files[r.URL.Path]
	e.mu.Unlock()
	if hook != nil && hook(w, r) {
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Write(body)
}

func (e *env) running(ctx context.Context) (string, error) {
	e.mu.Lock()
	hook := e.onRunning
	e.mu.Unlock()
	if hook != nil {
		return hook(ctx)
	}
	return e.selected(ctx)
}

// selected is the version a Traefik started now would have.
func (e *env) selected(ctx context.Context) (string, error) {
	_, v := tu.Select(ctx, e.data, e.installed)
	e.mu.Lock()
	defer e.mu.Unlock()
	if v == "" || e.broken[v] {
		return "", errors.New("connection refused")
	}
	return v, nil
}

func (e *env) restart(ctx context.Context) error {
	e.mu.Lock()
	e.restarts++
	n, hook := e.restarts, e.onRestart
	e.mu.Unlock()
	if hook != nil {
		return hook(ctx, n)
	}
	return nil
}

func (e *env) set(f func()) {
	e.mu.Lock()
	defer e.mu.Unlock()
	f()
}

func (e *env) restartCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.restarts
}

func (e *env) requestCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.requests)
}

// serveRelease serves a tarball and a matching checksum file for version.
func (e *env) serveRelease(version string, tgz []byte) {
	e.set(func() {
		dir := "/v" + version + "/"
		name := assetName(version, e.cfg.Arch)
		e.files[dir+name] = tgz
		e.files[dir+"traefik_v"+version+"_checksums.txt"] = []byte(
			sum([]byte("other")) + "  " + assetName(version, "armv7") + "\n" + sum(tgz) + "  " + name + "\n")
	})
}

func (e *env) publish(versions ...string) {
	e.t.Helper()
	for _, v := range versions {
		e.serveRelease(v, tarball(e.t,
			entry{name: "LICENSE.md", body: "MIT"},
			entry{name: "traefik", body: script(v)}))
	}
}

// runner is an Updater with its Run loop.
type runner struct {
	*tu.Updater
	t      *testing.T
	cancel context.CancelFunc
	done   chan struct{}
}

func run(t *testing.T, u *tu.Updater) *runner {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r := &runner{Updater: u, t: t, cancel: cancel, done: make(chan struct{})}
	go func() { defer close(r.done); u.Run(ctx) }()
	t.Cleanup(r.stop)
	return r
}

func (e *env) start() *runner {
	e.t.Helper()
	return run(e.t, tu.New(e.cfg))
}

func (r *runner) stop() {
	r.cancel()
	select {
	case <-r.done:
	case <-time.After(patience):
		r.t.Error("Run did not return after ctx was done")
	}
}

func running(p tu.Phase) bool {
	return p == tu.Downloading || p == tu.Verifying || p == tu.Restarting || p == tu.RollingBack
}

// finish waits for the job to end in the wanted phase.
func (r *runner) finish(want tu.Phase) tu.Status {
	r.t.Helper()
	var s tu.Status
	waitFor(r.t, "the job to end", func() bool {
		s = r.Status()
		return s.Phase == tu.Done || s.Phase == tu.Failed
	})
	if s.Phase != want {
		r.t.Fatalf("ended %q (error %q), want %q", s.Phase, s.Error, want)
	}
	if want == tu.Failed && s.Error == "" {
		r.t.Error("Failed with an empty Error")
	}
	if want == tu.Done && s.Error != "" {
		r.t.Errorf("Done with Error %q", s.Error)
	}
	return s
}

func (r *runner) update(version string) {
	r.t.Helper()
	if err := r.Update(context.Background(), version); err != nil {
		r.t.Fatalf("Update(%s): %v", version, err)
	}
}

// updated publishes version and installs it successfully.
func (e *env) updated(r *runner, version string) {
	e.t.Helper()
	e.publish(version)
	r.update(version)
	r.finish(tu.Done)
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(patience); !cond(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func await(t *testing.T, what string, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(patience):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// gate blocks a hook until opened, or until the hook's context ends.
type gate struct {
	reached, open     chan struct{}
	onceReach, opened sync.Once
}

func newGate(t *testing.T) *gate {
	g := &gate{reached: make(chan struct{}), open: make(chan struct{})}
	t.Cleanup(g.release)
	return g
}

func (g *gate) wait(ctx context.Context) error {
	g.onceReach.Do(func() { close(g.reached) })
	select {
	case <-g.open:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (g *gate) release() { g.opened.Do(func() { close(g.open) }) }

func (e *env) path(elem ...string) string {
	return filepath.Join(append([]string{e.data, tu.Dir}, elem...)...)
}

// active returns the content of the active file; missing counts as empty.
func (e *env) active() string {
	e.t.Helper()
	b, err := os.ReadFile(e.path(tu.ActiveFile))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		e.t.Fatal(err)
	}
	return string(b)
}

func (e *env) wantActive(want string) {
	e.t.Helper()
	if got := e.active(); got != want {
		e.t.Errorf("active = %q, want %q", got, want)
	}
}

func (e *env) has(version string) bool {
	_, err := os.Stat(e.path(version))
	return err == nil
}

// wantFiles checks that the directory holds exactly the downloads of versions
// besides the active file and the journal: no leftovers, no temporary files.
func (e *env) wantFiles(versions ...string) {
	e.t.Helper()
	allowed := map[string]bool{tu.ActiveFile: true, tu.JournalFile: true}
	for _, v := range versions {
		allowed[v] = true
		allowed[filepath.Join(v, "traefik")] = true
		if _, err := os.Stat(tu.BinaryPath(e.data, v)); err != nil {
			e.t.Errorf("download of %s is missing: %v", v, err)
		}
	}
	root := e.path()
	err := filepath.WalkDir(root, func(p string, _ fs.DirEntry, err error) error {
		if err != nil || p == root {
			return err
		}
		if rel, _ := filepath.Rel(root, p); !allowed[rel] {
			e.t.Errorf("unexpected file %s in %s", rel, tu.Dir)
		}
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		e.t.Fatal(err)
	}
}

type saved struct {
	mode fs.FileMode
	body []byte
}

// snapshot is what a Panel process killed at this moment would leave behind.
func (e *env) snapshot() map[string]saved {
	e.t.Helper()
	out := map[string]saved{}
	err := filepath.WalkDir(e.path(), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		s := saved{mode: info.Mode()}
		if !d.IsDir() {
			if s.body, err = os.ReadFile(p); err != nil {
				return err
			}
		}
		out[p] = s
		return nil
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

func (e *env) restore(snap map[string]saved) {
	e.t.Helper()
	if err := os.RemoveAll(e.path()); err != nil {
		e.t.Fatal(err)
	}
	for p, s := range snap {
		if s.mode.IsDir() {
			if err := os.MkdirAll(p, 0o755); err != nil {
				e.t.Fatal(err)
			}
		}
	}
	for p, s := range snap {
		if !s.mode.IsDir() {
			write(e.t, p, string(s.body), s.mode.Perm())
		}
	}
}

// crash kills r and puts the files back as they were before it was stopped, then
// forgets the hooks and counters.
func (e *env) crash(r *runner) {
	e.t.Helper()
	snap := e.snapshot()
	r.stop()
	e.restore(snap)
	e.set(func() {
		e.onRequest, e.onRestart, e.onRunning = nil, nil, nil
		e.restarts, e.requests = 0, nil
	})
}

func contains(t *testing.T, s, sub string) {
	t.Helper()
	if !strings.Contains(strings.ToLower(s), strings.ToLower(sub)) {
		t.Errorf("%q does not say %q", s, sub)
	}
}

func wantStatus(t *testing.T, got tu.Status, phase tu.Phase, action tu.Action, from, to string) {
	t.Helper()
	g := fmt.Sprintf("%s %s %s->%s", got.Phase, got.Action, got.From, got.To)
	if w := fmt.Sprintf("%s %s %s->%s", phase, action, from, to); g != w {
		t.Errorf("status = %s (error %q), want %s", g, got.Error, w)
	}
}

func wantRevert(t *testing.T, got tu.Status, to, from string) {
	t.Helper()
	if got.RevertTo != to || got.RevertFrom != from {
		t.Errorf("revert target = %q from %q, want %q from %q", got.RevertTo, got.RevertFrom, to, from)
	}
}
