package render_test

// A real Traefik, on the Panel's generated files, hands unknown names to a TLS
// upstream still encrypted: the client gets the upstream's own certificate.
// Hosts with a certificate keep the Panel's. Skips without the Traefik binary,
// fails with HPM_REQUIRE_TRAEFIK=1 (see internal/traefiktest).

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/render"
	"github.com/mitto98/homelab-proxy-manager/internal/traefiktest"
)

// proxyV2Signature starts every PROXY protocol version 2 header.
const proxyV2Signature = "\r\n\r\n\x00\r\nQUIT\n"

// proxyConn reads a PROXY protocol v2 header, if there is one, before the
// connection's own bytes. source stays "none" without a header.
type proxyConn struct {
	net.Conn
	r      *bufio.Reader
	source string
}

func (c *proxyConn) Read(p []byte) (int, error) {
	if c.source == "" {
		if err := c.readHeader(); err != nil {
			return 0, err
		}
	}
	return c.r.Read(p)
}

func (c *proxyConn) readHeader() error {
	c.source = "none"
	sig, err := c.r.Peek(len(proxyV2Signature))
	if err != nil || string(sig) != proxyV2Signature {
		return err
	}
	// Signature, version and command, family, length of the addresses.
	head := make([]byte, 16)
	if _, err := io.ReadFull(c.r, head); err != nil {
		return err
	}
	body := make([]byte, binary.BigEndian.Uint16(head[14:]))
	if _, err := io.ReadFull(c.r, body); err != nil {
		return err
	}
	// 0x21 is version 2, command PROXY; 0x11 is TCP over IPv4: source and
	// destination address, then source and destination port.
	if head[12] != 0x21 || head[13] != 0x11 || len(body) < 12 {
		c.source = fmt.Sprintf("unexpected header %x %x", head, body)
		return nil
	}
	c.source = net.JoinHostPort(net.IP(body[:4]).String(), strconv.Itoa(int(binary.BigEndian.Uint16(body[8:]))))
	return nil
}

type proxyListener struct{ net.Listener }

func (l proxyListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &proxyConn{Conn: c, r: bufio.NewReader(c)}, nil
}

type proxyConnKey struct{}

// certFor is a self-signed certificate and key, as one PEM, for names.
func certFor(t *testing.T, names ...string) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(99), Subject: pkix.Name{CommonName: names[0]},
		DNSNames: names, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kb, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb})...)
}

// tlsUpstream is a service that does its own TLS. It answers with the PROXY
// protocol source address it was given, or "none". It returns its port and its
// certificate.
func tlsUpstream(t *testing.T) (int, []byte) {
	t.Helper()
	both := certFor(t, "upstream.test")
	cert, err := tls.X509KeyPair(both, both)
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			return context.WithValue(ctx, proxyConnKey{}, c.(*tls.Conn).NetConn())
		},
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, "own-tls host=%s proxy=%s", r.Host, r.Context().Value(proxyConnKey{}).(*proxyConn).source)
		}),
	}
	go func() {
		_ = srv.Serve(tls.NewListener(proxyListener{l}, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}))
	}()
	t.Cleanup(func() { _ = srv.Close() })
	return l.Addr().(*net.TCPAddr).Port, cert.Certificate[0]
}

// tlsAnswer is what a client saw on one HTTPS request.
type tlsAnswer struct {
	cert   []byte // the leaf it was given
	body   string
	client string // the client's own address
}

