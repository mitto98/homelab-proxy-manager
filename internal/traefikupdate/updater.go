// Package traefikupdate replaces the running Traefik with a newer release and can
// go back (docs/adr/0005-update-traefik-from-the-panel.md). Downloads live in the
// data directory, so the Panel needs no privileges; the Traefik the administrator
// installed is never touched.
package traefikupdate

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"
)

// DefaultBaseURL is where Traefik's releases are downloaded from; BaseURLEnv
// overrides it (tests, or a mirror).
const (
	DefaultBaseURL = "https://github.com/traefik/traefik/releases/download"
	BaseURLEnv     = "HPM_TRAEFIK_DOWNLOAD"
)

// Errors of Update and Revert.
var (
	ErrBusy            = errors.New("a Traefik update is already running")
	ErrNothingToRevert = errors.New("there is no previous Traefik to return to")
	ErrUnreachable     = errors.New("Traefik is not reachable, so its version is unknown")
	ErrVersion         = errors.New("not a version this Panel can install")
)

// Phase says how far an update is.
type Phase string

const (
	Idle        Phase = "idle"
	Downloading Phase = "downloading"
	Verifying   Phase = "verifying"
	Restarting  Phase = "restarting"
	RollingBack Phase = "rolling_back"
	Done        Phase = "done"
	Failed      Phase = "failed"
)

// Running reports whether an update or revert is in progress.
func (p Phase) Running() bool {
	switch p {
	case Downloading, Verifying, Restarting, RollingBack:
		return true
	}
	return false
}

// Action is what is being done.
type Action string

const (
	ActionUpdate Action = "update"
	ActionRevert Action = "revert"
)

// Status is the running or the latest update or revert.
type Status struct {
	Phase    Phase
	Action   Action
	From, To string
	// Error says why it failed, in words for the user.
	Error string
	// RevertTo is the version Revert returns to, empty when there is none or while
	// an update runs. It applies only while RevertFrom is the running version: the
	// administrator may have installed another Traefik since.
	RevertTo, RevertFrom string
}

// Config is what an Updater needs. Zero values of the optional fields get defaults.
type Config struct {
	DataDir string
	// Installed is the administrator's Traefik binary (TRAEFIK_BIN).
	Installed string
	// Running asks Traefik's API for its version.
	Running func(context.Context) (string, error)
	// Restart makes the supervisor start Traefik again after ActiveFile changed.
	// Under systemd it does nothing, because a path unit watches the file.
	Restart func(context.Context) error

	BaseURL      string        // default DefaultBaseURL
	Arch         string        // default runtime.GOARCH
	Client       *http.Client  // default: a client without a total timeout
	PollInterval time.Duration // default 1 s
	Timeout      time.Duration // for Traefik to come up; default 60 s
}

// Updater runs one update or revert at a time.
type Updater struct {
	cfg Config

	mu      sync.Mutex
	j       journal // what update.json holds; Status reads it
	busy    bool    // a job is reserved, running or waiting for Run
	pending bool    // a job waits for Run to execute it
	// interrupted is set by New when the journal a previous process left behind
	// was downloading or verifying; Run then fails it.
	interrupted bool
	wake        chan struct{}
	target      targetCache
}

