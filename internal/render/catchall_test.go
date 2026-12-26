package render

// The catch-all of an entrypoint: what it answers for a domain no enabled host
// serves there.

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

const testPanelURL = "http://127.0.0.1:81"

func pageEP() model.Entrypoint {
	e := defaultEP()
	e.CatchAll, e.CatchAllScheme = model.CatchAllPage, "http"
	return e
}

func forwardEP(scheme, host string, port int, skip bool) model.Entrypoint {
	e := defaultEP()
	e.CatchAll = model.CatchAllForward
	e.CatchAllScheme, e.CatchAllHost, e.CatchAllPort, e.CatchAllSkipTLSVerify = scheme, host, port, skip
	return e
}

func httpsOnly(e model.Entrypoint) model.Entrypoint { e.HTTPPort = nil; return e }

func buildForCatchAll(t *testing.T, eps []model.Entrypoint, hosts ...model.Host) Model {
	t.Helper()
	m := Build(Input{Entrypoints: eps, Settings: model.DefaultSettings(), Hosts: hosts, // TLS-ALPN: it loads without any HTTP port, for the HTTPS-only case.
		Resolvers:  []model.Resolver{resolverOf(2, model.ChallengeTLS, false)},
		DynamicDir: testDir, ACMEStorage: testACME, PanelURL: testPanelURL})
	if err := m.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	return m
}

func TestCatchAllGolden(t *testing.T) {
	cases := []struct {
		name  string
		ep    model.Entrypoint
		hosts []model.Host
	}{
		{"catchall-page", pageEP(), nil},
		{"catchall-page-https-only", httpsOnly(pageEP()), nil},
		{"catchall-forward", forwardEP("http", "10.0.0.20", 8080, false), nil},
		{"catchall-forward-skip-verify", forwardEP("https", "10.0.0.20", 8443, true), nil},
		{"catchall-forward-ipv6", forwardEP("http", "2001:db8::20", 8080, false), nil},
		{"catchall-with-hosts", pageEP(), []model.Host{
			proxy(1, true, "10.0.0.1", 80, "on.example.com"),
			skipVerify(proxy(2, false, "https://10.0.0.2", 443, "off.example.com")),
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, err := buildForCatchAll(t, []model.Entrypoint{tc.ep}, tc.hosts...).DynamicYAML()
			if err != nil {
				t.Fatal(err)
			}
			golden(t, "dynamic-"+tc.name, b)
		})
	}
}

// The golden files could be updated by mistake; these assertions cannot.
func TestCatchAllRouters(t *testing.T) {
	for name, ep := range map[string]model.Entrypoint{
		"page":    pageEP(),
		"forward": forwardEP("https", "nas.lan", 443, false),
	} {
		t.Run(name, func(t *testing.T) {
			m := buildForCatchAll(t, []model.Entrypoint{ep})
			want := map[string]string{"ep-1-catchall-http": "ep-1-web", "ep-1-catchall-https": "ep-1-websecure"}
			if len(m.Dynamic.HTTP.Routers) != len(want) {
				t.Fatalf("routers: %+v", m.Dynamic.HTTP.Routers)
			}
			for n, entry := range want {
				r, ok := m.Dynamic.HTTP.Routers[n]
				if !ok || r.Rule != "PathPrefix(`/`)" || r.Priority != 1 || !slices.Equal(r.EntryPoints, []string{entry}) {
					t.Errorf("%s: %+v", n, r)
				}
			}
			if r := m.Dynamic.HTTP.Routers["ep-1-catchall-http"]; r.TLS != nil {
				t.Errorf("the HTTP router has tls: %+v", r.TLS)
			}
			// No certificate is ever requested, even with resolvers configured.
			if tls := m.Dynamic.HTTP.Routers["ep-1-catchall-https"].TLS; tls == nil || tls.CertResolver != "" || tls.Domains != nil {
				t.Errorf("https tls block: %+v, want an empty one", tls)
			}
			if m.Dynamic.HTTP.ServersTransports != nil {
				t.Errorf("transports without skip verify: %+v", m.Dynamic.HTTP.ServersTransports)
			}
		})
	}
}

