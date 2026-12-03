package traefik

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/testcert"
)

// entry builds one acme.json certificate record the way Traefik writes it: the
// certificate is the base64 of a PEM bundle, leaf first, and the key is present
// (the reader must ignore it).
func entry(t *testing.T, main string, sans []string, notAfter time.Time) map[string]any {
	t.Helper()
	ca := testcert.NewCA(t, "test ca")
	c := ca.Issue(t, testcert.Options{NotAfter: notAfter}, append([]string{main}, sans...)...)
	return map[string]any{
		"domain":      map[string]any{"main": main, "sans": sans},
		"certificate": base64.StdEncoding.EncodeToString([]byte(c.CertPEM)),
		"key":         base64.StdEncoding.EncodeToString([]byte(c.KeyPEM)),
	}
}

func writeACME(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return writeRaw(t, raw)
}

func writeRaw(t *testing.T, raw []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "acme.json")
	if err := os.WriteFile(p, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadIssuedCertificates(t *testing.T) {
	soon := time.Now().Add(10 * 24 * time.Hour).Truncate(time.Second)
	later := time.Now().Add(80 * 24 * time.Hour).Truncate(time.Second)
	path := writeACME(t, map[string]any{
		"resolver-1": map[string]any{
			"Account": map[string]any{"Email": "a@example.com"},
			"Certificates": []any{
				entry(t, "app.example.com", []string{"www.example.com"}, later),
				// A wildcard: the main name is the apex, the wildcard is a SAN.
				entry(t, "example.org", []string{"*.example.org"}, soon),
			},
		},
		"resolver-2": map[string]any{"Certificates": nil},
		"resolver-3": nil,
	})
	st, got := ReadIssuedCertificates(path)
	if st != ACMEOK {
		t.Fatalf("status = %s", st)
	}
	if len(got) != 2 {
		t.Fatalf("got %d certificates: %+v", len(got), got)
	}
	// Soonest expiry first.
	if got[0].Main != "example.org" || got[0].Resolver != "resolver-1" ||
		len(got[0].SANs) != 1 || got[0].SANs[0] != "*.example.org" {
		t.Errorf("first = %+v", got[0])
	}
	if got[0].NotAfter == nil || !got[0].NotAfter.Equal(soon) {
		t.Errorf("first notAfter = %v, want %v", got[0].NotAfter, soon)
	}
	if got[1].Main != "app.example.com" || got[1].NotAfter == nil || !got[1].NotAfter.Equal(later) {
		t.Errorf("second = %+v", got[1])
	}
}

func TestReadIssuedCertificatesUnknownExpiry(t *testing.T) {
	good := entry(t, "ok.example.com", nil, time.Now().Add(48*time.Hour))
	path := writeACME(t, map[string]any{"resolver-1": map[string]any{"Certificates": []any{
		map[string]any{"domain": map[string]any{"main": "notbase64.example.com"}, "certificate": "!!!"},
		map[string]any{"domain": map[string]any{"main": "notpem.example.com"},
			"certificate": base64.StdEncoding.EncodeToString([]byte("hello"))},
		map[string]any{"domain": map[string]any{"main": "empty.example.com"}},
		good,
	}}})
	st, got := ReadIssuedCertificates(path)
	if st != ACMEOK || len(got) != 4 {
		t.Fatalf("status %s, %d certificates", st, len(got))
	}
	// The readable one sorts first; the three unreadable ones are listed, unknown, by name.
	if got[0].Main != "ok.example.com" || got[0].NotAfter == nil {
		t.Errorf("first = %+v", got[0])
	}
	for _, c := range got[1:] {
		if c.NotAfter != nil {
			t.Errorf("%s has an expiry", c.Main)
		}
	}
	if got[1].Main != "empty.example.com" || got[2].Main != "notbase64.example.com" || got[3].Main != "notpem.example.com" {
		t.Errorf("order = %s, %s, %s", got[1].Main, got[2].Main, got[3].Main)
	}
}

func TestReadIssuedCertificatesFileProblems(t *testing.T) {
	missing, certs := ReadIssuedCertificates(filepath.Join(t.TempDir(), "nope.json"))
	if missing != ACMEMissing || certs != nil {
		t.Errorf("missing file: %s %v", missing, certs)
	}
	for name, raw := range map[string]string{
		"malformed":  `{"resolver-1": {"Certificates": [`,
		"wrong type": `{"resolver-1": {"Certificates": "x"}}`,
		"not object": `[1, 2]`,
		"text":       `hello`,
	} {
		if st, certs := ReadIssuedCertificates(writeRaw(t, []byte(raw))); st != ACMEUnreadable || certs != nil {
			t.Errorf("%s: %s %v", name, st, certs)
		}
	}
	// Traefik creates the file empty before the first issuance: that is fine.
	for name, raw := range map[string]string{"empty": "", "blank": " \n", "no resolvers": "{}"} {
		if st, certs := ReadIssuedCertificates(writeRaw(t, []byte(raw))); st != ACMEOK || len(certs) != 0 {
			t.Errorf("%s: %s %v", name, st, certs)
		}
	}
	// A directory in place of the file cannot be read.
	if st, _ := ReadIssuedCertificates(t.TempDir()); st != ACMEUnreadable {
		t.Errorf("directory: %s", st)
	}
}

// The reader must work on a read-only file and leave it as it was.
func TestReadIssuedCertificatesDoesNotWrite(t *testing.T) {
	path := writeACME(t, map[string]any{"resolver-1": map[string]any{"Certificates": []any{
		entry(t, "a.example.com", nil, time.Now().Add(time.Hour)),
	}}})
	before, _ := os.ReadFile(path)
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	if st, got := ReadIssuedCertificates(path); st != ACMEOK || len(got) != 1 {
		t.Fatalf("read-only file: %s %v", st, got)
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Error("file changed")
	}
}
