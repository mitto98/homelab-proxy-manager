package model

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"slices"
	"strings"
	"time"
)

// Limits. The name limit is shared with the migration's CHECK.
const (
	maxCertificateName = 64
	// maxPEMBytes bounds each uploaded PEM field. A leaf with a long chain is a
	// few kilobytes; the request body limit (1 MiB) is the outer bound.
	maxPEMBytes = 256 << 10
	// maxChain is the most certificates accepted in one chain.
	maxChain = 10
)

// CustomCertificate is a certificate and key an admin uploaded. The private key
// is not part of this type: it exists only encrypted in the database and as
// plaintext in the file Traefik reads (docs/architecture.md section 7.3), and
// no API type carries it.
type CustomCertificate struct {
	ID   int64
	Name string
	// Domains are the leaf's DNS names (its SANs), lower-case, wildcards
	// included. They are derived from the certificate, never from the client.
	Domains []string
	// CertificatePEM is the leaf followed by its intermediates, normalized to
	// bare CERTIFICATE blocks.
	CertificatePEM string
	NotAfter       time.Time
	// AuthorityID is the Certificate Authority that signed it, nil for an
	// uploaded certificate.
	AuthorityID *int64
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// NormalizeCertificateName trims the name.
func NormalizeCertificateName(s string) string { return strings.TrimSpace(s) }

// ValidateCertificateName checks a normalized name. Uniqueness is the store's.
func ValidateCertificateName(name string) error {
	if name == "" {
		return invalid("name", "a name is required")
	}
	if len([]rune(name)) > maxCertificateName {
		return invalid("name", "the name must be at most %d characters", maxCertificateName)
	}
	return nil
}

// ParsedCertificate is what the Panel derives from an upload, and what it
// stores. KeyPEM is secret: only the store (which encrypts it) and the apply
// pipeline (which writes the 0600 file) may handle it.
type ParsedCertificate struct {
	CertificatePEM string
	KeyPEM         []byte
	Domains        []string
	NotAfter       time.Time
}

// ParseCertificate validates an uploaded certificate chain and private key and
// derives everything the Panel stores from them. It returns a *ValidationError
// on field "certificatePem" or "privateKey". The checks are those Traefik does
// not report: it silently drops a certificate it cannot parse and falls back to
// its default one (see internal/traefiktest), so everything that could make it
// do that is refused here, before anything is stored.
//
//   - Every block of certPEM must be a CERTIFICATE, and the chain must run from
//     the leaf (first) up: each certificate is signed by the next one.
//   - The key must be an unencrypted private key matching the leaf
//     (tls.X509KeyPair, the same call Traefik makes).
//   - The leaf must not be expired at now, and must carry at least one DNS name.
//
// Names and the expiry come from the leaf; nothing is taken from the client.
func ParseCertificate(certPEM, keyPEM string, now time.Time) (ParsedCertificate, error) {
	certs, normCert, err := parseChain(certPEM)
	if err != nil {
		return ParsedCertificate{}, err
	}
	leaf := certs[0]
	if !leaf.NotAfter.After(now) {
		return ParsedCertificate{}, invalid("certificatePem", "the certificate expired on %s", leaf.NotAfter.UTC().Format("2006-01-02"))
	}
	domains := certificateDomains(leaf)
	if len(domains) == 0 {
		return ParsedCertificate{}, invalid("certificatePem",
			"the certificate has no DNS names (subject alternative names); a certificate with only a common name cannot be matched to a host")
	}
	normKey, err := parseKey(keyPEM)
	if err != nil {
		return ParsedCertificate{}, err
	}
	// The same call Traefik makes, so what passes here is loadable there.
	if _, err := tls.X509KeyPair(normCert, normKey); err != nil {
		if strings.Contains(err.Error(), "does not match") {
			return ParsedCertificate{}, invalid("privateKey", "the private key does not match the certificate")
		}
		return ParsedCertificate{}, invalid("privateKey", "the certificate and private key cannot be loaded together: %v", err)
	}
	return ParsedCertificate{CertificatePEM: string(normCert), KeyPEM: normKey, Domains: domains, NotAfter: leaf.NotAfter.UTC()}, nil
}

// parseChain decodes every block of the PEM and checks the chain order. It
// returns the certificates and the normalized PEM (bare blocks, one per
// certificate, nothing else).
func parseChain(certPEM string) ([]*x509.Certificate, []byte, error) {
	if len(certPEM) > maxPEMBytes {
		return nil, nil, invalid("certificatePem", "the certificate is too large")
	}
	var certs []*x509.Certificate
	var norm []byte
	rest := []byte(certPEM)
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if strings.HasSuffix(block.Type, "PRIVATE KEY") {
			return nil, nil, invalid("certificatePem", "the certificate field contains a private key; paste it in the private key field instead")
		}
		if block.Type != "CERTIFICATE" {
			return nil, nil, invalid("certificatePem", "unexpected %q block in the certificate; only CERTIFICATE blocks are accepted", block.Type)
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, nil, invalid("certificatePem", "certificate %d is not a valid X.509 certificate: %v", len(certs)+1, err)
		}
		certs = append(certs, c)
		norm = append(norm, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: block.Bytes})...)
		if len(certs) > maxChain {
			return nil, nil, invalid("certificatePem", "the chain has more than %d certificates", maxChain)
		}
	}
	if len(certs) == 0 {
		return nil, nil, invalid("certificatePem", "no PEM certificate found: paste the certificate in PEM format (-----BEGIN CERTIFICATE-----)")
	}
	for i := 1; i < len(certs); i++ {
		if err := certs[i-1].CheckSignatureFrom(certs[i]); err != nil {
			return nil, nil, invalid("certificatePem",
				"certificate %d is not the issuer of certificate %d: the chain must start with the server certificate, followed by its intermediates in order (%v)", i+1, i, err)
		}
	}
	return certs, norm, nil
}