// tlsGet sends one request to the websecure entrypoint. An empty sni sends
// none.
func tlsGet(tr *traefiktest.Traefik, sni, host string) (tlsAnswer, error) {
	var a tlsAnswer
	d := &net.Dialer{Timeout: 5 * time.Second}
	conn, err := tls.DialWithDialer(d, "tcp", tr.HTTPSAddr(),
		&tls.Config{ServerName: sni, InsecureSkipVerify: true, MinVersion: tls.VersionTLS12})
	if err != nil {
		return a, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	a.cert, a.client = conn.ConnectionState().PeerCertificates[0].Raw, conn.LocalAddr().String()
	if _, err := fmt.Fprintf(conn, "GET / HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", host); err != nil {
		return a, err
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		return a, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	a.body = string(b)
	return a, err
}

func TestTraefikCatchAllPassthrough(t *testing.T) {
	var ep model.Entrypoint
	tr := traefiktest.Start(t, traefiktest.WithStaticConfig(func(c traefiktest.Config) string {
		httpPort := c.HTTPPort
		ep = model.Entrypoint{ID: 1, Name: "default", HTTPPort: &httpPort, HTTPSPort: c.HTTPSPort}
		b, err := render.Build(render.Input{Settings: model.Settings{APIPort: c.APIPort},
			Entrypoints: []model.Entrypoint{ep}, DynamicDir: c.DynamicDir}).StaticYAML()
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}))

	upstreamPort, upstreamCert := tlsUpstream(t)
	plain := upstreamServer(t)
	// Traefik picks a custom certificate by SNI, so it must name the hosts.
	panelPEM := certFor(t, "app.test", "*.wild.test")
	block, _ := pem.Decode(panelPEM)
	panelCert := block.Bytes

	certID := int64(1)
	host := func(id int64, enabled bool, cert *int64, domain string) model.Host {
		return model.Host{ID: id, Kind: model.KindProxy, Enabled: enabled, Domains: []string{domain}, CustomCertificateID: cert,
			UpstreamScheme: "http", UpstreamHost: "127.0.0.1", UpstreamPort: plain, EntrypointIDs: []int64{1}}
	}
	hosts := []model.Host{
		host(1, true, &certID, "app.test"),
		host(2, true, &certID, "*.wild.test"),
		host(3, true, nil, "nocert.test"),
		host(4, false, &certID, "off.test"),
	}
	certsDir := t.TempDir()

	apply := func(t *testing.T, e model.Entrypoint, hosts []model.Host) string {
		t.Helper()
		e.CatchAll, e.CatchAllScheme = model.CatchAllPassthrough, "http"
		e.CatchAllHost, e.CatchAllPort = "127.0.0.1", upstreamPort
		m := render.Build(render.Input{Settings: model.DefaultSettings(), Entrypoints: []model.Entrypoint{e}, Hosts: hosts,
			Certificates: []render.Certificate{{ID: certID, Combined: panelPEM}}, CertsDir: certsDir, DynamicDir: tr.DynamicDir()})
		if err := m.Validate(); err != nil {
			t.Fatal(err)
		}
		for _, f := range m.CertFiles {
			if err := os.WriteFile(filepath.Join(certsDir, f.Name), f.Content, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		b, err := m.DynamicYAML()
		if err != nil {
			t.Fatal(err)
		}
		tr.WriteDynamic("panel", string(b))
		return string(b)
	}

	// loaded polls until a request for sni satisfies ok.
	loaded := func(t *testing.T, sni string, ok func(tlsAnswer) bool) {
		t.Helper()
		deadline := time.Now().Add(liveTimeout)
		for {
			a, err := tlsGet(tr, sni, sni)
			if err == nil && ok(a) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: not loaded: %v, body %q\ntraefik output:\n%s", sni, err, a.body, tr.Output())
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	// passed checks a request that must reach the upstream still encrypted.
	// proxied says whether the upstream must be told the client's address.
	passed := func(t *testing.T, sni, name string, proxied bool) {
		t.Helper()
		a, err := tlsGet(tr, sni, name)
		if err != nil {
			t.Errorf("sni %q: %v", sni, err)
			return
		}
		source := "none"
		if proxied {
			source = a.client
		}
		if !bytes.Equal(a.cert, upstreamCert) {
			t.Errorf("sni %q: not the upstream's certificate", sni)
		}
		if want := "own-tls host=" + name + " proxy=" + source; a.body != want {
			t.Errorf("sni %q: body %q, want %q", sni, a.body, want)
		}
	}
	// terminated checks a host Traefik itself answers, with the Panel's certificate.
	terminated := func(t *testing.T, name string) {
		t.Helper()
		a, err := tlsGet(tr, name, name)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			return
		}
		if !bytes.Equal(a.cert, panelCert) || !strings.HasPrefix(a.body, "upstream host="+name) {
			t.Errorf("%s: panel certificate %v, body %q; want the Panel's host", name, bytes.Equal(a.cert, panelCert), a.body)
		}
	}
	isUpstream := func(a tlsAnswer) bool { return bytes.Equal(a.cert, upstreamCert) }

	t.Run("with hosts", func(t *testing.T) {
		apply(t, ep, hosts)
		loaded(t, "unknown.test", isUpstream)
		waitFor(t, tr, false, "unknown.test", "/", func(r *http.Response, _ string) bool { return r.StatusCode == http.StatusFound })

		passed(t, "unknown.test", "unknown.test", false)
		passed(t, "", "noname.test", false)
		passed(t, "off.test", "off.test", false)
		passed(t, "nocert.test", "nocert.test", false)
		terminated(t, "app.test")
		terminated(t, "a.wild.test")

		_, port, _ := net.SplitHostPort(tr.HTTPSAddr())
		for _, name := range []string{"unknown.test", "off.test"} {
			resp, _ := get(t, tr, false, name, "/p/q?x=1")
			want := "https://" + name + ":" + port + "/p/q?x=1"
			if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != want {
				t.Errorf("%s over HTTP: %d to %q, want 302 to %q", name, resp.StatusCode, resp.Header.Get("Location"), want)
			}
		}
		// Hosts keep their own HTTP behaviour.
		for _, name := range []string{"app.test", "nocert.test", "a.wild.test"} {
			if resp, body := get(t, tr, false, name, "/"); resp.StatusCode != 200 || !strings.HasPrefix(body, "upstream host="+name) {
				t.Errorf("%s over HTTP: %d %q", name, resp.StatusCode, body)
			}
		}
	})

	t.Run("proxy protocol", func(t *testing.T) {
		e := ep
		e.CatchAllProxyProtocol = true
		apply(t, e, hosts)
		loaded(t, "unknown.test", func(a tlsAnswer) bool { return isUpstream(a) && !strings.HasSuffix(a.body, "proxy=none") })
		passed(t, "unknown.test", "unknown.test", true)
		passed(t, "", "noname.test", true)
		terminated(t, "app.test")
	})

	// No hosts and no HTTP port: the file is a "tcp" section only.
	t.Run("https only without hosts", func(t *testing.T) {
		e := ep
		e.HTTPPort = nil
		if b := apply(t, e, nil); !strings.HasPrefix(b, "tcp:\n") {
			t.Errorf("want only a tcp section, got:\n%s", b)
		}
		loaded(t, "app.test", isUpstream)
		passed(t, "app.test", "app.test", false)
	})
}
