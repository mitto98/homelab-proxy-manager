// Package apply is the pipeline that turns a change to the Panel's data into
// Traefik's files (docs/architecture.md section 7.1). It owns the single writer
// mutex, and it is the only code that writes the generated files.
//
// # Failure semantics
//
// Before commit, everything is atomic: if the change function, rendering or
// validation fails, the transaction rolls back and no file is touched.
//
// After commit the database is the truth and the files are derived. If writing
// a file fails (disk full, permissions), Apply returns the error although the
// change is stored; the files are then stale until the next Apply or the next
// Panel start repairs them, because both rewrite every file whose content
// differs. This is deliberate: the alternative, undoing a committed change,
// would need a second transaction that can fail the same way.
//
// A failed Restart is not an error of the request. The static config is
// already on disk, the change is stored, and Traefik picks the file up on its
// next start; the failure is logged and reported in [Result].
package apply

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/render"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
	"github.com/mitto98/homelab-proxy-manager/internal/traefik"
)

// File names inside the data directory (docs/architecture.md section 7.2).
const (
	StaticFile  = "traefik.yml"
	DynamicDir  = "dynamic"
	DynamicFile = "panel.yml"
	// EnvFile holds the DNS provider's credentials as NAME=value lines, mode 0600.
	// The container's run script and the systemd unit's EnvironmentFile= read it.
	EnvFile = "traefik.env"
	// CertsDir holds the custom certificate files (certificate chain and private
	// key in one PEM, mode 0600). It is a sibling of DynamicDir on purpose: a
	// file inside the watched directory is a stray file to the status warning,
	// and a subdirectory is not watched at all (docs/architecture.md 7.3).
	CertsDir = "certs"
	// LogsDir holds Traefik's log files, written by Traefik and read by the
	// Panel's Logs page. Traefik rotates traefik.log itself; the Panel caps
	// access.log.
	LogsDir = "logs"
	// ACMEFile is written by Traefik; the static config only points at it. The
	// Panel's one write to it is dropStaleStaging.
	ACMEFile = "acme.json"
)

// InvalidConfigError reports that the rendered configuration failed validation.
// Nothing was stored and no file changed.
type InvalidConfigError struct{ Err error }

func (e *InvalidConfigError) Error() string { return "rendered config is invalid: " + e.Err.Error() }
func (e *InvalidConfigError) Unwrap() error { return e.Err }

// Result describes what an apply did to the files.
type Result struct {
	// DynamicChanged and StaticChanged say whether the file's content differed
	// from what was on disk and was rewritten.
	DynamicChanged bool
	StaticChanged  bool
	// EnvChanged says the same for traefik.env.
	EnvChanged bool
	// StagingDropped is true when stale staging certificates were removed from
	// acme.json.
	StagingDropped bool
	// Restarted is true when the controller was asked to restart Traefik.
	Restarted bool
	// RestartErr is the controller's error, if any. It does not fail the apply.
	RestartErr error
}

// Applier runs the pipeline. Create it with [New]; it is safe for concurrent use.
type Applier struct {
	st       *store.Store
	ctrl     traefik.Controller
	staticP  string // <data>/traefik.yml
	acmeP    string // <data>/acme.json
	dynDir   string // <data>/dynamic
	certsDir string // <data>/certs
	logsDir  string // <data>/logs
	log      *slog.Logger

	// validate checks the rendered model; tests replace it to force failures.
	validate func(render.Model) error
	// afterTempWritten, set by tests, runs while the temporary file exists.
	afterTempWritten func(dir string)

	// lastApply is the unix-nano time files were last written, 0 if never in
	// this run. Atomic so readers (the status API) never wait for the writer lock.
	lastApply atomic.Int64
	now       func() time.Time

	mu sync.Mutex // the single writer lock: one pipeline run at a time
}

// Option customises an Applier.
type Option func(*Applier)

// WithLogger sets the logger; the default is slog.Default().
func WithLogger(l *slog.Logger) Option { return func(a *Applier) { a.log = l } }

