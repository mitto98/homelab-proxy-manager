package model

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"strings"
	"time"
)

// Limits for the CA feature.
const (
	maxAuthorityYears = 30
	maxIssuedDays     = 825
	maxIssuedDomains  = 50
)

// CertificateAuthority is a CA the Panel signs certificates with. Like a
// custom certificate it has no private key field: the key exists only
// encrypted in the database, and no API type carries it.
type CertificateAuthority struct {
	ID   int64
	Name string
	// Subject is the CA certificate's subject common name, for display.
	Subject string
	// CertificatePEM is the CA certificate (public), a bare CERTIFICATE block.
	CertificatePEM string
	NotAfter       time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// ParsedAuthority is what the Panel stores for a CA. KeyPEM is secret.
type ParsedAuthority struct {
	CertificatePEM string
	KeyPEM         []byte
	Subject        string
	NotAfter       time.Time
}

// ParseAuthority validates an uploaded CA certificate and key. It returns a
// *ValidationError on field "certificatePem" or "privateKey". The certificate
// must be a single CA certificate (basic constraints say CA, and key usage,
// when present, allows signing certificates), not expired at now, and the key
// must be unencrypted and match it.
func ParseAuthority(certPEM, keyPEM string, now time.Time) (ParsedAuthority, error) {
	certs, norm, err := parseChain(certPEM)
	if err != nil {
		return ParsedAuthority{}, err
	}
	if len(certs) != 1 {
		return ParsedAuthority{}, invalid("certificatePem", "paste only the CA certificate, not a chain")
	}
	ca := certs[0]
	if !ca.BasicConstraintsValid || !ca.IsCA {
		return ParsedAuthority{}, invalid("certificatePem", "the certificate is not a certificate authority (its basic constraints do not say CA:TRUE)")
	}
	if ca.KeyUsage != 0 && ca.KeyUsage&x509.KeyUsageCertSign == 0 {
		return ParsedAuthority{}, invalid("certificatePem", "the certificate may not sign certificates (its key usage lacks keyCertSign)")
	}
	if !ca.NotAfter.After(now) {
		return ParsedAuthority{}, invalid("certificatePem", "the certificate expired on %s", ca.NotAfter.UTC().Format("2006-01-02"))
	}
	normKey, err := parseKey(keyPEM)
	if err != nil {
		return ParsedAuthority{}, err
	}
	if _, err := tls.X509KeyPair(norm, normKey); err != nil {
		if strings.Contains(err.Error(), "does not match") {
			return ParsedAuthority{}, invalid("privateKey", "the private key does not match the certificate")
		}
		return ParsedAuthority{}, invalid("privateKey", "the certificate and private key cannot be loaded together: %v", err)
	}
	return ParsedAuthority{CertificatePEM: string(norm), KeyPEM: normKey, Subject: ca.Subject.CommonName, NotAfter: ca.NotAfter.UTC()}, nil
}

// GenerateAuthority makes a self-signed root CA with an ECDSA P-256 key,
// valid for the given number of years from now.
func GenerateAuthority(commonName string, years int, now time.Time) (ParsedAuthority, error) {
	commonName = strings.TrimSpace(commonName)
	if commonName == "" {
		return ParsedAuthority{}, invalid("commonName", "a common name is required")
	}
	if len([]rune(commonName)) > 64 {
		return ParsedAuthority{}, invalid("commonName", "the common name must be at most 64 characters")
	}
	if years < 1 || years > maxAuthorityYears {
		return ParsedAuthority{}, invalid("validityYears", "the validity must be between 1 and %d years", maxAuthorityYears)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return ParsedAuthority{}, err
	}
	serial, err := randomSerial()
	if err != nil {
		return ParsedAuthority{}, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: commonName},
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              now.AddDate(years, 0, 0),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		return ParsedAuthority{}, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return ParsedAuthority{}, err
	}
	return ParsedAuthority{
		CertificatePEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		KeyPEM:         pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}),
		Subject:        commonName,
		NotAfter:       tmpl.NotAfter.UTC(),
	}, nil
}

// NormalizeIssueDomains lower-cases and validates the names of a certificate to
// issue: at least one, no duplicates, each a host name or "*." and a host name.
func NormalizeIssueDomains(in []string) ([]string, error) {
	if len(in) == 0 {
		return nil, invalid("domains", "at least one domain is required")
	}
	if len(in) > maxIssuedDomains {
		return nil, invalid("domains", "at most %d domains", maxIssuedDomains)
	}
	out := make([]string, 0, len(in))
	for _, d := range in {
		d = strings.ToLower(strings.TrimSpace(d))
		if d == "" {
			return nil, invalid("domains", "a domain must not be empty")
		}
		if !validHostname(strings.TrimPrefix(d, "*."), false) {
			return nil, invalid("domains", "%q is not valid: use a host name, or a wildcard such as *.example.com", d)
		}
		for _, e := range out {
			if e == d {
				return nil, invalid("domains", "domain %q is listed twice", d)
			}
		}
		out = append(out, d)
	}
	return out, nil
}

// IssueCertificate signs a new ECDSA P-256 server certificate for domains with
// the CA, valid for days from now. The certificate cannot outlive the CA
// (field "validityDays"). It returns what ParseCertificate would for the new
// certificate, so the result is stored like an upload.
func IssueCertificate(caCertPEM string, caKeyPEM []byte, domains []string, days int, now time.Time) (ParsedCertificate, error) {
	domains, err := NormalizeIssueDomains(domains)
	if err != nil {
		return ParsedCertificate{}, err
	}
	if days < 1 || days > maxIssuedDays {
		return ParsedCertificate{}, invalid("validityDays", "the validity must be between 1 and %d days", maxIssuedDays)
	}
	pair, err := tls.X509KeyPair([]byte(caCertPEM), caKeyPEM)
	if err != nil {
		return ParsedCertificate{}, err
	}
	ca, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return ParsedCertificate{}, err
	}
	signer, ok := pair.PrivateKey.(crypto.Signer)
	if !ok {
		return ParsedCertificate{}, invalid("authority", "the CA key cannot sign")
	}
	if !ca.NotAfter.After(now) {
		return ParsedCertificate{}, invalid("authority", "the CA expired on %s", ca.NotAfter.UTC().Format("2006-01-02"))
	}
	notAfter := now.AddDate(0, 0, days)
	if notAfter.After(ca.NotAfter) {
		return ParsedCertificate{}, invalid("validityDays", "the certificate would outlive its CA, which expires on %s", ca.NotAfter.UTC().Format("2006-01-02"))
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return ParsedCertificate{}, err
	}
	serial, err := randomSerial()
	if err != nil {
		return ParsedCertificate{}, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: domains[0]},
		DNSNames:              domains,
		NotBefore:             now.Add(-5 * time.Minute),
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, key.Public(), signer)
	if err != nil {
		return ParsedCertificate{}, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return ParsedCertificate{}, err
	}
	return ParseCertificate(
		string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})),
		now)
}

func randomSerial() (*big.Int, error) {
	return rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
}
