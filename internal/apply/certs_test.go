package apply

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/secrets"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
	"github.com/mitto98/homelab-proxy-manager/internal/testcert"
)

func cipher(t *testing.T, b byte) *secrets.Service {
	t.Helper()
	c, err := secrets.New(bytes.Repeat([]byte{b}, secrets.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// setupCerts is setup with a store that can encrypt keys.
func setupCerts(t *testing.T, opts ...Option) *env {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"), store.WithCipher(cipher(t, 3)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	data := filepath.Join(t.TempDir(), "data")
	ctrl := &recorder{}
	a, err := New(st, ctrl, data, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return &env{st: st, a: a, ctrl: ctrl, data: data}
}

func (e *env) certsDir() string { return filepath.Join(e.data, CertsDir) }

func (e *env) certFiles(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(e.certsDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, en := range entries {
		names = append(names, en.Name())
	}
	return names
}

func (e *env) addCert(t *testing.T, name string, names ...string) (model.CustomCertificate, testcert.Cert) {
	t.Helper()
	c := testcert.SelfSigned(t, testcert.Options{}, names...)
	p, err := model.ParseCertificate(c.CertPEM, c.KeyPEM, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var out model.CustomCertificate
	if _, err := e.a.Apply(context.Background(), func(tx *store.Tx) (err error) {
		out, err = tx.CreateCertificate(context.Background(), name, p)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return out, c
}

func (e *env) createWithCert(t *testing.T, domain string, certID int64) model.Host {
	t.Helper()
	h := newHost(domain)
	h.CustomCertificateID = &certID
	var out model.Host
	if _, err := e.a.Apply(context.Background(), func(tx *store.Tx) (err error) {
		out, err = tx.CreateHost(context.Background(), h)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func (e *env) setHostCert(t *testing.T, h model.Host, certID *int64) Result {
	t.Helper()
	h.CustomCertificateID = certID
	if certID == nil {
		h.ForceHTTPS, h.HSTSEnabled = false, false
	}
	res, err := e.a.Apply(context.Background(), func(tx *store.Tx) error {
		_, err := tx.UpdateHost(context.Background(), h)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

var certName = regexp.MustCompile(`^[0-9]+-[0-9a-f]{8}\.pem$`)

func TestCustomCertificateFileIsWrittenPrivately(t *testing.T) {
	e := setupCerts(t)
	cert, c := e.addCert(t, "wild", "app.example.com")
	h := e.createWithCert(t, "app.example.com", cert.ID)

	files := e.certFiles(t)
	if len(files) != 1 || !certName.MatchString(files[0]) {
		t.Fatalf("files under certs/: %v", files)
	}
	path := filepath.Join(e.certsDir(), files[0])

	// Content: the chain, then the key, one PEM that both certFile and keyFile name.
	got := e.read(t, path)
	if !strings.HasPrefix(got, strings.TrimSpace(c.CertPEM)) || !strings.Contains(got, "BEGIN PRIVATE KEY") ||
		strings.Index(got, "BEGIN PRIVATE KEY") < strings.Index(got, "BEGIN CERTIFICATE") {
		t.Errorf("combined file:\n%s", got)
	}
	dyn := e.read(t, e.dynamicPath())
	if strings.Count(dyn, path) != 2 {
		t.Errorf("panel.yml must name %s as certFile and keyFile:\n%s", path, dyn)
	}
	if strings.Contains(dyn, "PRIVATE KEY") {
		t.Errorf("panel.yml has the key:\n%s", dyn)
	}
	if !strings.Contains(dyn, "host-"+itoa(h.ID)+"-ep-1-https:") {
		t.Errorf("no https router:\n%s", dyn)
	}

	// Modes: 0700 directory, 0600 file (not on Windows, where modes do not exist).
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(e.certsDir()); st.Mode().Perm() != 0o700 {
			t.Errorf("certs/ mode %v, want 0700", st.Mode().Perm())
		}
		if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
			t.Errorf("certificate file mode %v, want 0600", st.Mode().Perm())
		}
	}
	// The directory is a sibling of dynamic/, never inside it.
	if entries, _ := os.ReadDir(filepath.Join(e.data, DynamicDir)); len(entries) != 1 || entries[0].Name() != DynamicFile {
		t.Errorf("dynamic/ must hold only panel.yml, has %v", entries)
	}
	// A certificate change never touches traefik.yml.
	if e.ctrl.count() != 1 { // only the very first static write
		t.Errorf("restarts: %d", e.ctrl.count())
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func newTestLogger(w io.Writer) *slog.Logger { return slog.New(slog.NewTextHandler(w, nil)) }

// A tight directory stays tight: an existing certs/ with a looser mode is fixed.
func TestCertsDirectoryModeIsEnforced(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no unix modes")
	}
	e := setupCerts(t)
	if err := os.MkdirAll(e.certsDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(e.certsDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	cert, _ := e.addCert(t, "c", "a.example.com")
	e.createWithCert(t, "a.example.com", cert.ID)
	if st, _ := os.Stat(e.certsDir()); st.Mode().Perm() != 0o700 {
		t.Errorf("certs/ mode %v, want 0700", st.Mode().Perm())
	}
}

// No certificate in use: no certs/ directory, no tls section, nothing new.
func TestNoCertificatesNoCertsDirectory(t *testing.T) {
	e := setupCerts(t)
	e.create(t, "plain.example.com")
	if _, err := os.Stat(e.certsDir()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("certs/ exists without a certificate in use: %v", err)
	}
	// A certificate no host uses is not written either: its key stays encrypted.
	e.addCert(t, "unused", "x.example.com")
	if files := e.certFiles(t); len(files) != 0 {
		t.Errorf("an unused certificate was written to disk: %v", files)
	}
	if strings.Contains(e.read(t, e.dynamicPath()), "tls:\n") {
		t.Error("tls section without a certificate in use")
	}
}

// The order the spike recommends: new file, then panel.yml, then delete the
// unreferenced one. The hook runs while the temporary file of each write exists.
func TestReplacingACertificateWritesNewFileThenPanelThenDeletesOld(t *testing.T) {
	var seen [][]string
	var dir string
	e := setupCerts(t, func(a *Applier) {
		a.afterTempWritten = func(d string) {
			entries, _ := os.ReadDir(d)
			var names []string
			for _, en := range entries {
				if !strings.HasSuffix(en.Name(), ".tmp") {
					names = append(names, filepath.Base(d)+"/"+en.Name())
				}
			}
			if d == dir {
				seen = append(seen, names)
			}
		}
	})
	cert, _ := e.addCert(t, "c", "a.example.com")
	e.createWithCert(t, "a.example.com", cert.ID)
	oldFiles := e.certFiles(t)
	if len(oldFiles) != 1 {
		t.Fatalf("files: %v", oldFiles)
	}
	dir = e.certsDir()

	// Replace under the same id.
	c2 := testcert.SelfSigned(t, testcert.Options{Serial: 2}, "a.example.com")
	p2, err := model.ParseCertificate(c2.CertPEM, c2.KeyPEM, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	oldDyn := e.read(t, e.dynamicPath())
	if _, err := e.a.Apply(context.Background(), func(tx *store.Tx) error {
		_, err := tx.UpdateCertificate(context.Background(), cert.ID, "c", p2)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	newFiles := e.certFiles(t)
	if len(newFiles) != 1 || newFiles[0] == oldFiles[0] {
		t.Fatalf("files after replace: %v (was %v): the name must change with the content", newFiles, oldFiles)
	}
	if e.read(t, e.dynamicPath()) == oldDyn || !strings.Contains(e.read(t, e.dynamicPath()), newFiles[0]) {
		t.Error("panel.yml does not name the new file: Traefik would not reload")
	}
	// While the new file was being written (its temp file existed) the old one
	// was still there: the delete comes last.
	if len(seen) == 0 || !contains(seen[len(seen)-1], "certs/"+oldFiles[0]) {
		t.Errorf("the old file must still exist while the new one is written: %v", seen)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// If the certificate file cannot be written, panel.yml must not name it. A
// regular file where certs/ should be makes the write fail for any user,
// root included.
func TestCertFileFailureLeavesPanelYmlAlone(t *testing.T) {
	e := setupCerts(t)
	e.create(t, "plain.example.com")
	before := e.read(t, e.dynamicPath())
	if err := os.WriteFile(e.certsDir(), []byte("in the way"), 0o600); err != nil {
		t.Fatal(err)
	}

	c := testcert.SelfSigned(t, testcert.Options{}, "a.example.com")
	p, _ := model.ParseCertificate(c.CertPEM, c.KeyPEM, time.Now())
	_, err := e.a.Apply(context.Background(), func(tx *store.Tx) error {
		cert, err := tx.CreateCertificate(context.Background(), "c", p)
		if err != nil {
			return err
		}
		h := newHost("a.example.com")
		h.CustomCertificateID = &cert.ID
		_, err = tx.CreateHost(context.Background(), h)
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "certs") {
		t.Fatalf("expected a certificate write error, got %v", err)
	}
	if e.read(t, e.dynamicPath()) != before {
		t.Error("panel.yml changed although its certificate file could not be written")
	}
	// The change is stored (the database is the truth) and repaired later.
	if hs, _ := e.st.ListHosts(context.Background()); len(hs) != 2 {
		t.Errorf("hosts: %d, want the committed change", len(hs))
	}
}

func TestUnreferencedCertFilesAreDeletedAndOthersKept(t *testing.T) {
	e := setupCerts(t)
	cert, _ := e.addCert(t, "c", "a.example.com")
	h := e.createWithCert(t, "a.example.com", cert.ID)
	files := e.certFiles(t)
	if len(files) != 1 {
		t.Fatal(files)
	}
	// Files the Panel did not write are never touched, nor directories; its own
	// leftovers (stale certificates and interrupted temp files) are removed.
	for name, content := range map[string]string{
		"README.txt":             "mine",
		"7-deadbeef.pem":         "stale",
		".5-cafebabe.pem.1.tmp":  "interrupted",
		"7-deadbeef.pem.bak":     "backup of a stale file",
		"not-a-cert-name.pem":    "keep",
		"7-DEADBEEF.pem":         "uppercase hex is not ours",
		"12345678-deadbeef.pems": "keep",
	} {
		if err := os.WriteFile(filepath.Join(e.certsDir(), name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(e.certsDir(), "9-aaaaaaaa.pem"), 0o700); err != nil {
		t.Fatal(err)
	}
	e.setHostCert(t, h, &cert.ID) // any apply runs the cleanup

	have := map[string]bool{}
	for _, n := range e.certFiles(t) {
		have[n] = true
	}
	for _, gone := range []string{"7-deadbeef.pem", ".5-cafebabe.pem.1.tmp"} {
		if have[gone] {
			t.Errorf("%s should have been deleted", gone)
		}
	}
	for _, kept := range []string{files[0], "README.txt", "7-deadbeef.pem.bak", "not-a-cert-name.pem", "7-DEADBEEF.pem", "12345678-deadbeef.pems", "9-aaaaaaaa.pem"} {
		if !have[kept] {
			t.Errorf("%s should have been kept", kept)
		}
	}

	// Switching the host off the certificate removes its file too.
	e.setHostCert(t, h, nil)
	if have := e.certFiles(t); contains(have, files[0]) {
		t.Errorf("the file of an unused certificate was kept: %v", have)
	}
	if strings.Contains(e.read(t, e.dynamicPath()), "certFile") {
		t.Error("panel.yml still lists the certificate")
	}
}

// Disabling a host stops its certificate from being served and written.
func TestDisabledHostCertificateIsNotWritten(t *testing.T) {
	e := setupCerts(t)
	cert, _ := e.addCert(t, "c", "a.example.com")
	h := e.createWithCert(t, "a.example.com", cert.ID)
	h.Enabled = false
	if _, err := e.a.Apply(context.Background(), func(tx *store.Tx) error {
		_, err := tx.UpdateHost(context.Background(), h)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if files := e.certFiles(t); len(files) != 0 {
		t.Errorf("a disabled host's key is on disk: %v", files)
	}
}

// Start repairs a deleted or tampered certificate file, like panel.yml.
func TestStartRewritesMissingCertFile(t *testing.T) {
	e := setupCerts(t)
	cert, _ := e.addCert(t, "c", "a.example.com")
	e.createWithCert(t, "a.example.com", cert.ID)
	name := e.certFiles(t)[0]
	path := filepath.Join(e.certsDir(), name)
	want := e.read(t, path)

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := e.a.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := e.read(t, path); got != want {
		t.Error("the certificate file was not restored")
	}
	if err := os.WriteFile(path, []byte("tampered"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := e.a.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(path)
	if got := e.read(t, path); got != want || (runtime.GOOS != "windows" && st.Mode().Perm() != 0o600) {
		t.Errorf("tampered file not restored with mode 0600 (mode %v)", st.Mode().Perm())
	}
}

// A key that cannot be decrypted (secret.key replaced) must not stop the Panel
// or any other change: that certificate is skipped and logged.
func TestUnreadableKeyDoesNotBlockTheApplier(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "t.db")
	data := filepath.Join(t.TempDir(), "data")
	ctx := context.Background()

	st, err := store.Open(ctx, dbPath, store.WithCipher(cipher(t, 1)))
	if err != nil {
		t.Fatal(err)
	}
	a, _ := New(st, &recorder{}, data)
	e := &env{st: st, a: a, data: data}
	cert, _ := e.addCert(t, "c", "a.example.com")
	h := e.createWithCert(t, "a.example.com", cert.ID)
	st.Close()

	// Same database, another key.
	st, err = store.Open(ctx, dbPath, store.WithCipher(cipher(t, 2)))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var logs bytes.Buffer
	a, _ = New(st, &recorder{}, data, WithLogger(newTestLogger(&logs)))
	e = &env{st: st, a: a, data: data}
	if err := a.Start(ctx); err != nil {
		t.Fatalf("Start failed because of an unreadable key: %v", err)
	}
	if !strings.Contains(logs.String(), "private key cannot be read") {
		t.Errorf("not logged: %q", logs.String())
	}
	if files := e.certFiles(t); len(files) != 0 {
		t.Errorf("a certificate whose key cannot be read was kept on disk: %v", files)
	}
	dyn := e.read(t, e.dynamicPath())
	if !strings.Contains(dyn, "host-"+itoa(h.ID)+"-ep-1-https:") || strings.Contains(dyn, "certFile") {
		t.Errorf("the host must still render, with no certificate entry:\n%s", dyn)
	}
	// Other changes go through.
	e.create(t, "other.example.com")
}
