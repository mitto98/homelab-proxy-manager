package model

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/testcert"
)

func TestParseCertificateDerivesEverythingFromTheCertificate(t *testing.T) {
	notAfter := time.Now().Add(30 * 24 * time.Hour).Truncate(time.Second)
	c := testcert.SelfSigned(t, testcert.Options{NotAfter: notAfter}, "App.Example.com", "*.Example.com", "app.example.com")
	p, err := ParseCertificate(c.CertPEM, c.KeyPEM, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	// Lower-cased, de-duplicated, in certificate order.
	if want := []string{"app.example.com", "*.example.com"}; !reflect.DeepEqual(p.Domains, want) {
		t.Errorf("domains %v, want %v", p.Domains, want)
	}
	if !p.NotAfter.Equal(notAfter) {
		t.Errorf("notAfter %v, want %v", p.NotAfter, notAfter)
	}
	if !strings.Contains(p.CertificatePEM, "BEGIN CERTIFICATE") || strings.Contains(p.CertificatePEM, "PRIVATE KEY") {
		t.Errorf("certificate pem: %q", p.CertificatePEM)
	}
	if !strings.Contains(string(p.KeyPEM), "BEGIN PRIVATE KEY") {
		t.Errorf("key pem: %q", p.KeyPEM)
	}
}

func TestParseCertificateAcceptsChainsAndKeyTypes(t *testing.T) {
	ca := testcert.NewCA(t, "Test CA")
	for name, c := range map[string]testcert.Cert{
		"chain":       ca.Issue(t, testcert.Options{}, "a.example.com"),
		"rsa":         testcert.SelfSigned(t, testcert.Options{RSA: true}, "a.example.com"),
		"chain + rsa": ca.Issue(t, testcert.Options{RSA: true}, "a.example.com"),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseCertificate(c.CertPEM, c.KeyPEM, time.Now()); err != nil {
				t.Fatal(err)
			}
		})
	}
	// A chain keeps all its certificates, leaf first.
	c := ca.Issue(t, testcert.Options{}, "a.example.com")
	p, err := ParseCertificate("some text before\n"+c.CertPEM, c.KeyPEM, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(p.CertificatePEM, "BEGIN CERTIFICATE"); n != 2 {
		t.Errorf("kept %d certificates, want 2", n)
	}
}

func TestParseCertificateKeyEncodings(t *testing.T) {
	c := testcert.SelfSigned(t, testcert.Options{RSA: true}, "a.example.com")
	// The same RSA key as PKCS#1 ("RSA PRIVATE KEY"), which openssl writes by default.
	der := x509.MarshalPKCS1PrivateKey(c.Key.(*rsa.PrivateKey))
	pkcs1 := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: der}))
	if _, err := ParseCertificate(c.CertPEM, pkcs1, time.Now()); err != nil {
		t.Errorf("PKCS#1 key: %v", err)
	}
	// Anything before the key (here EC PARAMETERS, written first by "openssl ecparam -genkey") is skipped.
	e := testcert.SelfSigned(t, testcert.Options{}, "e.example.com")
	params := string(pem.EncodeToMemory(&pem.Block{Type: "EC PARAMETERS", Bytes: []byte{6, 8, 42, 134, 72, 206, 61, 3, 1, 7}}))
	if _, err := ParseCertificate(e.CertPEM, params+e.KeyPEM, time.Now()); err != nil {
		t.Errorf("key after EC PARAMETERS: %v", err)
	}
}

