// Package traefikupdate replaces the running Traefik with a newer release and can
// go back (docs/adr/0005-update-traefik-from-the-panel.md). Downloads live in the
// data directory, so the Panel needs no privileges; the Traefik the administrator
// installed is never touched.
package traefikupdate

import (
	"context"
	"errors"
	"net/http"
	"time"
)

var errNotImplemented = errors.New("not implemented")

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
type Updater struct{ cfg Config }

// New builds an Updater and reads the journal.
func New(cfg Config) *Updater { return &Updater{cfg: cfg} }

// Status returns the current state. It never blocks on the work.
func (u *Updater) Status() Status { return Status{Phase: Idle, Action: ActionUpdate} }

// Update starts installing version, a 3.x release newer than the running one. The
// work happens in Run; the status is already Downloading when Update returns nil.
func (u *Updater) Update(ctx context.Context, version string) error { return errNotImplemented }

// Revert starts returning to the Traefik that ran before the latest update. The
// status is already Restarting when it returns nil.
func (u *Updater) Revert() error { return errNotImplemented }

// Run finishes or cleans up what a previous Panel process left behind, then does
// the work Update and Revert ask for, until ctx is done. It returns after the
// work in progress has stopped.
func (u *Updater) Run(ctx context.Context) { <-ctx.Done() }
