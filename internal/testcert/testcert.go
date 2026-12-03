// Package testcert generates certificates and keys for tests. It is imported
// only from _test files; nothing in the Panel itself uses it.
package testcert

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"
	"time"
)

// Cert is a generated certificate and its key, PEM encoded.
type Cert struct {
	// CertPEM is the leaf, followed by its issuer for chained certificates.
	CertPEM string
	// KeyPEM is the leaf's private key as PKCS#8 ("PRIVATE KEY").
	KeyPEM string
	Serial int64
	// Key is the leaf's key, for tests that need another encoding of it.
	Key crypto.Signer
}

// Options shapes a certificate; the zero value is a valid EC certificate that
// is good for 90 days.
type Options struct {
	Serial    int64
	NotBefore time.Time
	NotAfter  time.Time
	RSA       bool
	// NoSAN leaves the DNS names out: the certificate has only a common name.
	NoSAN bool
}

func (o Options) fill() Options {
	if o.Serial == 0 {
		o.Serial = 1
	}
	if o.NotBefore.IsZero() {
		o.NotBefore = time.Now().Add(-time.Hour)
	}
	if o.NotAfter.IsZero() {
		o.NotAfter = time.Now().Add(90 * 24 * time.Hour)
	}
	return o
}

// NewKey returns a fresh EC P-256 key, or a 2048-bit RSA key.
func NewKey(t testing.TB, useRSA bool) crypto.Signer {
	t.Helper()
	if useRSA {
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// EncodeKeyPKCS8 returns the PEM "PRIVATE KEY" form of k.
func EncodeKeyPKCS8(t testing.TB, k crypto.Signer) string {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

// EncodeCert returns the PEM form of a DER certificate.
func EncodeCert(der []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func leaf(o Options, names []string) *x509.Certificate {
	if o.NoSAN {
		names = []string{names[0]}
	}
	c := &x509.Certificate{
		SerialNumber: big.NewInt(o.Serial),
		Subject:      pkix.Name{CommonName: names[0]},
		DNSNames:     names,
		NotBefore:    o.NotBefore,
		NotAfter:     o.NotAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	if o.NoSAN {
		c.DNSNames = nil
	}
	return c
}

// SelfSigned makes a self-signed leaf valid for names.
func SelfSigned(t testing.TB, o Options, names ...string) Cert {
	t.Helper()
	o = o.fill()
	k := NewKey(t, o.RSA)
	tmpl := leaf(o, names)
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, k.Public(), k)
	if err != nil {
		t.Fatal(err)
	}
	return Cert{CertPEM: EncodeCert(der), KeyPEM: EncodeKeyPKCS8(t, k), Serial: o.Serial, Key: k}
}

// CA is a certificate authority that can issue leaves.
type CA struct {
	Cert *x509.Certificate
	Key  crypto.Signer
	PEM  string
}

// NewCA makes a self-signed CA certificate.
func NewCA(t testing.TB, cn string) CA {
	t.Helper()
	k := NewKey(t, false)
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1000),
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, k.Public(), k)
	if err != nil {
		t.Fatal(err)
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return CA{Cert: c, Key: k, PEM: EncodeCert(der)}
}

// Issue makes a leaf for names signed by the CA. CertPEM holds the leaf and
// then the CA certificate, the order a server presents a chain in.
func (ca CA) Issue(t testing.TB, o Options, names ...string) Cert {
	t.Helper()
	o = o.fill()
	k := NewKey(t, o.RSA)
	der, err := x509.CreateCertificate(rand.Reader, leaf(o, names), ca.Cert, k.Public(), ca.Key)
	if err != nil {
		t.Fatal(err)
	}
	return Cert{CertPEM: EncodeCert(der) + ca.PEM, KeyPEM: EncodeKeyPKCS8(t, k), Serial: o.Serial, Key: k}
}

// Reissue returns a new self-signed certificate for the same key and names as
// c, with another serial: what a renewal that reuses the key produces.
func Reissue(t testing.TB, c Cert, serial int64) string {
	t.Helper()
	first, err := x509.ParseCertificate(pemBlock(t, c.CertPEM))
	if err != nil {
		t.Fatal(err)
	}
	tmpl := leaf(Options{Serial: serial}.fill(), first.DNSNames)
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, c.Key.Public(), c.Key)
	if err != nil {
		t.Fatal(err)
	}
	return EncodeCert(der)
}

func pemBlock(t testing.TB, s string) []byte {
	t.Helper()
	b, _ := pem.Decode([]byte(s))
	if b == nil {
		t.Fatal("no PEM block")
	}
	return b.Bytes
}
