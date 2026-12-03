package render

import (
	"regexp"
	"strings"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

func redirect(id int64, enabled bool, target string, permanent, preserve bool, domains ...string) model.Host {
	code := model.RedirectTemporary
	if permanent {
		code = model.RedirectPermanent
	}
	return model.Host{ID: id, Kind: model.KindRedirect, Enabled: enabled, Domains: domains,
		RedirectTarget: target, RedirectStatusCode: code, RedirectPreservePath: preserve}
}

func TestDynamicRedirectGolden(t *testing.T) {
	old := func(id int64) model.Host {
		return redirect(id, true, "https://new.example:8443/base/", true, true, "old.example", "www.old.example")
	}
	cases := []struct {
		name     string
		settings model.Settings
		hosts    []model.Host
	}{
		{"redirect-plain", model.DefaultSettings(), []model.Host{old(7)}},
		{"redirect-drop-path-temporary", model.DefaultSettings(), []model.Host{
			redirect(7, true, "https://new.example/landing", false, false, "old.example")}},
		{"redirect-certificate", model.DefaultSettings(), []model.Host{withTLS(old(7), 1, false, false, false)}},
		{"redirect-force-https", model.DefaultSettings(), []model.Host{withTLS(old(7), 1, true, false, false)}},
		{"redirect-force-https-custom-port", model.Settings{HTTPPort: 8080, HTTPSPort: 8443, APIPort: 8899},
			[]model.Host{withTLS(old(7), 2, true, false, false)}},
		{"redirect-special-characters", model.DefaultSettings(), []model.Host{
			redirect(7, true, "https://new.example/a$1/b$$/{{x}}/c+d(e)", true, true, "old.example"),
			redirect(8, true, "https://new.example/a$1", false, false, "other.example"),
		}},
		{"redirect-with-proxy-and-disabled", model.DefaultSettings(), []model.Host{ // deliberately unsorted
			redirect(3, false, "https://off.example", true, true, "off.example"),
			proxy(2, true, "10.0.0.2", 80, "app.example.com"),
			withTLS(redirect(1, true, "http://plain.example", true, false, "r.example.com"), 1, true, false, false),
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
			if strings.Contains(string(b), "{{") {
				t.Errorf("the dynamic file contains a template action:\n%s", b)
			}
			golden(t, "dynamic-"+tc.name, b)
		})
	}
}

// The golden files could be updated by mistake; these assertions cannot.
func TestRedirectShapes(t *testing.T) {
	build := func(h model.Host, s model.Settings) HTTP {
		m := Build(Input{Settings: s, Hosts: []model.Host{h}, Resolvers: tlsResolvers(), DynamicDir: testDir, ACMEStorage: testACME})
		if err := m.Validate(); err != nil {
			t.Fatal(err)
		}
		return m.Dynamic.HTTP
	}
	rr := func(h HTTP, name string) RedirectRegex {
		t.Helper()
		mw, ok := h.Middlewares[name]
		if !ok || mw.RedirectRegex == nil {
			t.Fatalf("no redirectRegex middleware %q in %v", name, h.Middlewares)
		}
		return *mw.RedirectRegex
	}

	t.Run("no certificate: one router, no service of its own", func(t *testing.T) {
		h := build(redirect(7, true, "https://new.example:8443/base/", true, true, "old.example"), model.DefaultSettings())
		if len(h.Routers) != 1 || len(h.Services) != 0 || len(h.ServersTransports) != 0 {
			t.Fatalf("routers %v services %v", h.Routers, h.Services)
		}
		r := h.Routers["host-7-http"]
		if r.Service != NoopService || strings.Join(r.Middlewares, ",") != "host-7-redirect" || r.Rule != "Host(`old.example`)" {
			t.Errorf("router: %+v", r)
		}
		got := rr(h, "host-7-redirect")
		want := RedirectRegex{Regex: `^https?://[^/]+(.*)$`, Replacement: "https://new.example:8443/base${1}", Permanent: true}
		if got != want {
			t.Errorf("middleware %+v, want %+v", got, want)
		}
	})

	t.Run("temporary and no path: the target is the replacement", func(t *testing.T) {
		h := build(redirect(7, true, "https://new.example/landing/", false, false, "old.example"), model.DefaultSettings())
		got := rr(h, "host-7-redirect")
		want := RedirectRegex{Regex: `^https?://[^/]+.*$`, Replacement: "https://new.example/landing/", Permanent: false}
		if got != want {
			t.Errorf("middleware %+v, want %+v", got, want)
		}
	})

	t.Run("dollar signs are doubled", func(t *testing.T) {
		h := build(redirect(7, true, "https://new.example/p$1x/$$", true, true, "old.example"), model.DefaultSettings())
		if got := rr(h, "host-7-redirect").Replacement; got != "https://new.example/p$$1x/$$$$${1}" {
			t.Errorf("replacement %q", got)
		}
	})

	t.Run("replacement expands like Traefik does", func(t *testing.T) {
		// Traefik runs regexp.ReplaceAllString with this regex and replacement.
		for _, tc := range []struct {
			target   string
			preserve bool
			url      string
			want     string
		}{
			{"https://new.example/base/", true, "http://old.example/a/b?x=1&y=$z", "https://new.example/base/a/b?x=1&y=$z"},
			{"https://new.example/p$1", true, "https://OLD.example:8443/", "https://new.example/p$1/"},
			{"https://new.example:8443", true, "http://old.example/", "https://new.example:8443/"},
			{"https://new.example/landing", false, "http://old.example/a/b?x=1", "https://new.example/landing"},
			{"https://new.example/$$", false, "http://old.example/", "https://new.example/$$"},
		} {
			h := build(redirect(7, true, tc.target, true, tc.preserve, "old.example"), model.DefaultSettings())
			m := rr(h, "host-7-redirect")
			got := regexp.MustCompile(m.Regex).ReplaceAllString(tc.url, m.Replacement)
			if got != tc.want {
				t.Errorf("%s (preserve %v) on %s: %q, want %q", tc.target, tc.preserve, tc.url, got, tc.want)
			}
		}
	})

	t.Run("certificate: both routers redirect to the target", func(t *testing.T) {
		h := build(withTLS(redirect(7, true, "https://new.example", true, true, "old.example"), 1, false, false, false), model.DefaultSettings())
		for _, name := range []string{"host-7-http", "host-7-https"} {
			r, ok := h.Routers[name]
			if !ok || r.Service != NoopService || strings.Join(r.Middlewares, ",") != "host-7-redirect" {
				t.Errorf("%s: %+v", name, r)
			}
		}
		if tl := h.Routers["host-7-https"].TLS; tl == nil || tl.CertResolver != "resolver-1" {
			t.Errorf("https router TLS: %+v", tl)
		}
		if _, ok := h.Middlewares["host-7-hsts"]; ok {
			t.Error("a Redirection Host never gets HSTS")
		}
	})

	t.Run("force HTTPS: http goes to https first, https to the target", func(t *testing.T) {
		h := build(withTLS(redirect(7, true, "https://new.example", true, true, "old.example"), 1, true, false, false),
			model.Settings{HTTPPort: 80, HTTPSPort: 8443, APIPort: 8899})
		if mws := h.Routers["host-7-http"].Middlewares; strings.Join(mws, ",") != "host-7-redirect-https" {
			t.Errorf("http router middlewares %v", mws)
		}
		if mws := h.Routers["host-7-https"].Middlewares; strings.Join(mws, ",") != "host-7-redirect" {
			t.Errorf("https router middlewares %v", mws)
		}
		if rs := h.Middlewares["host-7-redirect-https"].RedirectScheme; rs == nil || rs.Port != "8443" || rs.Scheme != "https" {
			t.Errorf("redirectScheme: %+v", rs)
		}
	})

	t.Run("disabled hosts are left out", func(t *testing.T) {
		m := Build(Input{Settings: model.DefaultSettings(), DynamicDir: testDir,
			Hosts: []model.Host{redirect(1, false, "https://new.example", true, true, "old.example")}})
		if err := m.Validate(); err != nil {
			t.Fatal(err)
		}
		b, _ := m.DynamicYAML()
		if string(b) != "{}\n" {
			t.Errorf("a disabled Redirection Host rendered: %s", b)
		}
	})
}

func TestValidateRedirects(t *testing.T) {
	good := func() Model {
		return Build(Input{Settings: model.DefaultSettings(), DynamicDir: testDir,
			Hosts: []model.Host{redirect(1, true, "https://new.example", true, true, "old.example")}})
	}
	if err := good().Validate(); err != nil {
		t.Fatalf("baseline: %v", err)
	}
	for name, mutate := range map[string]func(*Model){
		"empty regex":       func(m *Model) { setRegex(m, "", "https://x") },
		"empty replacement": func(m *Model) { setRegex(m, `^(.*)$`, "") },
		"invalid regex":     func(m *Model) { setRegex(m, `^(unclosed`, "https://x") },
	} {
		m := good()
		mutate(&m)
		if err := m.Validate(); err == nil {
			t.Errorf("%s: Validate accepted it", name)
		}
	}

	// A stored target that no longer parses must stop the apply, not render a
	// broken redirect.
	bad := Build(Input{Settings: model.DefaultSettings(), DynamicDir: testDir,
		Hosts: []model.Host{redirect(1, true, "not a url", true, true, "old.example")}})
	if err := bad.Validate(); err == nil {
		t.Error("Validate accepted a host whose target does not parse")
	}
}

func setRegex(m *Model, regex, replacement string) {
	mw := m.Dynamic.HTTP.Middlewares["host-1-redirect"]
	mw.RedirectRegex.Regex, mw.RedirectRegex.Replacement = regex, replacement
	m.Dynamic.HTTP.Middlewares["host-1-redirect"] = mw
}

func TestDuplicateRedirectRouterIsReported(t *testing.T) {
	m := Build(Input{Settings: model.DefaultSettings(), DynamicDir: testDir, Hosts: []model.Host{
		redirect(1, true, "https://a.example", true, true, "a.test"),
		redirect(1, true, "https://b.example", true, true, "b.test"),
	}})
	if err := m.Validate(); err == nil {
		t.Error("two hosts with one ID were accepted")
	}
}
