package traefiktest

import (
	"os"
	"path/filepath"
	"testing"
)

// writeSecret writes name under dir with mode 0600, the mode of a private key the
// Panel stores. Atomic: temp file, then rename.
func writeSecret(t *testing.T, dir, name, content string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(dir, name, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, name)
}

func assertMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := fi.Mode().Perm(); got != want {
		t.Errorf("%s mode %v, want %v", path, got, want)
	}
}

// Experiment 2 and 6: the file-path form, with the files in a certs/ directory next
// to (not inside) the watched dynamic/ directory, mode 0600. Separate cert and key
// files and one combined file (certificate then key) both work, EC and RSA, chain too.
func TestFilePathPEMIsServedBySNI(t *testing.T) {
	t.Parallel()
	up := upstream(t, "x")
	tr := Start(t)
	certs := filepath.Join(tr.dir, "certs")

	ec := newSelfSigned(t, keyEC, 201, "ec.test")
	rsaC := newSelfSigned(t, keyRSA, 202, "rsa.test")
	chained := newChained(t, 203, "chain.test")
	hosts := []string{"ec.test", "rsa.test", "chain.test"}

	ecPEM := writeSecret(t, certs, "1.pem", ec.certPEM)
	ecKey := writeSecret(t, certs, "1.key", ec.keyPEM)
	// One combined file: Traefik hands the same bytes to tls.X509KeyPair for both
	// sides, which finds the CERTIFICATE and the PRIVATE KEY blocks wherever they are.
	both := writeSecret(t, certs, "2.pem", rsaC.certPEM+rsaC.keyPEM)
	chainPEM := writeSecret(t, certs, "3.pem", chained.certPEM)
	chainKey := writeSecret(t, certs, "3.key", chained.keyPEM)
	for _, p := range []string{ecPEM, ecKey, both, chainPEM, chainKey} {
		assertMode(t, p, 0o600)
	}

	tr.WriteDynamic("panel", panelYAML(up.URL, hosts,
		certRef{ecPEM, ecKey}, certRef{both, both}, certRef{chainPEM, chainKey}))
	waitRouters(tr, hosts...)

	assertServes(tr, "ec.test", ec)
	assertServes(tr, "rsa.test", rsaC)
	if chain := assertServes(tr, "chain.test", chained); len(chain) != 2 {
		t.Errorf("chain.test: presented %d certificates, want leaf and intermediate", len(chain))
	}
}

