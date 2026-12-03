package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/apply"
	"github.com/mitto98/homelab-proxy-manager/internal/lock"
	"github.com/mitto98/homelab-proxy-manager/internal/secrets"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
)

type harness struct {
	c        *cli
	out, err *bytes.Buffer
	served   int
}

func newHarness(t *testing.T, dataDir string) *harness {
	h := &harness{out: &bytes.Buffer{}, err: &bytes.Buffer{}}
	h.c = &cli{stdout: h.out, stderr: h.err, dataDir: func() string { return dataDir },
		serve: func(context.Context) error { h.served++; return nil }}
	return h
}

func TestNoArgumentsMeansServe(t *testing.T) {
	h := newHarness(t, t.TempDir())
	if code := h.c.execute(nil); code != exitOK || h.served != 1 {
		t.Fatalf("code=%d served=%d", code, h.served)
	}
	if code := h.c.execute([]string{"serve"}); code != exitOK || h.served != 2 {
		t.Fatalf("serve: code=%d served=%d", code, h.served)
	}
}

func TestServeFailureExitsOne(t *testing.T) {
	h := newHarness(t, t.TempDir())
	h.c.serve = func(context.Context) error { return errors.New("boom") }
	if code := h.c.execute(nil); code != exitError || !strings.Contains(h.err.String(), "boom") {
		t.Fatalf("code=%d stderr=%q", code, h.err)
	}
}

func TestUsageErrorsExitTwo(t *testing.T) {
	for _, args := range [][]string{
		{"frobnicate"}, {"--bogus"}, {"serve", "extra"}, {"version", "x"},
		{"backup"}, {"backup", "a", "b"}, {"backup", "--nope", "a"},
		{"restore"}, {"restore", "a", "b"},
	} {
		h := newHarness(t, t.TempDir())
		if code := h.c.execute(args); code != exitUsage {
			t.Errorf("%v: code = %d, want 2", args, code)
		}
		if !strings.Contains(h.err.String(), "Usage:") || h.served != 0 {
			t.Errorf("%v: stderr %q served %d", args, h.err, h.served)
		}
	}
}

func TestHelpAndVersion(t *testing.T) {
	h := newHarness(t, t.TempDir())
	if code := h.c.execute([]string{"help"}); code != exitOK || !strings.Contains(h.out.String(), "backup") {
		t.Fatalf("help: %d %q", code, h.out)
	}
	h.out.Reset()
	if code := h.c.execute([]string{"version"}); code != exitOK ||
		!strings.Contains(h.out.String(), "supported schema version: ") || !strings.Contains(h.out.String(), "homelab-proxy-manager ") {
		t.Fatalf("version: %d %q", code, h.out)
	}
}

// The real flow through the CLI: set up a data directory, back it up, refuse a
// second backup without --force, restore into an empty one.
func TestBackupAndRestoreCommands(t *testing.T) {
	src := t.TempDir()
	os.WriteFile(filepath.Join(src, secrets.KeyFileName), bytes.Repeat([]byte{5}, secrets.KeySize), 0o600)
	st, err := store.Open(context.Background(), filepath.Join(src, "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	file := filepath.Join(t.TempDir(), "b.tar.gz")

	h := newHarness(t, src)
	if code := h.c.execute([]string{"backup", file}); code != exitOK {
		t.Fatalf("backup: %d %q", code, h.err)
	}
	if !strings.Contains(h.out.String(), "secret key") {
		t.Errorf("no warning about the key: %q", h.out)
	}
	if code := h.c.execute([]string{"backup", file}); code != exitError || !strings.Contains(h.err.String(), "--force") {
		t.Fatalf("overwrite: %d %q", code, h.err)
	}
	if code := h.c.execute([]string{"backup", file, "--force"}); code != exitOK {
		t.Fatalf("forced (flag after file): %d %q", code, h.err)
	}
	if code := h.c.execute([]string{"backup", "--force", file}); code != exitOK {
		t.Fatalf("forced (flag before file): %d %q", code, h.err)
	}

	dst := t.TempDir()
	h = newHarness(t, dst)
	if code := h.c.execute([]string{"restore", file}); code != exitOK {
		t.Fatalf("restore: %d %q", code, h.err)
	}
	if !strings.Contains(h.out.String(), "next Panel start regenerates") || !strings.Contains(h.out.String(), "panel.db") {
		t.Errorf("restore output: %q", h.out)
	}
	if _, err := os.Stat(filepath.Join(dst, "panel.db")); err != nil {
		t.Error(err)
	}

	// Missing archive and a held lock are errors (1), not usage errors.
	if code := h.c.execute([]string{"restore", filepath.Join(dst, "missing")}); code != exitError {
		t.Errorf("missing archive: %d", code)
	}
	l, _ := lock.Acquire(dst)
	defer l.Close()
	h = newHarness(t, dst)
	if code := h.c.execute([]string{"restore", file}); code != exitError || !strings.Contains(h.err.String(), "Panel is running") {
		t.Errorf("locked restore: %d %q", code, h.err)
	}
}

// Two Panels on one data directory: the second fails fast with a clear error,
// and the lock is released when the first one exits.
func TestSecondPanelFailsFast(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HPM_DATA_DIR", dir)
	t.Setenv("HPM_LISTEN", "127.0.0.1:0")
	t.Setenv("HPM_TRAEFIK_CONTROLLER", "none")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx) }()

	deadline := time.Now().Add(20 * time.Second)
	// serve takes the lock before writing anything, so traefik.yml existing means
	// the first Panel holds it. Do not probe the lock here: a probe that wins the
	// race makes the first Panel fail with ErrHeld.
	for {
		if _, err := os.Stat(filepath.Join(dir, apply.StaticFile)); err == nil {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("first Panel exited: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("first Panel did not start")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := run(context.Background()); !errors.Is(err, lock.ErrHeld) {
		t.Fatalf("second run = %v, want ErrHeld", err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("first Panel: %v", err)
	}
	l, err := lock.Acquire(dir)
	if err != nil {
		t.Fatalf("lock not released at exit: %v", err)
	}
	l.Close()
}