// Without hosts or a catch-all the file stays "{}": Traefik rejects empty
// sections. CatchAll "" (an entrypoint built without the field) means none.
func TestCatchAllNone(t *testing.T) {
	for _, mode := range []string{"", model.CatchAllNone} {
		e := defaultEP()
		e.CatchAll = mode
		b, err := buildForCatchAll(t, []model.Entrypoint{e}).DynamicYAML()
		if err != nil {
			t.Fatal(err)
		}
		golden(t, "dynamic-no-hosts", b)
	}
}

// A catch-all with only disabled hosts is still a valid, non-empty file.
func TestCatchAllWithOnlyDisabledHosts(t *testing.T) {
	m := buildForCatchAll(t, []model.Entrypoint{pageEP()}, proxy(1, false, "h", 80, "off.example.com"))
	b, err := m.DynamicYAML()
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "dynamic-catchall-page", b)
}

// The page's service and middleware are shared; each entrypoint has its own
// routers and forward service, and one without a catch-all has nothing.
func TestCatchAllSeveralEntrypoints(t *testing.T) {
	page2 := model.Entrypoint{ID: 2, Name: "two", HTTPSPort: 8443, CatchAll: model.CatchAllPage}
	fwd := model.Entrypoint{ID: 3, Name: "three", HTTPPort: ptrInt(8080), HTTPSPort: 9443, CatchAll: model.CatchAllForward,
		CatchAllScheme: "https", CatchAllHost: "10.0.0.9", CatchAllPort: 8443, CatchAllSkipTLSVerify: true}
	none := model.Entrypoint{ID: 4, Name: "four", HTTPPort: ptrInt(8081), HTTPSPort: 9444, CatchAll: model.CatchAllNone}
	m := buildForCatchAll(t, []model.Entrypoint{pageEP(), page2, fwd, none},
		skipVerify(proxy(1, true, "https://10.0.0.1", 443, "a.example.com")))
	var names []string
	for n := range m.Dynamic.HTTP.Routers {
		names = append(names, n)
	}
	slices.Sort(names)
	want := []string{"ep-1-catchall-http", "ep-1-catchall-https", "ep-2-catchall-https",
		"ep-3-catchall-http", "ep-3-catchall-https", "host-1-ep-1-http"}
	if !reflect.DeepEqual(names, want) {
		t.Errorf("routers = %v, want %v", names, want)
	}
	for _, n := range []string{"ep-1-catchall-http", "ep-2-catchall-https"} {
		r := m.Dynamic.HTTP.Routers[n]
		if r.Service != "fallback-page" || !slices.Equal(r.Middlewares, []string{"fallback-page"}) {
			t.Errorf("%s: %+v", n, r)
		}
	}
	if r := m.Dynamic.HTTP.Routers["ep-3-catchall-https"]; r.Service != "ep-3-catchall" || len(r.Middlewares) != 0 {
		t.Errorf("forward router: %+v", r)
	}
	lb := m.Dynamic.HTTP.Services["ep-3-catchall"].LoadBalancer
	if lb.ServersTransport != SkipTLSVerifyTransport || len(lb.Servers) != 1 || lb.Servers[0].URL != "https://10.0.0.9:8443" {
		t.Errorf("forward service: %+v", lb)
	}
	if len(m.Dynamic.HTTP.ServersTransports) != 1 {
		t.Errorf("transports: %+v", m.Dynamic.HTTP.ServersTransports)
	}
	b, err := m.DynamicYAML()
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(b), "path: /fallback-page"); n != 1 {
		t.Errorf("replacePath middleware appears %d times:\n%s", n, b)
	}
}
