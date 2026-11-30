// Package traefik holds the Panel's view of the Traefik process: how to make it
// pick up a changed static configuration. Later stages add the Traefik API
// client and the acme.json reader here.
package traefik

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// ControllerEnv names the environment variable that selects the controller.
const ControllerEnv = "HPM_TRAEFIK_CONTROLLER"

// S6ServiceDirEnv overrides the s6 service directory the "s6" controller
// restarts. DefaultS6ServiceDir is where s6-overlay links the Traefik service.
const (
	S6ServiceDirEnv     = "HPM_S6_SERVICE_DIR"
	DefaultS6ServiceDir = "/run/service/traefik"
)

// Controller makes Traefik pick up a changed static configuration.
//
// Dynamic config needs no controller: Traefik's file provider watches the
// dynamic directory and reloads by itself. Only static config (entrypoints,
// providers, API) needs a restart.
type Controller interface {
	// Restart is called when the content of the static config changed.
	Restart(ctx context.Context) error
}

// None does nothing. It is the default, used in development and tests, and
// for the systemd packaging where a path unit watches traefik.yml and restarts
// Traefik itself, so the Panel needs no privileges.
type None struct{}

// Restart does nothing.
func (None) Restart(context.Context) error { return nil }

// S6 restarts Traefik in the Docker image, where s6-overlay supervises it.
// `s6-svc -r` sends the service TERM and s6-supervise starts it again, so the
// new static config is read by a fresh process. The Panel needs no privilege
// beyond the control permission the image grants its user on that one service.
type S6 struct {
	// Binary is the s6-svc executable, looked up on PATH when it has no slash.
	Binary string
	// ServiceDir is the supervised service directory, e.g. /run/service/traefik.
	ServiceDir string
}

// NewS6 returns a controller for the s6 service directory serviceDir.
func NewS6(serviceDir string) *S6 { return &S6{Binary: "s6-svc", ServiceDir: serviceDir} }

// Restart runs `s6-svc -r <service dir>`. s6-svc returns as soon as the signal
// is sent, so this does not wait for Traefik to be back up. A failure carries
// the command's output, which is where s6 explains itself ("supervisor not
// listening", "permission denied").
func (s *S6) Restart(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, s.Binary, "-r", s.ServiceDir)
	// Without this a killed command whose child kept the output pipe open would
	// make Restart wait for that child after the context ended.
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			err = errors.Join(err, ctxErr)
		}
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return fmt.Errorf("%s -r %s: %w: %s", s.Binary, s.ServiceDir, err, msg)
		}
		return fmt.Errorf("%s -r %s: %w", s.Binary, s.ServiceDir, err)
	}
	return nil
}

// FromName returns the controller called name; the empty name selects "none".
// Unknown names are an error so a typo in the environment cannot silently turn
// restarts off.
func FromName(name string) (Controller, error) {
	switch strings.TrimSpace(name) {
	case "", "none":
		return None{}, nil
	case "s6":
		dir := os.Getenv(S6ServiceDirEnv)
		if dir == "" {
			dir = DefaultS6ServiceDir
		}
		return NewS6(dir), nil
	default:
		return nil, fmt.Errorf("unknown %s %q: supported values are \"none\" and \"s6\"", ControllerEnv, name)
	}
}
