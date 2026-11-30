package traefiktest

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"time"
)

// ServedChain performs a TLS handshake with the "websecure" entry point, sending sni
// as the server name, and returns the certificates the server presented, leaf first.
//
// Verification is skipped on purpose: tests use self-signed certificates and ask
// "which certificate did Traefik pick for this name", not "is it trusted".
func (tr *Traefik) ServedChain(sni string) ([]*x509.Certificate, error) {
	return servedChain(tr.HTTPSAddr(), sni)
}

// WaitForChain polls ServedChain(sni) until ok returns nil and returns that chain.
// A new certificate is served only after the provider's 2 s throttle, so tests poll
// on what they assert instead of sleeping. On timeout the test fails with the last
// reason and Traefik's log.
func (tr *Traefik) WaitForChain(sni string, ok func([]*x509.Certificate) error, timeout time.Duration) []*x509.Certificate {
	tr.t.Helper()
	var chain []*x509.Certificate
	err := tr.poll(timeout, func() error {
		c, err := tr.ServedChain(sni)
		if err != nil {
			return err
		}
		if err := ok(c); err != nil {
			return err
		}
		chain = c
		return nil
	})
	if err != nil {
		tr.t.Fatalf("certificate served for %q: %v\ntraefik output:\n%s", sni, err, tr.out.String())
	}
	return chain
}

func servedChain(addr, sni string) ([]*x509.Certificate, error) {
	d := &net.Dialer{Timeout: 5 * time.Second}
	conn, err := tls.DialWithDialer(d, "tcp", addr, &tls.Config{
		ServerName:         sni,
		InsecureSkipVerify: true, // see ServedChain: the test inspects, it does not trust
		MinVersion:         tls.VersionTLS12,
	})
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	chain := conn.ConnectionState().PeerCertificates
	if len(chain) == 0 {
		return nil, errors.New("server presented no certificate")
	}
	return chain, nil
}

// SerialIs returns a check for WaitForChain: the leaf has serial n.
func SerialIs(n int64) func([]*x509.Certificate) error {
	return func(c []*x509.Certificate) error {
		if got := c[0].SerialNumber.Int64(); got != n {
			return fmt.Errorf("leaf serial %d (subject %q), want %d", got, c[0].Subject.CommonName, n)
		}
		return nil
	}
}