// WithValidator replaces the validation step. It exists for tests that need
// the pipeline to fail after rendering.
func WithValidator(fn func(render.Model) error) Option { return func(a *Applier) { a.validate = fn } }

// New returns an Applier writing under dataDir: <dataDir>/traefik.yml and
// <dataDir>/dynamic/panel.yml. dataDir is made absolute because the path of the
// dynamic directory is written into traefik.yml and Traefik must find it from
// its own working directory.
func New(st *store.Store, ctrl traefik.Controller, dataDir string, opts ...Option) (*Applier, error) {
	abs, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, fmt.Errorf("data directory: %w", err)
	}
	a := &Applier{
		st:       st,
		ctrl:     ctrl,
		staticP:  filepath.Join(abs, StaticFile),
		acmeP:    filepath.Join(abs, ACMEFile),
		dynDir:   filepath.Join(abs, DynamicDir),
		certsDir: filepath.Join(abs, CertsDir),
		logsDir:  filepath.Join(abs, LogsDir),
		log:      slog.Default(),
		validate: render.Model.Validate,
		now:      time.Now,
	}
	for _, o := range opts {
		o(a)
	}
	return a, nil
}

// Apply runs the pipeline: change is called with a transaction, the result is
// rendered and validated from that same transaction, and only then committed
// and written. An error from change is returned unchanged so callers can
// recognise it (for example a conflicting domain); a validation failure is an
// *[InvalidConfigError]. The mutex is held until the files are written.
func (a *Applier) Apply(ctx context.Context, change func(*store.Tx) error) (Result, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.run(ctx, change)
}

// Start renders everything from the database and writes the files, creating
// the directories if needed. Call it once at Panel start: it repairs a restored
// backup or a hand-deleted or corrupted file. An error is fatal for the
// Panel, which should not serve a state it cannot publish to Traefik.
func (a *Applier) Start(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	res, err := a.run(ctx, nil)
	if err != nil {
		return err
	}
	a.log.Info("traefik config written", "static_changed", res.StaticChanged, "dynamic_changed", res.DynamicChanged)
	return nil
}

// LastApply returns when the pipeline last wrote a generated file, or the zero
// time if it has not in this run. The status model uses it: Traefik needs a
// couple of seconds to load a change, and a router missing right after an apply
// is "applying", not failed. It is kept in memory on purpose; after a Panel
// restart there is nothing to wait for that the Panel started.
func (a *Applier) LastApply() time.Time {
	n := a.lastApply.Load()
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(0, n)
}

// DynamicDir is the directory Traefik's file provider watches. The system
// status looks in it for files the Panel does not own.
func (a *Applier) DynamicDir() string { return a.dynDir }

// LogsDir is the directory Traefik writes its log files into.
func (a *Applier) LogsDir() string { return a.logsDir }

// ACMEPath is the absolute path of acme.json, for listing issued certificates.
func (a *Applier) ACMEPath() string { return a.acmeP }

