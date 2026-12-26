package traefikupdate

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// pollsNeeded is how many answers in a row with the expected version mean that
// Traefik is up.
const pollsNeeded = 3

// snapshot returns a copy of the journal.
func (u *Updater) snapshot() journal {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.j
}

// commit persists j and makes it the state. The state changes even when the file
// cannot be written, so Status tells the truth about this process; the error says
// that a restart would not see it.
func (u *Updater) commit(j journal) error {
	err := u.persist(j)
	u.mu.Lock()
	u.j = j
	u.mu.Unlock()
	return err
}

// reserve takes the one job slot. It fails with ErrBusy while another job holds it.
func (u *Updater) reserve() error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.busy {
		return ErrBusy
	}
	u.busy = true
	return nil
}

// release frees the slot after a refused or finished job.
func (u *Updater) release() {
	u.mu.Lock()
	u.busy = false
	u.pending = false
	u.mu.Unlock()
}

// begin makes j the state and leaves its execution to Run.
func (u *Updater) begin(j journal) {
	u.mu.Lock()
	u.j = j
	u.pending = true
	u.mu.Unlock()
	u.signal()
}

func (u *Updater) signal() {
	select {
	case u.wake <- struct{}{}:
	default:
	}
}

func (u *Updater) takePending() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	p := u.pending
	u.pending = false
	return p
}

// resume fails a download or verification that a previous process left behind:
// it cannot be continued. A switch left behind is picked up by takePending.
func (u *Updater) resume() {
	u.mu.Lock()
	interrupted := u.interrupted
	u.interrupted = false
	j := u.j
	u.mu.Unlock()
	if interrupted {
		slog.Warn("Traefik update interrupted by a restart of the Panel", "to", j.To)
		u.fail(j, "interrupted by a restart of the Panel")
	}
}

// execute runs the pending job. A context that ends leaves the journal as it is.
func (u *Updater) execute(ctx context.Context) {
	j := u.snapshot()
	if j.Action == ActionUpdate && j.Phase == Downloading {
		if err := u.download(ctx, &j); err != nil {
			if ctx.Err() != nil {
				return
			}
			u.fail(j, err.Error())
			return
		}
	}
	u.restart(ctx, j)
}

// restart switches Traefik to the job's version and waits for it, or returns to
// the previous one when it does not come up.
func (u *Updater) restart(ctx context.Context, j journal) {
	if j.Phase != RollingBack {
		if j.Action == ActionRevert {
			// The target may have been upgraded by hand since: wait for the version it runs now.
			if _, v := selectActive(ctx, u.cfg.DataDir, u.cfg.Installed, j.RevertActive); v != "" {
				j.To = v
			}
		}
		if ctx.Err() != nil {
			return
		}
		out, err := u.swap(ctx, j, Restarting, activeOf(j), j.To)
		if err != nil {
			return
		}
		if out.ok {
			u.succeed(j)
			return
		}
		if !out.switched {
			u.fail(j, out.reason)
			return
		}
		j.Error = out.reason
	}
	u.rollBack(ctx, j)
}

// activeOf is the active value a job switches to.
func activeOf(j journal) string {
	if j.Action == ActionRevert {
		return j.RevertActive
	}
	return j.To
}

// rollBack returns to the version that ran before the job.
func (u *Updater) rollBack(ctx context.Context, j journal) {
	// The installed Traefik may have been replaced without a restart: what starts
	// now is that one, not the version that ran.
	if _, v := selectActive(ctx, u.cfg.DataDir, u.cfg.Installed, j.Previous); v != "" && ctx.Err() == nil {
		j.From = v
	}
	out, err := u.swap(ctx, j, RollingBack, j.Previous, j.From)
	if err != nil {
		return
	}
	var msg string
	switch {
	case out.ok:
		msg = j.Error + "; returned to " + j.From
	case out.switched:
		msg = j.Error + "; Traefik is not answering after returning to " + j.From
	default:
		msg = j.Error + "; could not return to " + j.From + ": " + out.reason
	}
	u.fail(j, msg)
}

// swapResult is the outcome of swap. switched says whether active was changed, so
// a failure needs the rollback.
type swapResult struct {
	ok, switched bool
	reason       string
}