// Every way an upload can be wrong, with the request field the error is about.
func TestParseCertificateRejections(t *testing.T) {
	now := time.Now()
	good := testcert.SelfSigned(t, testcert.Options{}, "a.example.com")
	other := testcert.SelfSigned(t, testcert.Options{}, "a.example.com")
	ca := testcert.NewCA(t, "Test CA")
	otherCA := testcert.NewCA(t, "Other CA")
	chained := ca.Issue(t, testcert.Options{}, "a.example.com")
	leafOnly := strings.SplitAfter(chained.CertPEM, "-----END CERTIFICATE-----\n")[0]
	expired := testcert.SelfSigned(t, testcert.Options{NotBefore: now.Add(-48 * time.Hour), NotAfter: now.Add(-time.Hour)}, "a.example.com")
	noSAN := testcert.SelfSigned(t, testcert.Options{NoSAN: true}, "a.example.com")
	encrypted := string(pem.EncodeToMemory(&pem.Block{Type: "ENCRYPTED PRIVATE KEY", Bytes: []byte("x")}))
	legacyEncrypted := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY",
		Headers: map[string]string{"Proc-Type": "4,ENCRYPTED", "DEK-Info": "AES-128-CBC,00"}, Bytes: []byte("x")}))

	cases := []struct {
		name      string
		cert, key string
		field     string
		contains  string
	}{
		{"empty certificate", "", good.KeyPEM, "certificatePem", "no PEM certificate"},
		{"not PEM", "hello", good.KeyPEM, "certificatePem", "no PEM certificate"},
		{"garbage in the block", "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n", good.KeyPEM, "certificatePem", "not a valid X.509"},
		{"key in the certificate field", good.KeyPEM, good.KeyPEM, "certificatePem", "private key"},
		{"certificate and key in one field", good.CertPEM + good.KeyPEM, good.KeyPEM, "certificatePem", "private key"},
		{"other block type", string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: []byte("x")})), good.KeyPEM, "certificatePem", "CERTIFICATE REQUEST"},
		{"chain in the wrong order", ca.PEM + leafOnly, chained.KeyPEM, "certificatePem", "chain must start"},
		{"unrelated certificate in the chain", leafOnly + otherCA.PEM, chained.KeyPEM, "certificatePem", "not the issuer"},
		{"expired", expired.CertPEM, expired.KeyPEM, "certificatePem", "expired"},
		{"no DNS names", noSAN.CertPEM, noSAN.KeyPEM, "certificatePem", "no DNS names"},
		{"empty key", good.CertPEM, "", "privateKey", "no PEM private key"},
		{"key is not PEM", good.CertPEM, "nope", "privateKey", "no PEM private key"},
		{"certificate in the key field", good.CertPEM, good.CertPEM, "privateKey", "contains a certificate"},
		{"encrypted PKCS#8 key", good.CertPEM, encrypted, "privateKey", "passphrase"},
		{"legacy encrypted key", good.CertPEM, legacyEncrypted, "privateKey", "passphrase"},
		{"key of another certificate", good.CertPEM, other.KeyPEM, "privateKey", "does not match"},
		{"garbage key", good.CertPEM, "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n", "privateKey", "cannot be loaded"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseCertificate(tc.cert, tc.key, now)
			if err == nil {
				t.Fatal("accepted")
			}
			if got := fieldOf(t, err); got != tc.field {
				t.Errorf("field %q, want %q (%v)", got, tc.field, err)
			}
			if !strings.Contains(err.Error(), tc.contains) {
				t.Errorf("error %q lacks %q", err, tc.contains)
			}
			// An error never repeats key material.
			for _, line := range strings.Split(tc.cert+tc.key, "\n") {
				if len(line) >= 20 && !strings.HasPrefix(line, "-----") && strings.Contains(err.Error(), line) {
					t.Errorf("error repeats input %q: %q", line, err)
				}
			}
		})
	}
}

