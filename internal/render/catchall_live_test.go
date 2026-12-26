package render_test

// A real Traefik, on the Panel's generated files, gives exact domains
// precedence over wildcards and wildcards over the catch-all, in every
// catch-all mode, over HTTP and HTTPS. Skips without the Traefik binary, fails
// with HPM_REQUIRE_TRAEFIK=1 (see internal/traefiktest).

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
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

// selfSigned is a certificate and key as one PEM, so hosts get an HTTPS router
// without any ACME resolver. The client does not verify it.
func selfSigned(t *testing.T) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "live.test"},
		DNSNames: []string{"live.test"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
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

// namedUpstream answers with its name and the Host, path and query it received.
func namedUpstream(t *testing.T, name string, https bool) int {
	t.Helper()
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%s host=%s path=%s query=%s", name, r.Host, r.URL.Path, r.URL.RawQuery)
	})
	var srv *httptest.Server
	if https {
		srv = httptest.NewTLSServer(h) // self-signed: needs skip TLS verify
	} else {
		srv = httptest.NewServer(h)
	}
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	p, _ := strconv.Atoi(u.Port())
	return p
}

func TestTraefikPrecedenceAndCatchAll(t *testing.T) {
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

	combined := namedUpstream(t, "combined", false) // *.x.test + x.test
	app := namedUpstream(t, "app", false)           // app.x.test
	wild := namedUpstream(t, "wild", false)         // *.t.test
	short := namedUpstream(t, "short", false)       // a.t.test
	off := namedUpstream(t, "off", false)           // disabled
	forward := namedUpstream(t, "forward", true)
	panel := namedUpstream(t, "panel", false)

	certID := int64(1)
	host := func(id int64, enabled bool, port int, domains ...string) model.Host {
		return model.Host{ID: id, Kind: model.KindProxy, Enabled: enabled, Domains: domains, CustomCertificateID: &certID,
			UpstreamScheme: "http", UpstreamHost: "127.0.0.1", UpstreamPort: port, EntrypointIDs: []int64{1}}
	}
	forced := host(6, true, app, "force.test")
	forced.ForceHTTPS = true
	hosts := []model.Host{
		host(1, true, combined, "*.x.test", "x.test"),
		host(2, true, app, "app.x.test"),
		host(3, true, wild, "*.t.test"),
		host(4, true, short, "a.t.test"),
		host(5, false, off, "off.test"),
		forced,
	}
	certs := []render.Certificate{{ID: certID, Combined: selfSigned(t)}}
	certsDir := t.TempDir()

	apply := func(t *testing.T, e model.Entrypoint) {
		t.Helper()
		m := render.Build(render.Input{Settings: model.DefaultSettings(), Entrypoints: []model.Entrypoint{e}, Hosts: hosts,
			Certificates: certs, CertsDir: certsDir, DynamicDir: tr.DynamicDir(),
			PanelURL: "http://127.0.0.1:" + strconv.Itoa(panel)})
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
	}

	schemes := map[string]bool{"http": false, "https": true}
	// expect sends one request and checks status and the start of the body.
	expect := func(t *testing.T, https bool, host, uri string, status int, body string) {
		t.Helper()
		resp, got := get(t, tr, https, host, uri)
		if resp.StatusCode != status || !strings.HasPrefix(got, body) {
			t.Errorf("https=%v %s%s: %d %q, want %d %q...", https, host, uri, resp.StatusCode, got, status, body)
		}
	}
	// loaded waits until the file just written is the one served.
	loaded := func(t *testing.T, host string, status int, body string) {
		t.Helper()
		for _, https := range schemes {
			waitFor(t, tr, https, host, "/", func(r *http.Response, b string) bool {
				return r.StatusCode == status && strings.HasPrefix(b, body)
			})
		}
	}
	// precedence holds whatever the catch-all is.
	precedence := func(t *testing.T) {
		t.Helper()
		for _, https := range schemes {
			expect(t, https, "x.test", "/", 200, "combined ")
			expect(t, https, "other.x.test", "/", 200, "combined ")
			// Another host's "*.x.test || x.test" rule is longer: it must still lose.
			expect(t, https, "app.x.test", "/", 200, "app ")
			// Host(`a.t.test`) and Host(`*.t.test`) have the same length.
			expect(t, https, "a.t.test", "/", 200, "short ")
			expect(t, https, "b.t.test", "/", 200, "wild ")
		}
	}

	t.Run("none", func(t *testing.T) {
		apply(t, ep)
		loaded(t, "x.test", 200, "combined ")
		precedence(t)
		for _, https := range schemes {
			expect(t, https, "unknown.test", "/", 404, "404 page not found")
			expect(t, https, "off.test", "/", 404, "404 page not found")
		}
	})

	t.Run("page", func(t *testing.T) {
		e := ep
		e.CatchAll, e.CatchAllScheme = model.CatchAllPage, "http"
		apply(t, e)
		loaded(t, "unknown.test", 200, "panel ")
		precedence(t)
		for _, https := range schemes {
			// The Panel sees only the fallback path, whatever was asked for.
			for _, uri := range []string{"/", "/login", "/api/hosts", "/api/../api/users", "/assets/index.js"} {
				for _, h := range []string{"unknown.test", "off.test"} {
					expect(t, https, h, uri, 200, "panel host="+h+" path=/fallback-page query=")
				}
			}
		}
		// Force HTTPS of a real host still wins over the catch-all.
		if resp, _ := get(t, tr, false, "force.test", "/"); resp.StatusCode != http.StatusMovedPermanently {
			t.Errorf("force.test over HTTP: %d, want 301", resp.StatusCode)
		}
	})

	t.Run("forward", func(t *testing.T) {
		e := ep
		e.CatchAll, e.CatchAllScheme, e.CatchAllHost = model.CatchAllForward, "https", "127.0.0.1"
		e.CatchAllPort, e.CatchAllSkipTLSVerify = forward, true
		apply(t, e)
		loaded(t, "unknown.test", 200, "forward ")
		precedence(t)
		for _, https := range schemes {
			for _, h := range []string{"unknown.test", "off.test"} {
				expect(t, https, h, "/api/p?q=1", 200, "forward host="+h+" path=/api/p query=q=1")
			}
		}
	})
}