// New builds an Updater and reads the journal.
func New(cfg Config) *Updater {
	if cfg.BaseURL == "" {
		cfg.BaseURL = DefaultBaseURL
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	if cfg.Arch == "" {
		cfg.Arch = runtime.GOARCH
	}
	if cfg.Client == nil {
		cfg.Client = &http.Client{}
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = time.Second
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = time.Minute
	}
	if cfg.Running == nil {
		cfg.Running = func(context.Context) (string, error) { return "", errors.New("no Traefik to ask") }
	}
	if cfg.Restart == nil {
		cfg.Restart = func(context.Context) error { return nil }
	}
	u := &Updater{cfg: cfg, j: journal{Phase: Idle, Action: ActionUpdate}, wake: make(chan struct{}, 1)}
	j, err := readJournal(cfg.DataDir)
	switch {
	case err == nil:
		u.j = j
		u.busy = j.Phase.Running()
		switch j.Phase {
		case Downloading, Verifying:
			u.interrupted = true
		case Restarting, RollingBack:
			u.pending = true
		}
	case errors.Is(err, fs.ErrNotExist):
	default:
		slog.Warn("ignoring the Traefik update journal; Traefik is treated as idle", "error", err)
	}
	return u
}

// Status returns the current state. It never blocks on the work.
func (u *Updater) Status() Status {
	j := u.snapshot()
	s := Status{Phase: j.Phase, Action: j.Action, From: j.From, To: j.To, Error: j.Error}
	if s.Action == "" {
		s.Action = ActionUpdate
	}
	if !j.Phase.Running() {
		if to := u.revertTarget(j); to != "" {
			s.RevertTo, s.RevertFrom = to, j.RevertFrom
		}
	}
	return s
}

// Update starts installing version, a 3.x release newer than the running one. The
// work happens in Run; the status is already Downloading when Update returns nil.
func (u *Updater) Update(ctx context.Context, version string) error {
	if err := u.reserve(); err != nil {
		return err
	}
	j, err := u.planUpdate(ctx, version)
	if err != nil {
		u.release()
		return err
	}
	if err := u.persist(j); err != nil {
		u.release()
		return fmt.Errorf("the update could not be saved: %w", err)
	}
	u.begin(j)
	slog.Info("Traefik update requested", "from", j.From, "to", j.To)
	return nil
}

// planUpdate checks the version against the rules and the running Traefik, and
// returns the journal of the job.
func (u *Updater) planUpdate(ctx context.Context, version string) (journal, error) {
	if !validVersion(version) {
		return journal{}, fmt.Errorf("%w: %q is not a version number like 3.10.0", ErrVersion, version)
	}
	if semver.Major("v"+version) != "v3" {
		return journal{}, fmt.Errorf("%w: %s is not a Traefik 3.x release", ErrVersion, version)
	}
	running, err := callBounded(ctx, time.Now().Add(u.cfg.Timeout), u.cfg.Running)
	if err != nil {
		return journal{}, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	if !validVersion(running) {
		return journal{}, fmt.Errorf("%w: it answered %q", ErrUnreachable, running)
	}
	if semver.Compare("v"+version, "v"+running) <= 0 {
		return journal{}, fmt.Errorf("%w: %s is not newer than the running Traefik %s", ErrVersion, version, running)
	}
	cur := u.snapshot()
	// A rollback returns to what runs now. When active names something else (its
	// download is gone, or an installed Traefik is newer), that is the installed one.
	previous := readActive(u.cfg.DataDir)
	if previous != running {
		previous = ""
	}
	return journal{
		Phase: Downloading, Action: ActionUpdate, From: running, To: version,
		Previous:     previous,
		RevertTo:     cur.RevertTo,
		RevertFrom:   cur.RevertFrom,
		RevertActive: cur.RevertActive,
	}, nil
}

// Revert starts returning to the Traefik that ran before the latest update. The
// status is already Restarting when it returns nil.
func (u *Updater) Revert() error {
	if err := u.reserve(); err != nil {
		return err
	}
	cur := u.snapshot()
	target := u.revertTarget(cur)
	if target == "" {
		u.release()
		return ErrNothingToRevert
	}
	j := journal{
		Phase: Restarting, Action: ActionRevert, From: cur.RevertFrom, To: target,
		Previous:     readActive(u.cfg.DataDir),
		RevertTo:     cur.RevertTo,
		RevertFrom:   cur.RevertFrom,
		RevertActive: cur.RevertActive,
	}
	if err := u.persist(j); err != nil {
		u.release()
		return fmt.Errorf("the revert could not be saved: %w", err)
	}
	u.begin(j)
	slog.Info("Traefik revert requested", "from", j.From, "to", j.To)
	return nil
}

// Run finishes or cleans up what a previous Panel process left behind, then does
// the work Update and Revert ask for, until ctx is done. It returns after the
// work in progress has stopped.
func (u *Updater) Run(ctx context.Context) {
	u.resume()
	for ctx.Err() == nil {
		if u.takePending() {
			u.execute(ctx)
			continue
		}
		select {
		case <-ctx.Done():
		case <-u.wake:
		}
	}
}
