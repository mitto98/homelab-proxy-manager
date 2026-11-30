package traefiktest

import (
	"crypto/tls"
	"net"
	"sync"
	"testing"
)

// ServedChain must send the SNI it is given and return the leaf, then the rest of
// the chain, of whatever the server presents. The server here picks its certificate
// by name, like Traefik does, so a helper that dropped the SNI would get the wrong one.
func TestServedChainSendsSNIAndReturnsChain(t *testing.T) {
	t.Parallel()
	a := newSelfSigned(t, keyEC, 11, "a.test")
	b := newChained(t, 22, "b.test")
	pair := func(c testCert) *tls.Certificate {
		p, err := tls.X509KeyPair([]byte(c.certPEM), []byte(c.keyPEM))
		if err != nil {
			t.Fatal(err)
		}
		return &p
	}
	byName := map[string]*tls.Certificate{"a.test": pair(a), "b.test": pair(b)}

	var mu sync.Mutex
	var seen []string
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		GetCertificate: func(h *tls.ClientHelloInfo) (*tls.Certificate, error) {
			mu.Lock()
			seen = append(seen, h.ServerName)
			mu.Unlock()
			return byName[h.ServerName], nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) { _ = c.(*tls.Conn).Handshake(); c.Close() }(c)
		}
	}()

	chain, err := servedChain(l.Addr().String(), "a.test")
	if err != nil {
		t.Fatal(err)
	}
	if len(chain) != 1 || chain[0].SerialNumber.Int64() != 11 {
		t.Errorf("a.test: chain of %d, leaf serial %v; want 1 cert, serial 11", len(chain), chain[0].SerialNumber)
	}
	chain, err = servedChain(l.Addr().String(), "b.test")
	if err != nil {
		t.Fatal(err)
	}
	if len(chain) != 2 || chain[0].SerialNumber.Int64() != 22 || chain[1].Subject.CommonName != "test intermediate" {
		t.Errorf("b.test: got %d certs, leaf serial %v; want leaf 22 then the intermediate", len(chain), chain[0].SerialNumber)
	}
	if err := SerialIs(22)(chain); err != nil {
		t.Errorf("SerialIs(22) on the b.test chain: %v", err)
	}
	if err := SerialIs(23)(chain); err == nil {
		t.Error("SerialIs(23) accepted serial 22")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 || seen[0] != "a.test" || seen[1] != "b.test" {
		t.Errorf("server saw SNI %v, want [a.test b.test]", seen)
	}
}
