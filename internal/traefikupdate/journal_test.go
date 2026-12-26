package traefikupdate_test

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	tu "github.com/mitto98/homelab-proxy-manager/internal/traefikupdate"
)

// These tests kill a running Updater by restoring the files as they were in the
// middle of a phase, so they do not depend on the journal's format.

func TestResumeDownloading(t *testing.T) {
	e := newEnv(t, "3.7.19")
	r := e.start()
	e.updated(r, "3.7.20")
	e.publish("3.8.0")
	download := newGate(t)
	e.set(func() {
		e.onRequest = func(_ http.ResponseWriter, r *http.Request) bool {
			download.wait(r.Context())
			return true
		}
	})
	r.update("3.8.0")
	await(t, "the download", download.reached)
	e.crash(r)
	write(t, tu.BinaryPath(e.data, "3.8.0"), "half a file", 0o755)
	checkInterrupted(t, e)
}

func TestResumeVerifying(t *testing.T) {
	e := newEnv(t, "3.7.19")
	r := e.start()
	e.updated(r, "3.7.20")
	gateFile := filepath.Join(t.TempDir(), "gate")
	write(t, gateFile, "", 0o644)
	t.Cleanup(func() { os.Remove(gateFile) })
	e.serveRelease("3.8.0", tarball(t, entry{name: "traefik",
		body: scriptWith("while [ -e '"+gateFile+"' ]; do sleep 0.01; done\n", "3.8.0")}))
	r.update("3.8.0")
	waitFor(t, "phase verifying", func() bool { return r.Status().Phase == tu.Verifying })
	e.crash(r)
	checkInterrupted(t, e)
}

// checkInterrupted expects an update to 3.8.0, over 3.7.20, to be given up.
func checkInterrupted(t *testing.T, e *env) {
	t.Helper()
	r := e.start()
	s := r.finish(tu.Failed)
	wantStatus(t, s, tu.Failed, tu.ActionUpdate, "3.7.20", "3.8.0")
	wantRevert(t, s, "3.7.19", "3.7.20")
	contains(t, s.Error, "interrupted by a restart of the Panel")
	waitFor(t, "the files of 3.8.0 to be removed", func() bool { return !e.has("3.8.0") })
	e.wantActive("3.7.20\n")
	e.wantFiles("3.7.20")
	if n, m := e.restartCount(), e.requestCount(); n != 0 || m != 0 {
		t.Errorf("%d restarts and %d requests, want none", n, m)
	}
}

// midRestart leaves the files of an update from 3.7.20 to 3.8.0 whose Panel died
// in the given call to Restart: 1 is Restarting, 2 is RollingBack.
func midRestart(t *testing.T, call int) *env {
	t.Helper()
	e := newEnv(t, "3.7.19")
	r := e.start()
	e.updated(r, "3.7.20")
	e.publish("3.8.0")
	restart := newGate(t)
	e.set(func() {
		e.restarts = 0
		if call == 2 {
			e.broken["3.8.0"] = true
		}
		e.onRestart = func(ctx context.Context, n int) error {
			if n == call {
				return restart.wait(ctx)
			}
			return nil
		}
	})
	e.cfg.Timeout = failTimeout
	r.stop()
	r = e.start() // with the short timeout
	r.update("3.8.0")
	await(t, "Restart", restart.reached)
	e.crash(r)
	e.cfg.Timeout = failTimeout
	return e
}

func TestResumeRestarting(t *testing.T) {
	for _, tc := range []struct {
		name string
		// lostActive: the Panel died after persisting the phase, before writing active.
		lostActive, broken bool
	}{
		{"comes up", false, false},
		{"died before writing active", true, false},
		{"does not come up", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := midRestart(t, 1)
			if tc.lostActive {
				write(t, e.path(tu.ActiveFile), "3.7.20\n", 0o644)
			}
			e.set(func() { e.broken["3.8.0"] = tc.broken })
			u := tu.New(e.cfg)
			wantStatus(t, u.Status(), tu.Restarting, tu.ActionUpdate, "3.7.20", "3.8.0")
			if err := u.Update(context.Background(), "3.9.0"); !errors.Is(err, tu.ErrBusy) {
				t.Errorf("Update before the resumed job ran = %v, want ErrBusy", err)
			}
			r := run(t, u)
			if tc.broken {
				wantRevert(t, r.finish(tu.Failed), "3.7.19", "3.7.20")
				e.wantActive("3.7.20\n")
				e.wantFiles("3.7.20")
				if n := e.restartCount(); n != 2 {
					t.Errorf("%d restarts, want 2", n)
				}
				return
			}
			wantRevert(t, r.finish(tu.Done), "3.7.20", "3.8.0")
			e.wantActive("3.8.0\n")
			if n := e.restartCount(); n != 1 {
				t.Errorf("%d restarts, want 1", n)
			}
		})
	}
}

