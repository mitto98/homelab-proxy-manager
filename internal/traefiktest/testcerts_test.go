package traefiktest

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

// testCert is a generated certificate and its key, PEM encoded.
type testCert struct {
	certPEM string // the leaf, followed by its issuer for chained certificates
	keyPEM  string
	serial  int64
}

type keyKind int

const (
	keyEC keyKind = iota
	keyRSA
)

func newKey(t testing.TB, kind keyKind) crypto.Signer {
	t.Helper()
	switch kind {
	case keyRSA:
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		return k
	default:
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
}

func encodeKey(t testing.TB, k crypto.Signer) string {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

func encodeCert(der []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func leafTemplate(serial int64, names []string) *x509.Certificate {
	return &x509.Certificate{
		SerialNumber: big.NewInt(serial),
		Subject:      pkix.Name{CommonName: names[0]},
		DNSNames:     names,
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(90 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
}

// newSelfSigned makes a self-signed leaf for names with the given serial.
func newSelfSigned(t testing.TB, kind keyKind, serial int64, names ...string) testCert {
	t.Helper()
	k := newKey(t, kind)
	tmpl := leafTemplate(serial, names)
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, k.Public(), k)
	if err != nil {
		t.Fatal(err)
	}
	return testCert{certPEM: encodeCert(der), keyPEM: encodeKey(t, k), serial: serial}
}

// newChained makes a leaf signed by a fresh intermediate CA. certPEM holds the leaf
// followed by the intermediate, the order a CA's "fullchain" file uses.
func newChained(t testing.TB, serial int64, names ...string) testCert {
	t.Helper()
	caKey := newKey(t, keyEC)
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(serial + 1000),
		Subject:               pkix.Name{CommonName: "test intermediate"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, caKey.Public(), caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	k := newKey(t, keyEC)
	der, err := x509.CreateCertificate(rand.Reader, leafTemplate(serial, names), ca, k.Public(), caKey)
	if err != nil {
		t.Fatal(err)
	}
	return testCert{certPEM: encodeCert(der) + encodeCert(caDER), keyPEM: encodeKey(t, k), serial: serial}
}