// swap persists phase, makes active the running Traefik and waits until it answers
// want. A returned error means the Panel stopped; the journal keeps its phase.
func (u *Updater) swap(ctx context.Context, j journal, phase Phase, active, want string) (swapResult, error) {
	j.Phase = phase
	if err := u.commit(j); err != nil {
		if phase != RollingBack {
			return swapResult{reason: "the update could not be saved: " + err.Error()}, nil
		}
		// Getting Traefik back matters more than surviving a restart of the Panel.
		slog.Error("the rollback of Traefik could not be saved; continuing", "error", err)
	}
	if err := writeActive(u.cfg.DataDir, active); err != nil {
		return swapResult{reason: "Traefik could not be switched: " + err.Error()}, nil
	}
	slog.Info("switching Traefik", "phase", phase, "active", active, "want", want)
	deadline := time.Now().Add(u.cfg.Timeout)
	_, err := callBounded(ctx, deadline, func(c context.Context) (struct{}, error) {
		return struct{}{}, u.cfg.Restart(c)
	})
	if ctx.Err() != nil {
		return swapResult{}, ctx.Err()
	}
	if err != nil {
		return swapResult{switched: true, reason: fmt.Sprintf("Traefik %s could not be restarted: %v", want, err)}, nil
	}
	ok, err := u.waitFor(ctx, want, deadline)
	if err != nil {
		return swapResult{}, err
	}
	if !ok {
		return swapResult{switched: true, reason: fmt.Sprintf("Traefik %s did not come up within %s", want, u.cfg.Timeout)}, nil
	}
	return swapResult{ok: true, switched: true}, nil
}

// waitFor polls Traefik until pollsNeeded answers in a row say want. Any other
// answer starts the count again. It returns the context's error when the Panel
// stops.
func (u *Updater) waitFor(ctx context.Context, want string, deadline time.Time) (bool, error) {
	good := 0
	for {
		v, err := callBounded(ctx, deadline, u.cfg.Running)
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if err == nil && v == want {
			if good++; good == pollsNeeded {
				return true, nil
			}
		} else {
			good = 0
		}
		if !time.Now().Before(deadline) {
			return false, nil
		}
		t := time.NewTimer(u.cfg.PollInterval)
		select {
		case <-ctx.Done():
			t.Stop()
			return false, ctx.Err()
		case <-t.C:
		}
	}
}

// callBounded runs f and returns its result, or the deadline's error when f has
// not returned by then, even if it ignores its context.
func callBounded[T any](ctx context.Context, deadline time.Time, f func(context.Context) (T, error)) (T, error) {
	c, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	type result struct {
		v   T
		err error
	}
	done := make(chan result, 1)
	go func() {
		v, err := f(c)
		done <- result{v, err}
	}()
	select {
	case r := <-done:
		return r.v, r.err
	case <-c.Done():
		var zero T
		return zero, c.Err()
	}
}

// succeed records the finished job. An update leaves the version it replaced as
// the revert target.
func (u *Updater) succeed(j journal) {
	done := journal{Phase: Done, Action: j.Action, From: j.From, To: j.To}
	if j.Action == ActionUpdate {
		done.RevertTo, done.RevertFrom, done.RevertActive = j.From, j.To, j.Previous
	}
	if err := u.commit(done); err != nil {
		slog.Error("the finished Traefik job could not be saved", "error", err)
	}
	u.release()
	slog.Info("Traefik switched", "action", j.Action, "from", j.From, "to", j.To)
}

// fail records the failure with msg. An update removes its download, unless the
// revert target or the active version is that version; the revert target stays.
func (u *Updater) fail(j journal, msg string) {
	if j.Action == ActionUpdate && j.To != "" && !slices.Contains([]string{j.Previous, j.RevertActive}, j.To) {
		if err := os.RemoveAll(filepath.Dir(BinaryPath(u.cfg.DataDir, j.To))); err != nil {
			slog.Warn("could not remove the download of a failed update", "version", j.To, "error", err)
		}
	}
	j.Phase = Failed
	j.Error = msg
	if err := u.commit(j); err != nil {
		slog.Error("the failed Traefik job could not be saved", "error", err)
	}
	u.release()
	slog.Warn("Traefik job failed", "action", j.Action, "from", j.From, "to", j.To, "error", msg)
}