func TestResumeRollingBack(t *testing.T) {
	for _, lostActive := range []bool{false, true} {
		name := "after restoring active"
		if lostActive {
			name = "before restoring active"
		}
		t.Run(name, func(t *testing.T) {
			e := midRestart(t, 2)
			if lostActive {
				write(t, e.path(tu.ActiveFile), "3.8.0\n", 0o644)
			}
			// 3.8.0 would answer now, but the rollback goes on.
			e.set(func() { e.broken["3.8.0"] = false })
			u := tu.New(e.cfg)
			wantStatus(t, u.Status(), tu.RollingBack, tu.ActionUpdate, "3.7.20", "3.8.0")
			wantRevert(t, run(t, u).finish(tu.Failed), "3.7.19", "3.7.20")
			e.wantActive("3.7.20\n")
			e.wantFiles("3.7.20")
			if n := e.restartCount(); n != 1 {
				t.Errorf("%d restarts, want 1", n)
			}
		})
	}
}

func TestResumeRevert(t *testing.T) {
	e := newEnv(t, "3.7.19")
	r := e.start()
	e.updated(r, "3.8.0")
	restart := newGate(t)
	e.set(func() { e.onRestart = func(ctx context.Context, _ int) error { return restart.wait(ctx) } })
	if err := r.Revert(); err != nil {
		t.Fatalf("Revert: %v", err)
	}
	await(t, "Restart", restart.reached)
	e.crash(r)
	s := e.start().finish(tu.Done)
	wantStatus(t, s, tu.Done, tu.ActionRevert, "3.8.0", "3.7.19")
	wantRevert(t, s, "", "")
	e.wantActive("")
}

// A Panel that is shut down, unlike one that is killed, gets to write on the way
// out: the journal must still say where the job is.
func TestShutdownKeepsPhase(t *testing.T) {
	for _, tc := range []struct {
		phase tu.Phase
		end   tu.Phase
		call  int // the Restart after which the Panel is shut down
	}{
		{tu.Restarting, tu.Done, 1},
		{tu.RollingBack, tu.Failed, 2},
	} {
		t.Run(string(tc.phase), func(t *testing.T) {
			e := newEnv(t, "3.7.19")
			if tc.call == 2 {
				e.cfg.Timeout = failTimeout
			}
			e.publish("3.8.0")
			r := e.start()
			r.update("3.8.0")
			polled := newGate(t)
			e.set(func() {
				e.onRunning = func(context.Context) (string, error) {
					if e.restartCount() == tc.call {
						polled.onceReach.Do(func() { close(polled.reached) })
					}
					return "", errors.New("connection refused")
				}
			})
			await(t, "a poll", polled.reached)
			r.stop()
			e.set(func() { e.onRunning = nil })
			u := tu.New(e.cfg)
			if p := u.Status().Phase; p != tc.phase {
				t.Fatalf("phase after shutdown = %q, want %q", p, tc.phase)
			}
			run(t, u).finish(tc.end)
		})
	}
}

func TestCorruptJournal(t *testing.T) {
	for name, content := range map[string]string{"garbage": "\x00{not json", "truncated": "{\"", "empty": ""} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, "3.7.19")
			write(t, e.path(tu.JournalFile), content, 0o644)
			r := e.start()
			s := r.Status()
			wantStatus(t, s, tu.Idle, tu.ActionUpdate, "", "")
			wantRevert(t, s, "", "")
			e.updated(r, "3.8.0")
			wantRevert(t, tu.New(e.cfg).Status(), "3.7.19", "3.8.0")
		})
	}
}