func (a *Applier) run(ctx context.Context, change func(*store.Tx) error) (Result, error) {
	var dynamic, static, envFile []byte
	var certFiles []render.CertFile
	var stale func(resolver string, names []string) bool
	err := a.st.WithTx(ctx, func(tx *store.Tx) error {
		// 1. Apply the change.
		if change != nil {
			if err := change(tx); err != nil {
				return err
			}
		}
		// 2. Render from this transaction's view of the data.
		settings, err := tx.GetSettings(ctx)
		if err != nil {
			return fmt.Errorf("read settings: %w", err)
		}
		hosts, err := tx.ListHosts(ctx)
		if err != nil {
			return fmt.Errorf("read hosts: %w", err)
		}
		resolvers, err := tx.ListResolvers(ctx)
		if err != nil {
			return fmt.Errorf("read resolvers: %w", err)
		}
		entrypoints, err := tx.ListEntrypoints(ctx)
		if err != nil {
			return fmt.Errorf("read entrypoints: %w", err)
		}
		accessLists, err := tx.ListAccessLists(ctx)
		if err != nil {
			return fmt.Errorf("read access lists: %w", err)
		}
		certs, err := a.loadCertificates(ctx, tx, hosts)
		if err != nil {
			return err
		}
		// The provider name only; the credentials go to traefik.env below. This
		// read cannot fail on an unreadable secret.key, unlike GetDNS.
		dnsProvider, err := tx.DNSProvider(ctx)
		if err != nil {
			return fmt.Errorf("read DNS provider: %w", err)
		}
		m := render.Build(render.Input{
			Settings: settings, Hosts: hosts, Resolvers: resolvers, Entrypoints: entrypoints, DNSProvider: dnsProvider,
			DynamicDir: a.dynDir, ACMEStorage: a.acmeP,
			Certificates: certs, AccessLists: accessLists, CertsDir: a.certsDir,
			LogsDir: a.logsDir,
		})
		// 3. Validate; returning an error rolls the transaction back.
		if err := a.validate(m); err != nil {
			return &InvalidConfigError{Err: err}
		}
		if dynamic, err = m.DynamicYAML(); err != nil {
			return err
		}
		// Traefik's file provider runs the dynamic file through Go's
		// text/template, so a user-supplied "{{ env \"X\" }}" would be executed
		// (leaking the environment) and a malformed one freezes all reloads.
		// Reject instead of trying to escape every field.
		if bytes.Contains(dynamic, []byte("{{")) {
			return &InvalidConfigError{Err: errors.New("the rendered dynamic config contains \"{{\", which Traefik's file provider would execute as a Go template")}
		}
		if static, err = m.StaticYAML(); err != nil {
			return err
		}
		certFiles = m.CertFiles
		stale = staleStaging(hosts, resolvers)
		if envFile, err = a.renderEnv(ctx, tx); err != nil {
			return err
		}
		return nil
		// 4. WithTx commits when this function returns nil.
	})
	if err != nil {
		return Result{}, err
	}

	// 5. Write the files.
	res, err := a.publish(dynamic, static, envFile, certFiles, stale)
	if err != nil {
		return res, err
	}
	// 6. Restart Traefik only if the static config or the env file content
	// changed, or acme.json was edited: Traefik reads all three once, at start.
	if res.StaticChanged || res.EnvChanged || res.StagingDropped {
		res.Restarted = true
		if err := a.ctrl.Restart(ctx); err != nil {
			res.RestartErr = err
			a.log.Error("restart traefik failed; the new static config is on disk and applies at its next start", "error", err)
		}
	}
	return res, nil
}