func TestParseCertificateExpiryUsesTheGivenClock(t *testing.T) {
	c := testcert.SelfSigned(t, testcert.Options{NotAfter: time.Now().Add(time.Hour)}, "a.example.com")
	if _, err := ParseCertificate(c.CertPEM, c.KeyPEM, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseCertificate(c.CertPEM, c.KeyPEM, time.Now().Add(2*time.Hour)); err == nil {
		t.Error("a certificate that expired before now was accepted")
	}
}

func TestParseCertificateSizeLimits(t *testing.T) {
	c := testcert.SelfSigned(t, testcert.Options{}, "a.example.com")
	if _, err := ParseCertificate(c.CertPEM+strings.Repeat("x", maxPEMBytes), c.KeyPEM, time.Now()); err == nil {
		t.Error("an oversized certificate was accepted")
	}
	if _, err := ParseCertificate(c.CertPEM, c.KeyPEM+strings.Repeat("x", maxPEMBytes), time.Now()); err == nil {
		t.Error("an oversized key was accepted")
	}
	if _, err := ParseCertificate(strings.Repeat(c.CertPEM, maxChain+1), c.KeyPEM, time.Now()); err == nil {
		t.Error("an over-long chain was accepted")
	}
}

func TestCertificateCovers(t *testing.T) {
	for _, tc := range []struct {
		names  []string
		domain string
		want   bool
	}{
		{[]string{"a.example.com"}, "a.example.com", true},
		{[]string{"a.example.com"}, "A.Example.com", true},
		{[]string{"a.example.com"}, "b.example.com", false},
		{[]string{"a.example.com"}, "example.com", false},
		{[]string{"*.example.com"}, "a.example.com", true},
		{[]string{"*.example.com"}, "example.com", false},     // the wildcard is for one label in front
		{[]string{"*.example.com"}, "a.b.example.com", false}, // and not for two
		{[]string{"*.example.com"}, "xexample.com", false},
		{[]string{"*.example.com"}, ".example.com", false},
		{[]string{"*.example.com", "example.com"}, "example.com", true},
		{[]string{"*.example.com"}, "*.example.com", true},    // the same wildcard
		{[]string{"*.example.com"}, "*.a.example.com", false}, // a wildcard domain below it
		{[]string{"a.example.com"}, "*.example.com", false},   // an exact name never covers a wildcard
		{[]string{"*.a.example.com", "b.com"}, "x.a.example.com", true},
		{nil, "a.example.com", false},
	} {
		if got := CertificateCovers(tc.names, tc.domain); got != tc.want {
			t.Errorf("CertificateCovers(%v, %q) = %v, want %v", tc.names, tc.domain, got, tc.want)
		}
	}
	got := UncoveredDomains([]string{"*.example.com"}, []string{"a.example.com", "b.org", "example.com"})
	if want := []string{"b.org", "example.com"}; !reflect.DeepEqual(got, want) {
		t.Errorf("UncoveredDomains = %v, want %v", got, want)
	}
}

func TestCertificateNameValidation(t *testing.T) {
	if err := ValidateCertificateName(""); err == nil || fieldOf(t, err) != "name" {
		t.Errorf("empty name: %v", err)
	}
	if err := ValidateCertificateName(strings.Repeat("a", 65)); err == nil {
		t.Error("a 65 character name was accepted")
	}
	if err := ValidateCertificateName(strings.Repeat("é", 64)); err != nil {
		t.Errorf("64 characters (counted as characters, not bytes): %v", err)
	}
	if got := NormalizeCertificateName("  wild  "); got != "wild" {
		t.Errorf("normalized %q", got)
	}
}

func TestHostCertificateChoice(t *testing.T) {
	h := Host{Kind: KindProxy, Domains: []string{"a.example.com"}, UpstreamScheme: "http", UpstreamHost: "10.0.0.1", UpstreamPort: 80,
		EntrypointIDs: []int64{1}}
	one, two := int64(1), int64(2)

	h.CustomCertificateID = &one
	h.ForceHTTPS, h.HSTSEnabled = true, true
	if err := h.Validate(); err != nil {
		t.Errorf("a custom certificate is a certificate: %v", err)
	}
	h.ACMEResolverID = &two
	if err := h.Validate(); err == nil || fieldOf(t, err) != "customCertificateId" {
		t.Errorf("both certificate sources: %v", err)
	}
	h.ACMEResolverID = nil
	zero := int64(0)
	h.CustomCertificateID = &zero
	if err := h.Validate(); err == nil || fieldOf(t, err) != "customCertificateId" {
		t.Errorf("id 0: %v", err)
	}
}
