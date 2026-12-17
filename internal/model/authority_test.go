package model

import (
	"crypto/x509"
	"encoding/pem"
	"strings"
	"testing"
	"time"
)

var authNow = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

func decodeCert(t *testing.T, p string) *x509.Certificate {
	t.Helper()
	b, _ := pem.Decode([]byte(p))
	c, err := x509.ParseCertificate(b.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestGenerateAuthorityThenParseAndIssue(t *testing.T) {
	a, err := GenerateAuthority("Home CA", 10, authNow)
	if err != nil {
		t.Fatal(err)
	}
	// What we generate is accepted as an upload.
	p, err := ParseAuthority(a.CertificatePEM, string(a.KeyPEM), authNow)
	if err != nil {
		t.Fatalf("generated CA rejected: %v", err)
	}
	if p.Subject != "Home CA" || !p.NotAfter.Equal(authNow.AddDate(10, 0, 0)) {
		t.Fatalf("subject/expiry: %q %v", p.Subject, p.NotAfter)
	}
	leaf, err := IssueCertificate(a.CertificatePEM, a.KeyPEM, []string{"Nas.Home.lan", "*.apps.home.lan"}, 90, authNow)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(leaf.Domains, ","); got != "nas.home.lan,*.apps.home.lan" {
		t.Fatalf("domains: %s", got)
	}
	l := decodeCert(t, leaf.CertificatePEM)
	pool := x509.NewCertPool()
	pool.AddCert(decodeCert(t, a.CertificatePEM))
	if _, err := l.Verify(x509.VerifyOptions{Roots: pool, DNSName: "nas.home.lan", CurrentTime: authNow.Add(time.Hour)}); err != nil {
		t.Fatalf("leaf does not verify against the CA: %v", err)
	}
	if !l.NotAfter.Equal(authNow.AddDate(0, 0, 90)) {
		t.Fatalf("not after: %v", l.NotAfter)
	}
}

func TestParseAuthorityRejections(t *testing.T) {
	a, _ := GenerateAuthority("A", 5, authNow)
	b, _ := GenerateAuthority("B", 5, authNow)
	leaf, _ := IssueCertificate(a.CertificatePEM, a.KeyPEM, []string{"x.lan"}, 30, authNow)
	cases := []struct {
		name, cert, key, field string
		now                    time.Time
	}{
		{"leaf is not a CA", leaf.CertificatePEM, string(leaf.KeyPEM), "certificatePem", authNow},
		{"chain", a.CertificatePEM + b.CertificatePEM, string(a.KeyPEM), "certificatePem", authNow},
		{"expired", a.CertificatePEM, string(a.KeyPEM), "certificatePem", authNow.AddDate(6, 0, 0)},
		{"key mismatch", a.CertificatePEM, string(b.KeyPEM), "privateKey", authNow},
		{"no key", a.CertificatePEM, "", "privateKey", authNow},
		{"no cert", "", string(a.KeyPEM), "certificatePem", authNow},
	}
	for _, c := range cases {
		_, err := ParseAuthority(c.cert, c.key, c.now)
		ve, ok := err.(*ValidationError)
		if !ok || ve.Field != c.field {
			t.Errorf("%s: got %v, want a ValidationError on %s", c.name, err, c.field)
		}
	}
}

func TestIssueCertificateRejections(t *testing.T) {
	a, _ := GenerateAuthority("A", 1, authNow)
	cases := []struct {
		name    string
		domains []string
		days    int
		field   string
	}{
		{"no domains", nil, 30, "domains"},
		{"bad domain", []string{"not a host"}, 30, "domains"},
		{"duplicate", []string{"a.lan", "A.lan"}, 30, "domains"},
		{"zero days", []string{"a.lan"}, 0, "validityDays"},
		{"too many days", []string{"a.lan"}, 9999, "validityDays"},
		{"outlives CA", []string{"a.lan"}, 400, "validityDays"},
	}
	for _, c := range cases {
		_, err := IssueCertificate(a.CertificatePEM, a.KeyPEM, c.domains, c.days, authNow)
		ve, ok := err.(*ValidationError)
		if !ok || ve.Field != c.field {
			t.Errorf("%s: got %v, want a ValidationError on %s", c.name, err, c.field)
		}
	}
}