// publish writes the dynamic file first, then the static one. Files are only
// replaced when their content differs, which also keeps Traefik's file watcher
// quiet for changes that do not alter a file.
func (a *Applier) publish(dynamic, static, envFile []byte, certFiles []render.CertFile, stale func(resolver string, names []string) bool) (res Result, err error) {
	// Record the time even when a later write fails: the dynamic file may
	// already have changed, and Traefik is then reloading.
	defer func() {
		if res.DynamicChanged || res.StaticChanged || res.EnvChanged || res.StagingDropped {
			a.lastApply.Store(a.now().UnixNano())
		}
	}()
	for _, d := range []string{filepath.Dir(a.staticP), a.dynDir, a.logsDir} {
		if err := os.MkdirAll(d, dirMode); err != nil {
			return res, fmt.Errorf("create %s: %w (the change is stored; files are rewritten by the next apply or start)", d, err)
		}
	}
	// Certificate files first: panel.yml names them, and Traefik reads them when
	// it reloads because panel.yml changed.
	if err := a.writeCertFiles(certFiles); err != nil {
		return res, fmt.Errorf("%w (the change is stored; files are rewritten by the next apply or start)", err)
	}
	if res.DynamicChanged, err = a.writeIfChanged(a.dynDir, DynamicFile, dynamic); err != nil {
		return res, fmt.Errorf("write dynamic config: %w (the change is stored; files are rewritten by the next apply or start)", err)
	}
	if err := a.removeStaleCertFiles(certFiles); err != nil {
		return res, fmt.Errorf("remove old certificate files: %w", err)
	}
	// Before the two files below: with systemd, writing either one is what
	// restarts Traefik, which must then find acme.json already edited.
	res.StagingDropped = a.dropStaleStaging(stale)
	// The env file goes before the static config so that a restart triggered by
	// either one reads the new credentials. Mode 0600: it holds secrets.
	if res.EnvChanged, err = a.writeFileIfChanged(filepath.Dir(a.staticP), EnvFile, envFile, certFileMode); err != nil {
		return res, fmt.Errorf("write %s: %w (the change is stored; files are rewritten by the next apply or start)", EnvFile, err)
	}
	if res.StaticChanged, err = a.writeIfChanged(filepath.Dir(a.staticP), StaticFile, static); err != nil {
		return res, fmt.Errorf("write static config: %w (the change is stored; files are rewritten by the next apply or start)", err)
	}
	if res.StagingDropped && !res.StaticChanged && !res.EnvChanged {
		// The systemd path unit watches traefik.yml, not acme.json, which
		// Traefik writes itself. Replacing the file with the same content fires it.
		if err := a.replaceFile(filepath.Dir(a.staticP), StaticFile, static, fileMode); err != nil {
			return res, fmt.Errorf("write static config: %w (the change is stored; restart Traefik to apply it)", err)
		}
	}
	return res, nil
}

// loadCertificates reads the custom certificates that enabled hosts use
// and decrypts their keys into the combined PEM the renderer writes to disk. A
// key that cannot be decrypted (secret.key was replaced or the value is
// damaged) is logged and left out, not an error: failing here would make every
// later change, and the Panel's start, impossible until the certificate is
// uploaded again, and it can only be uploaded again through the Panel.
func (a *Applier) loadCertificates(ctx context.Context, tx *store.Tx, hosts []model.Host) ([]render.Certificate, error) {
	seen := map[int64]bool{}
	var out []render.Certificate
	for _, h := range hosts {
		if !h.Enabled || h.CustomCertificateID == nil || seen[*h.CustomCertificateID] {
			continue
		}
		id := *h.CustomCertificateID
		seen[id] = true
		c, err := tx.GetCertificate(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("read custom certificate %d: %w", id, err)
		}
		key, err := tx.CertificatePrivateKey(ctx, id)
		if err != nil {
			a.log.Error("custom certificate skipped: its private key cannot be read; upload the certificate again",
				"certificate", id, "name", c.Name, "error", err)
			out = append(out, render.Certificate{ID: id})
			continue
		}
		combined := append([]byte(c.CertificatePEM), key...)
		out = append(out, render.Certificate{ID: id, Combined: combined})
	}
	return out, nil
}

// renderEnv builds the content of traefik.env from the stored DNS settings. An
// unreadable credential blob (secret.key replaced, value damaged) is logged and
// rendered as no credentials, never an error: failing here would block every
// change and the Panel's start, and the credentials can only be entered again
// through the Panel. The database keeps the blob, so restoring the right key
// brings the credentials back at the next apply.
func (a *Applier) renderEnv(ctx context.Context, tx *store.Tx) ([]byte, error) {
	cfg, err := tx.GetDNS(ctx)
	if errors.Is(err, store.ErrDNSUnreadable) {
		a.log.Error("DNS provider credentials skipped: they cannot be decrypted; enter them again in Settings", "provider", cfg.Provider, "error", err)
		cfg.Env = nil
	} else if err != nil {
		return nil, fmt.Errorf("read DNS settings: %w", err)
	}
	b, err := render.EnvFile(cfg)
	if err != nil {
		return nil, &InvalidConfigError{Err: err}
	}
	return b, nil
}