// Experiment 3, file-path form, certificate files OUTSIDE the watched directory.
// Traefik reads the files only when it rebuilds the configuration, and only events
// in dynamic/ rebuild it. So replacing certs/1.pem and certs/1.key (atomically or
// in place) with the dynamic YAML unchanged does not change what is served; the
// next write of panel.yml does, even with identical content.
func TestFilePathReplacementOutsideWatchedDir(t *testing.T) {
	t.Parallel()
	up := upstream(t, "x")
	tr := Start(t)
	certs := filepath.Join(tr.dir, "certs")
	hosts := []string{"app.test"}

	v1 := newSelfSigned(t, keyEC, 301, "app.test")
	v2 := newSelfSigned(t, keyEC, 302, "app.test")
	v3 := newSelfSigned(t, keyEC, 303, "app.test")
	pem := writeSecret(t, certs, "1.pem", v1.certPEM)
	key := writeSecret(t, certs, "1.key", v1.keyPEM)
	yaml := panelYAML(up.URL, hosts, certRef{pem, key})

	tr.WriteDynamic("panel", yaml)
	waitRouters(tr, hosts...)
	assertServes(tr, "app.test", v1)

	// Atomic replacement (temp file and rename) of both files: no reload.
	writeSecret(t, certs, "1.pem", v2.certPEM)
	writeSecret(t, certs, "1.key", v2.keyPEM)
	staysSerial(t, tr, "app.test", 301, negativeWindow)

	// In place (truncate and write): no reload either.
	for name, content := range map[string]string{"1.pem": v3.certPEM, "1.key": v3.keyPEM} {
		if err := os.WriteFile(filepath.Join(certs, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	staysSerial(t, tr, "app.test", 301, negativeWindow)

	// Rewriting the identical dynamic file is what makes Traefik re-read the files.
	tr.WriteDynamic("panel", yaml)
	assertServes(tr, "app.test", v3)
}

// Experiment 3, file-path form, certificate files INSIDE the watched directory (as
// dynamic/c1.pem; the provider ignores files that are not .yml, .yaml or .toml, but
// still reloads on their directory events).
func TestFilePathReplacementInsideWatchedDir(t *testing.T) {
	t.Parallel()
	up := upstream(t, "x")
	tr := Start(t)
	hosts := []string{"app.test"}

	v1 := newSelfSigned(t, keyEC, 401, "app.test")
	v2 := newSelfSigned(t, keyEC, 402, "app.test")
	v3 := newSelfSigned(t, keyEC, 403, "app.test")
	dir := tr.DynamicDir()
	pem := writeSecret(t, dir, "c1.pem", v1.certPEM)
	key := writeSecret(t, dir, "c1.key", v1.keyPEM)

	tr.WriteDynamic("panel", panelYAML(up.URL, hosts, certRef{pem, key}))
	waitRouters(tr, hosts...)
	assertServes(tr, "app.test", v1)

	// Atomic replacement: a rename into the directory is an event, so the new
	// certificate is served after the throttle with the YAML untouched. The key is
	// replaced first and the certificate last; between the two renames a reload can
	// see a mismatching pair, which is why this test only asserts the end state.
	writeSecret(t, dir, "c1.key", v2.keyPEM)
	writeSecret(t, dir, "c1.pem", v2.certPEM)
	assertServes(tr, "app.test", v2)

	// In place (truncate and write): also an event on the directory.
	for _, f := range []struct{ name, content string }{{"c1.key", v3.keyPEM}, {"c1.pem", v3.certPEM}} {
		if err := os.WriteFile(filepath.Join(dir, f.name), []byte(f.content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	assertServes(tr, "app.test", v3)
}

// Experiment 3, a subdirectory of the watched directory is not watched: the
// provider adds the directory and its top-level files only.
func TestFilePathReplacementInSubdirOfWatchedDir(t *testing.T) {
	t.Parallel()
	up := upstream(t, "x")
	tr := Start(t)
	hosts := []string{"app.test"}

	v1 := newSelfSigned(t, keyEC, 501, "app.test")
	v2 := newSelfSigned(t, keyEC, 502, "app.test")
	sub := filepath.Join(tr.DynamicDir(), "certs")
	pem := writeSecret(t, sub, "1.pem", v1.certPEM)
	key := writeSecret(t, sub, "1.key", v1.keyPEM)
	yaml := panelYAML(up.URL, hosts, certRef{pem, key})

	tr.WriteDynamic("panel", yaml)
	waitRouters(tr, hosts...)
	assertServes(tr, "app.test", v1)

	writeSecret(t, sub, "1.pem", v2.certPEM)
	writeSecret(t, sub, "1.key", v2.keyPEM)
	staysSerial(t, tr, "app.test", 501, negativeWindow)

	tr.WriteDynamic("panel", yaml)
	assertServes(tr, "app.test", v2)
}

// Experiment 3, inline form: replacing the certificate means writing panel.yml, an
// atomic rename into the watched directory, and the new leaf is served after the
// throttle. Nothing else is needed.
func TestInlineReplacement(t *testing.T) {
	t.Parallel()
	up := upstream(t, "x")
	tr := Start(t)
	hosts := []string{"app.test"}

	v1 := newSelfSigned(t, keyEC, 601, "app.test")
	v2 := newSelfSigned(t, keyRSA, 602, "app.test") // a different key type too

	tr.WriteDynamic("panel", panelYAML(up.URL, hosts, inlineRef(v1)))
	waitRouters(tr, hosts...)
	assertServes(tr, "app.test", v1)

	tr.WriteDynamic("panel", panelYAML(up.URL, hosts, inlineRef(v2)))
	assertServes(tr, "app.test", v2)
}

// The rendering slice 4.3 should use: certificate files outside the watched
// directory, named after the certificate AND its content, so that replacing a
// certificate changes panel.yml's text (a new path) and the apply pipeline's
// "write only if changed" cannot skip the write that makes Traefik re-read the
// files. The old file is deleted afterwards; that is not an event Traefik sees.
func TestFilePathReplacementByNewName(t *testing.T) {
	t.Parallel()
	up := upstream(t, "x")
	tr := Start(t)
	certs := filepath.Join(tr.dir, "certs")
	hosts := []string{"app.test"}

	v1 := newSelfSigned(t, keyEC, 701, "app.test")
	v2 := newSelfSigned(t, keyRSA, 702, "app.test")
	// One combined file per certificate: chain first, then the key. Both sides of
	// the YAML name it, and a replacement is a single atomic rename.
	p1 := writeSecret(t, certs, "7-aaaa1111.pem", v1.certPEM+v1.keyPEM)
	tr.WriteDynamic("panel", panelYAML(up.URL, hosts, certRef{p1, p1}))
	waitRouters(tr, hosts...)
	assertServes(tr, "app.test", v1)

	p2 := writeSecret(t, certs, "7-bbbb2222.pem", v2.certPEM+v2.keyPEM)
	tr.WriteDynamic("panel", panelYAML(up.URL, hosts, certRef{p2, p2}))
	assertServes(tr, "app.test", v2)

	if err := os.Remove(p1); err != nil {
		t.Fatal(err)
	}
	staysSerial(t, tr, "app.test", 702, negativeWindow/2)
}