// parseKey returns the first private key block of the PEM, as a bare block.
// An encrypted key is refused with a hint: Traefik cannot ask for a passphrase.
func parseKey(keyPEM string) ([]byte, error) {
	if len(keyPEM) > maxPEMBytes {
		return nil, invalid("privateKey", "the private key is too large")
	}
	rest := []byte(keyPEM)
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			return nil, invalid("privateKey", "no PEM private key found: paste the key in PEM format (-----BEGIN PRIVATE KEY-----)")
		}
		if block.Type == "CERTIFICATE" {
			return nil, invalid("privateKey", "the private key field contains a certificate")
		}
		if !strings.HasSuffix(block.Type, "PRIVATE KEY") {
			continue // for example EC PARAMETERS, which "openssl ecparam -genkey" writes first
		}
		if block.Type == "ENCRYPTED PRIVATE KEY" || strings.Contains(block.Headers["Proc-Type"], "ENCRYPTED") {
			return nil, invalid("privateKey",
				"the private key is encrypted with a passphrase; remove it first (for example: openssl pkey -in key.pem -out key-plain.pem)")
		}
		return pem.EncodeToMemory(&pem.Block{Type: block.Type, Bytes: block.Bytes}), nil
	}
}

// certificateDomains returns the leaf's DNS SANs, lower-cased and de-duplicated,
// in certificate order, keeping only names the Panel can match (a host name or
// "*." and a host name).
func certificateDomains(c *x509.Certificate) []string {
	var out []string
	for _, n := range c.DNSNames {
		n = strings.ToLower(strings.TrimSpace(n))
		if n == "" || slices.Contains(out, n) {
			continue
		}
		if !validHostname(strings.TrimPrefix(n, "*."), false) {
			continue
		}
		out = append(out, n)
	}
	return out
}

// CertificateCovers reports whether a certificate with these DNS names serves
// domain, by the rule TLS clients and Traefik use: an exact name, or a wildcard
// "*.x" for exactly one label in front of x ("a.x" yes; "x" and "a.b.x" no). A
// wildcard domain such as "*.x" is covered only by the same wildcard.
func CertificateCovers(names []string, domain string) bool {
	domain = strings.ToLower(domain)
	for _, n := range names {
		if n == domain {
			return true
		}
		suffix, ok := strings.CutPrefix(n, "*")
		if !ok || !strings.HasPrefix(suffix, ".") {
			continue
		}
		label, found := strings.CutSuffix(domain, suffix)
		if found && label != "" && !strings.Contains(label, ".") && !strings.HasPrefix(domain, "*") {
			return true
		}
	}
	return false
}

// UncoveredDomains returns the domains no name of the certificate covers, in order.
func UncoveredDomains(names, domains []string) []string {
	var out []string
	for _, d := range domains {
		if !CertificateCovers(names, d) {
			out = append(out, d)
		}
	}
	return out
}

// CoverageError is the message for a host whose domain a certificate does not cover.
func CoverageError(certName string, names []string, domain string) *ValidationError {
	return invalid("customCertificateId", "domain %q is not covered by certificate %q, which covers %s",
		domain, certName, strings.Join(names, ", "))
}
