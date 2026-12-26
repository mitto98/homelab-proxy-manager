package traefikupdate_test

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	tu "github.com/mitto98/homelab-proxy-manager/internal/traefikupdate"
)

func TestSelect(t *testing.T) {
	const broken = "#!/bin/sh\nexit 1\n"
	// download is one <dir>/traefik below traefik-bin.
	type download struct {
		dir, script string
		mode        os.FileMode
	}
	ok := func(v string) *download { return &download{v, script(v), 0o755} }
	for _, tc := range []struct {
		name      string
		installed string // script of the installed Traefik
		active    string // "-" for no file
		download  *download
		useIt     bool
		version   string
	}{
		{"no active file", script("3.7.19"), "-", ok("3.8.0"), false, "3.7.19"},
		{"empty active file", script("3.7.19"), "", ok("3.8.0"), false, "3.7.19"},
		{"only a newline", script("3.7.19"), "\n", ok("3.8.0"), false, "3.7.19"},
		{"newer download", script("3.7.19"), "3.8.0\n", ok("3.8.0"), true, "3.8.0"},
		{"3.10.0 is newer than 3.9.0", script("3.9.0"), "3.10.0\n", ok("3.10.0"), true, "3.10.0"},
		{"installed 3.10.0 beats download 3.9.0", script("3.10.0"), "3.9.0\n", ok("3.9.0"), false, "3.10.0"},
		{"prerelease download", script("3.8.0"), "3.9.0-rc.1\n", ok("3.9.0-rc.1"), true, "3.9.0-rc.1"},
		{"installed release beats its prerelease", script("3.9.0"), "3.9.0-rc.1\n", ok("3.9.0-rc.1"), false, "3.9.0"},
		{"download as old as installed", script("3.8.0"), "3.8.0\n", ok("3.8.0"), false, "3.8.0"},
		{"installed upgraded by hand", script("3.9.1"), "3.8.0\n", ok("3.8.0"), false, "3.9.1"},
		{"download missing", script("3.7.19"), "3.8.0\n", nil, false, "3.7.19"},
		{"download not executable", script("3.7.19"), "3.8.0\n", &download{"3.8.0", script("3.8.0"), 0o644}, false, "3.7.19"},
		{"download does not run", script("3.7.19"), "3.8.0\n", &download{"3.8.0", broken, 0o755}, false, "3.7.19"},
		{"path traversal", script("3.7.19"), "../x\n", &download{"../x", script("9.9.9"), 0o755}, false, "3.7.19"},
		{"two-part version", script("3.7.19"), "3.8\n", ok("3.8"), false, "3.7.19"},
		{"leading v", script("3.7.19"), "v3.8.0\n", ok("v3.8.0"), false, "3.7.19"},
		{"installed does not run", broken, "3.8.0\n", ok("3.8.0"), true, "3.8.0"},
		{"neither runs", broken, "3.8.0\n", &download{"3.8.0", broken, 0o755}, false, ""},
		{"installed does not run, nothing downloaded", broken, "-", nil, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := filepath.Join(t.TempDir(), "data")
			installed := filepath.Join(t.TempDir(), "traefik")
			write(t, installed, tc.installed, 0o755)
			if err := os.MkdirAll(filepath.Join(data, tu.Dir), 0o755); err != nil {
				t.Fatal(err)
			}
			if tc.active != "-" {
				write(t, filepath.Join(data, tu.Dir, tu.ActiveFile), tc.active, 0o644)
			}
			want := installed
			if d := tc.download; d != nil {
				p := filepath.Join(data, tu.Dir, d.dir, "traefik")
				write(t, p, d.script, d.mode)
				if tc.useIt {
					want = p
				}
			}
			path, version := tu.Select(context.Background(), data, installed)
			if path != want || version != tc.version {
				t.Errorf("Select = %q, %q; want %q, %q", path, version, want, tc.version)
			}
		})
	}
}

func TestBinaryVersion(t *testing.T) {
	ctx := context.Background()
	bin := func(t *testing.T, content string) string {
		p := filepath.Join(t.TempDir(), "traefik")
		write(t, p, content, 0o755)
		return p
	}
	for _, tc := range []struct{ name, script, want string }{
		{"release", script("3.7.19"), "3.7.19"},
		{"prerelease", script("3.9.0-rc.1"), "3.9.0-rc.1"},
		{"leading v is dropped", script("v3.7.19"), "3.7.19"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tu.BinaryVersion(ctx, bin(t, tc.script))
			if err != nil || got != tc.want {
				t.Errorf("BinaryVersion = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
	for _, tc := range []struct{ name, script string }{
		{"no version line", "#!/bin/sh\necho 'Go version:   go1.26.0'\n"},
		{"exit status", "#!/bin/sh\nexit 1\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := tu.BinaryVersion(ctx, bin(t, tc.script)); err == nil {
				t.Errorf("BinaryVersion = %q, want an error", got)
			}
		})
	}
	t.Run("missing file", func(t *testing.T) {
		if got, err := tu.BinaryVersion(ctx, filepath.Join(t.TempDir(), "none")); err == nil {
			t.Errorf("BinaryVersion = %q, want an error", got)
		}
	})

	t.Run("text file busy is retried", func(t *testing.T) {
		p := bin(t, script("3.8.0"))
		f, err := os.OpenFile(p, os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		closed := make(chan struct{})
		go func() { defer close(closed); time.Sleep(30 * time.Millisecond); f.Close() }()
		defer func() { <-closed }()
		if got, err := tu.BinaryVersion(ctx, p); err != nil || got != "3.8.0" {
			t.Errorf("BinaryVersion = %q, %v; want 3.8.0", got, err)
		}
	})

	// A child of the binary inherits its stdout and outlives it.
	for _, tc := range []struct {
		name, body string
		timeout    time.Duration
		fails      bool
	}{
		{"child keeps the pipe open after exit", "sleep 12 &\necho $! > \"$0.pid\"\necho 'Version:      3.8.0'\n", time.Minute, false},
		{"ctx ends while the child keeps the pipe open", "sleep 12 &\necho $! > \"$0.pid\"\nwait\n", 500 * time.Millisecond, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := bin(t, "#!/bin/sh\n"+tc.body)
			t.Cleanup(func() {
				b, _ := os.ReadFile(p + ".pid")
				if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
					if child, err := os.FindProcess(pid); err == nil {
						child.Kill()
					}
				}
			})
			ctx, cancel := context.WithTimeout(ctx, tc.timeout)
			defer cancel()
			began := time.Now()
			_, err := tu.BinaryVersion(ctx, p)
			if d := time.Since(began); d > 9*time.Second {
				t.Errorf("took %v", d)
			}
			if tc.fails && err == nil {
				t.Error("want an error")
			}
		})
	}
}
