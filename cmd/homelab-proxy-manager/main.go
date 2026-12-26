// Command homelab-proxy-manager runs the Panel.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/api"
	"github.com/mitto98/homelab-proxy-manager/internal/apply"
	"github.com/mitto98/homelab-proxy-manager/internal/fallback"
	"github.com/mitto98/homelab-proxy-manager/internal/lock"
	"github.com/mitto98/homelab-proxy-manager/internal/logtail"
	"github.com/mitto98/homelab-proxy-manager/internal/probe"
	"github.com/mitto98/homelab-proxy-manager/internal/render"
	"github.com/mitto98/homelab-proxy-manager/internal/secrets"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
	"github.com/mitto98/homelab-proxy-manager/internal/traefik"
	"github.com/mitto98/homelab-proxy-manager/internal/traefikupdate"
	"github.com/mitto98/homelab-proxy-manager/internal/update"
	"github.com/mitto98/homelab-proxy-manager/internal/version"
	"github.com/mitto98/homelab-proxy-manager/web"
)

func main() {
	c := &cli{
		stdout:  os.Stdout,
		stderr:  os.Stderr,
		dataDir: func() string { return env("HPM_DATA_DIR", "./data") },
		serve:   run,
		exec:    syscall.Exec,
	}
	os.Exit(c.execute(os.Args[1:]))
}

func run(ctx context.Context) error {
	dataDir := env("HPM_DATA_DIR", "./data")
	listen := env("HPM_LISTEN", ":81")

	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return err
	}
	// One Panel per data directory, for its whole life and before anything
	// else touches the files: restore takes the same lock.
	lk, err := lock.Acquire(dataDir)
	if err != nil {
		return err
	}
	defer lk.Close()

	// Fail fast: a wrong-size or unreadable secret.key must stop startup, never
	// be regenerated (that would orphan every stored secret).
	sec, err := secrets.Open(dataDir, slog.Default())
	if err != nil {
		return err
	}
	slog.Info("secret key ready", "file", filepath.Join(dataDir, secrets.KeyFileName))

	st, err := store.Open(ctx, filepath.Join(dataDir, "panel.db"), store.WithCipher(sec))
	if err != nil {
		return err
	}
	defer st.Close()

	ctrl, err := traefik.FromName(os.Getenv(traefik.ControllerEnv))
	if err != nil {
		return err
	}
	// The fallback page is served by the Panel and reached through Traefik, so
	// Traefik needs the Panel's address. A bad one only means the default is
	// used; it must not stop the Panel.
	var applyOpts []apply.Option
	if u, err := fallback.PanelURL(listen); err != nil {
		slog.Warn("cannot tell where Traefik reaches the Panel; using the default for the fallback page",
			"listen", listen, "default", apply.DefaultPanelURL, "error", err)
	} else {
		applyOpts = append(applyOpts, apply.WithPanelURL(u))
	}
	applier, err := apply.New(st, ctrl, dataDir, applyOpts...)
	if err != nil {
		return err
	}
	// Render everything from the database once, repairing a restored backup or a
	// deleted file. Failing here is deliberate: the Panel would otherwise show a
	// state Traefik is not running.
	if err := applier.Start(ctx); err != nil {
		return fmt.Errorf("write Traefik config: %w", err)
	}

	// Check Traefik's version in the background: it usually starts alongside the
	// Panel, so the check retries a few times, and it only ever logs. It never
	// delays or fails startup.
	go func() {
		settings, err := st.GetSettings(ctx)
		if err != nil {
			slog.Warn("traefik version check skipped: cannot read settings", "error", err)
			return
		}
		traefik.CheckVersion(ctx, traefik.NewClient(traefik.LoopbackURL(settings.APIPort)), slog.Default(), 5, 2*time.Second)
	}()

	// Traefik never rotates its access log; keep it under 10 MiB (ADR 0001).
	go func() {
		accessLog := filepath.Join(applier.LogsDir(), render.AccessLogFile)
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			if err := logtail.Cap(accessLog, 10<<20); err != nil {
				slog.Warn("cannot cap the access log", "file", accessLog, "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()

	// Probe each enabled host's upstream in the background (architecture 7.7).
	// The status endpoints read its cache only. On the way out, stop it and wait
	// until its in-flight dials have ended.
	prober := probe.New(st.ListHosts, probe.WithErrorHandler(func(err error) {
		slog.Warn("upstream probe: cannot list hosts", "error", err)
	}))
	probeCtx, stopProbe := context.WithCancel(ctx)
	probeDone := make(chan struct{})
	go func() { defer close(probeDone); prober.Run(probeCtx) }()
	defer func() { stopProbe(); <-probeDone }()

	// Ask GitHub once a day for newer releases, unless turned off in Settings
	// (ADR 0004). Being offline only logs a warning.
	updates := update.New(os.Getenv(update.BaseURLEnv), func(ctx context.Context) (bool, error) {
		s, err := st.GetSettings(ctx)
		return s.CheckUpdates, err
	})
	updatesCtx, stopUpdates := context.WithCancel(ctx)
	updatesDone := make(chan struct{})
	go func() { defer close(updatesDone); updates.Run(updatesCtx) }()
	defer func() { stopUpdates(); <-updatesDone }()

	// Only the Docker image uses the s6 controller, and it brings its own Traefik.
	_, bundled := ctrl.(*traefik.S6)
	opts := []api.Option{api.WithUpstreamProbe(prober), api.WithUpdateChecker(updates, bundled)}

	// Download and switch Traefik versions in the background (ADR 0005). The
	// Updater is only built where it is supported, so the API answers 409 elsewhere.
	if traefikUpdateSupported(os.Getenv, bundled, runtime.GOARCH) {
		updater := traefikupdate.New(traefikupdate.Config{
			DataDir:   dataDir,
			Installed: os.Getenv("TRAEFIK_BIN"),
			// The API port is read on each call: the administrator may have changed it.
			Running: func(ctx context.Context) (string, error) {
				settings, err := st.GetSettings(ctx)
				if err != nil {
					return "", err
				}
				return traefik.NewClient(traefik.LoopbackURL(settings.APIPort)).Version(ctx)
			},
			Restart: applier.RestartTraefik,
			BaseURL: os.Getenv(traefikupdate.BaseURLEnv),
		})
		updaterCtx, stopUpdater := context.WithCancel(ctx)
		updaterDone := make(chan struct{})
		go func() { defer close(updaterDone); updater.Run(updaterCtx) }()
		defer func() { stopUpdater(); <-updaterDone }()
		opts = append(opts, api.WithTraefikUpdater(updater))
	}

	handler, err := api.New(st, applier, web.Dist(), opts...)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Addr:              listen,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	slog.Info("starting", "version", version.Version, "listen", listen, "data", dataDir)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// traefikUpdateSupported says whether this installation can update Traefik from
// the Panel. The package install sets HPM_TRAEFIK_UPDATE and has an installed
// Traefik to fall back to; the Docker image brings Traefik with it, so it is
// not offered. Only the architectures the release downloads exist for.
func traefikUpdateSupported(getenv func(string) string, bundled bool, arch string) bool {
	if getenv("HPM_TRAEFIK_UPDATE") != "1" || getenv("TRAEFIK_BIN") == "" || bundled {
		return false
	}
	return arch == "amd64" || arch == "arm64"
}
