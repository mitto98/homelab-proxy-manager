package render

import (
	"strings"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

// withTLS gives a host a certificate from resolver rid and sets the options.
func withTLS(h model.Host, rid int64, force, hsts, subdomains bool) model.Host {
	h.ACMEResolverID = &rid
	h.ForceHTTPS, h.HSTSEnabled, h.HSTSIncludeSubdomains = force, hsts, subdomains
	return h
}

func tlsResolvers() []model.Resolver {
	return []model.Resolver{
		resolverOf(1, model.ChallengeHTTP, false),
		resolverOf(2, model.ChallengeTLS, true),
	}
}

func TestDynamicTLSGolden(t *testing.T) {
	app := func(id int64) model.Host {
		return proxy(id, true, "192.168.1.10", 8080, "app.example.com", "www.example.com")
	}
	cases := []struct {
		name     string
		settings model.Settings
		hosts    []model.Host
	}{
		{"tls-no-certificate", model.DefaultSettings(), []model.Host{app(1)}},
		{"tls-certificate-only", model.DefaultSettings(), []model.Host{withTLS(app(1), 1, false, false, false)}},
		{"tls-force-https", model.DefaultSettings(), []model.Host{withTLS(app(1), 1, true, false, false)}},
		{"tls-hsts", model.DefaultSettings(), []model.Host{withTLS(app(1), 1, false, true, false)}},
		{"tls-force-and-hsts", model.DefaultSettings(), []model.Host{withTLS(app(1), 1, true, true, false)}},
		{"tls-hsts-subdomains", model.DefaultSettings(), []model.Host{withTLS(app(1), 1, false, true, true)}},
		{"tls-force-and-hsts-subdomains", model.DefaultSettings(), []model.Host{withTLS(app(1), 2, true, true, true)}},
		{"tls-force-https-custom-port", model.Settings{HTTPPort: 8080, HTTPSPort: 8443, APIPort: 8899},
			[]model.Host{withTLS(app(1), 1, true, false, false)}},
		{"tls-force-https-port-443-explicit", model.Settings{HTTPPort: 8080, HTTPSPort: 443, APIPort: 8899},
			[]model.Host{withTLS(app(1), 1, true, false, false)}},
		{"tls-https-upstream-skip-verify", model.DefaultSettings(),
			[]model.Host{withTLS(skipVerify(proxy(3, true, "https://10.0.0.9", 8443, "unifi.example.com")), 1, true, true, false)}},
		{"tls-shared-resolver", model.DefaultSettings(), []model.Host{ // deliberately unsorted
			withTLS(proxy(3, true, "10.0.0.3", 80, "c.example.com"), 1, true, true, true),
			withTLS(proxy(1, true, "10.0.0.1", 80, "a.example.com"), 1, false, false, false),
			proxy(2, true, "10.0.0.2", 80, "b.example.com"),
			withTLS(proxy(4, true, "10.0.0.4", 80, "d.example.com"), 2, true, false, false),
		}},
		{"tls-disabled-host-omitted", model.DefaultSettings(), []model.Host{
			withTLS(proxy(1, false, "10.0.0.1", 80, "off.example.com"), 1, true, true, true),
			withTLS(proxy(2, true, "10.0.0.2", 80, "on.example.com"), 1, false, false, false),
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := Build(Input{Settings: tc.settings, Hosts: tc.hosts, Resolvers: tlsResolvers(),
				DynamicDir: testDir, ACMEStorage: testACME})
			if err := m.Validate(); err != nil {
				t.Fatalf("Validate: %v", err)
			}
			b, err := m.DynamicYAML()
			if err != nil {
				t.Fatal(err)
			}
			golden(t, "dynamic-"+tc.name, b)
		})
	}
}

// The golden files could be updated by mistake; these assertions cannot.
func TestTLSShapes(t *testing.T) {
	build := func(h model.Host, s model.Settings) HTTP {
		m := Build(Input{Settings: s, Hosts: []model.Host{h}, Resolvers: tlsResolvers(), DynamicDir: testDir, ACMEStorage: testACME})
		if err := m.Validate(); err != nil {
			t.Fatal(err)
		}
		return m.Dynamic.HTTP
	}
	base := proxy(7, true, "10.0.0.1", 80, "a.example.com")

	t.Run("no certificate renders only the web router", func(t *testing.T) {
		h := build(base, model.DefaultSettings())
		if len(h.Routers) != 1 || len(h.Middlewares) != 0 || h.Routers["host-7-http"].TLS != nil {
			t.Errorf("got %+v", h)
		}
	})

	t.Run("certificate without options forwards on both entrypoints", func(t *testing.T) {
		h := build(withTLS(base, 2, false, false, false), model.DefaultSettings())
		https, http := h.Routers["host-7-https"], h.Routers["host-7-http"]
		if https.TLS == nil || https.TLS.CertResolver != ResolverName(2) || https.EntryPoints[0] != EntryPointWebsecure ||
			https.Service != "host-7" || len(https.Middlewares) != 0 {
			t.Errorf("https router: %+v", https)
		}
		if http.TLS != nil || http.EntryPoints[0] != EntryPointWeb || http.Service != "host-7" || len(http.Middlewares) != 0 {
			t.Errorf("http router must forward to the upstream: %+v", http)
		}
		if https.Rule != http.Rule {
			t.Errorf("rules differ: %q vs %q", https.Rule, http.Rule)
		}
	})

	t.Run("force https redirects permanently", func(t *testing.T) {
		h := build(withTLS(base, 1, true, false, false), model.DefaultSettings())
		rs := h.Middlewares["host-7-redirect-https"].RedirectScheme
		if rs == nil || rs.Scheme != "https" || !rs.Permanent || rs.Port != "" {
			t.Errorf("redirect middleware: %+v", rs)
		}
		if got := h.Routers["host-7-http"].Middlewares; len(got) != 1 || got[0] != "host-7-redirect-https" {
			t.Errorf("http router middlewares: %v", got)
		}
	})

	t.Run("a non-default https port is in the redirect", func(t *testing.T) {
		h := build(withTLS(base, 1, true, false, false), model.Settings{HTTPPort: 8080, HTTPSPort: 8443, APIPort: 8899})
		if rs := h.Middlewares["host-7-redirect-https"].RedirectScheme; rs.Port != "8443" {
			t.Errorf("port = %q, want 8443", rs.Port)
		}
	})

	t.Run("hsts is a year, forced, and subdomains follow the flag", func(t *testing.T) {
		for _, sub := range []bool{false, true} {
			h := build(withTLS(base, 1, false, true, sub), model.DefaultSettings())
			hd := h.Middlewares["host-7-hsts"].Headers
			if hd == nil || hd.STSSeconds != 31536000 || !hd.ForceSTSHeader || hd.STSIncludeSubdomains != sub {
				t.Errorf("subdomains=%v: %+v", sub, hd)
			}
			if got := h.Routers["host-7-https"].Middlewares; len(got) != 1 || got[0] != "host-7-hsts" {
				t.Errorf("https router middlewares: %v", got)
			}
			if len(h.Routers["host-7-http"].Middlewares) != 0 {
				t.Errorf("HSTS must not be sent from the plain router: %v", h.Routers["host-7-http"].Middlewares)
			}
		}
	})
}

func TestValidateTLS(t *testing.T) {
	good := func() Model {
		return Build(Input{Settings: model.DefaultSettings(), Resolvers: tlsResolvers(), DynamicDir: testDir, ACMEStorage: testACME,
			Hosts: []model.Host{withTLS(proxy(1, true, "h", 80, "a.test"), 1, true, true, false)}})
	}
	if err := good().Validate(); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	for name, tc := range map[string]struct {
		mutate  func(*Model)
		wantErr string
	}{
		"unknown resolver":            {func(m *Model) { delete(m.Static.CertificatesResolvers, "resolver-1") }, "certificate resolver"},
		"missing redirect middleware": {func(m *Model) { delete(m.Dynamic.HTTP.Middlewares, "host-1-redirect-https") }, "middleware"},
		"missing hsts middleware":     {func(m *Model) { delete(m.Dynamic.HTTP.Middlewares, "host-1-hsts") }, "middleware"},
	} {
		t.Run(name, func(t *testing.T) {
			m := good()
			tc.mutate(&m)
			if err := m.Validate(); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("Validate() = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

// A host that names a resolver that was not passed to the renderer must be
// refused: the router would load and never obtain a certificate.
func TestHostWithUnknownResolverIsInvalid(t *testing.T) {
	m := Build(Input{Settings: model.DefaultSettings(), DynamicDir: testDir, ACMEStorage: testACME,
		Hosts: []model.Host{withTLS(proxy(1, true, "h", 80, "a.test"), 9, false, false, false)}})
	if err := m.Validate(); err == nil || !strings.Contains(err.Error(), "resolver-9") {
		t.Errorf("Validate() = %v", err)
	}
}

// Hosts never change traefik.yml (3.1 proved it for the old shape; this keeps
// it true now that hosts carry TLS options).
func TestHostsTLSDoNotChangeStaticConfig(t *testing.T) {
	static := func(hosts []model.Host) string {
		b, err := Build(Input{Settings: model.DefaultSettings(), Hosts: hosts, Resolvers: tlsResolvers(),
			DynamicDir: testDir, ACMEStorage: testACME}).StaticYAML()
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	none := static(nil)
	with := static([]model.Host{
		withTLS(proxy(1, true, "h", 80, "a.test"), 1, true, true, true),
		withTLS(proxy(2, true, "h", 80, "b.test"), 2, false, false, false),
	})
	if none != with {
		t.Errorf("hosts changed traefik.yml:\n%s\n---\n%s", none, with)
	}
}
