package traefikupdate_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tu "github.com/mitto98/homelab-proxy-manager/internal/traefikupdate"
)

// processLike makes Running answer what a process does: the version it was
// started with, whatever the files say, until Restart is called.
func processLike(e *env) {
	_, proc := tu.Select(context.Background(), e.data, e.installed)
	e.set(func() {
		e.onRestart = func(ctx context.Context, _ int) error {
			_, v := tu.Select(ctx, e.data, e.installed)
			e.set(func() { proc = v })
			return nil
		}
		e.onRunning = func(context.Context) (string, error) {
			e.mu.Lock()
			defer e.mu.Unlock()
			if e.broken[proc] {
				return "", os.ErrClosed
			}
			return proc, nil
		}
	})
}

// The administrator replaced the installed Traefik and did not restart it. The
// rollback then starts the replacement, which is up, not down.
func TestRollbackToUpgradedInstalled(t *testing.T) {
	e := newEnv(t, "3.7.19")
	e.cfg.Timeout = failTimeout
	processLike(e)
	write(t, e.installed, script("3.7.20"), 0o755)
	r := e.start()
	e.publish("3.8.0")
	e.set(func() { e.broken["3.8.0"] = true })
	r.update("3.8.0")
	s := r.finish(tu.Failed)
	if !strings.Contains(s.Error, "returned to 3.7.20") || strings.Contains(s.Error, "not answering") {
		t.Errorf("error = %q, want it to say that 3.7.20 runs", s.Error)
	}
}

// What the revert button names is what a revert would run now.
func TestRevertTargetFollowsInstalled(t *testing.T) {
	for _, tc := range []struct{ installed, want string }{
		{"3.7.19", "3.7.19"},
		{"3.7.20", "3.7.20"},
		{"3.8.0", ""}, // the same version is no way back
		{"3.9.0", ""}, // and a newer one is an update
	} {
		t.Run(tc.installed, func(t *testing.T) {
			e := newEnv(t, "3.7.19")
			processLike(e)
			r := e.start()
			e.updated(r, "3.8.0")
			if got := r.Status().RevertTo; got != "3.7.19" {
				t.Fatalf("RevertTo = %q after the update", got)
			}
			// As `install` does: a new file, not the old one rewritten.
			next := filepath.Join(filepath.Dir(e.installed), "next")
			write(t, next, script(tc.installed), 0o755)
			if err := os.Rename(next, e.installed); err != nil {
				t.Fatal(err)
			}
			if got := r.Status().RevertTo; got != tc.want {
				t.Errorf("RevertTo = %q, want %q", got, tc.want)
			}
			err := r.Revert()
			if tc.want == "" {
				if !errors.Is(err, tu.ErrNothingToRevert) {
					t.Errorf("Revert = %v, want ErrNothingToRevert", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if s := r.finish(tu.Done); s.To != tc.want {
				t.Errorf("reverted to %q, want %q", s.To, tc.want)
			}
		})
	}
}
