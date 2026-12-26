package render

// Precedence between routers is exact domain > wildcard domain > catch-all,
// whatever the rule lengths: exact routers keep Traefik's default priority (the
// rule length, at least 9), wildcard routers have 2 and catch-all routers 1.

import (
	"reflect"
	"slices"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

// wantRouter is what matters of a router for precedence.
type wantRouter struct {
	rule     string
	priority int
}

func shapes(m Model) map[string]wantRouter {
	out := map[string]wantRouter{}
	for name, r := range m.Dynamic.HTTP.Routers {
		out[name] = wantRouter{r.Rule, r.Priority}
	}
	return out
}

func mixedRedirect(force bool, tls bool) model.Host {
	h := redirect(7, true, "https://new.example", true, true, "*.old.example", "old.example")
	if tls {
		h = withTLS(h, 3, force, false, false)
	}
	return h
}

func TestPrioritySplitGolden(t *testing.T) {
	forced := mixedRedirect(true, true)
	cases := []struct {
		name string
		host model.Host
	}{
		{"wildcard-mixed-no-certificate", proxy(1, true, "10.0.0.1", 80, "*.example.com", "example.com")},
		{"redirect-wildcard-mixed", mixedRedirect(false, false)},
		{"redirect-wildcard-mixed-tls", mixedRedirect(false, true)},
		{"redirect-wildcard-mixed-force-https", forced},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, err := buildWildcard(t, "cloudflare", tc.host).DynamicYAML()
			if err != nil {
				t.Fatal(err)
			}
			golden(t, "dynamic-"+tc.name, b)
		})
	}
}

func TestRouterNamesAndPriorities(t *testing.T) {
	const (
		exact = "Host(`a.example.com`) || Host(`example.org`)"
		wild  = "Host(`*.example.com`) || Host(`*.example.net`)"
	)
	domains := []string{"*.example.com", "a.example.com", "*.example.net", "example.org"}
	mixed := map[string]wantRouter{
		"host-1-ep-1-http":           {exact, 0},
		"host-1-ep-1-https":          {exact, 0},
		"host-1-ep-1-wildcard-http":  {wild, 2},
		"host-1-ep-1-wildcard-https": {wild, 2},
	}
	for name, tc := range map[string]struct {
		host model.Host
		want map[string]wantRouter
	}{
		"exact only": {withTLS(proxy(1, true, "h", 80, "a.example.com"), 3, false, false, false), map[string]wantRouter{
			"host-1-ep-1-http":  {"Host(`a.example.com`)", 0},
			"host-1-ep-1-https": {"Host(`a.example.com`)", 0},
		}},
		"wildcards only keeps the normal names": {withTLS(proxy(1, true, "h", 80, "*.example.com", "*.example.net"), 3, false, false, false), map[string]wantRouter{
			"host-1-ep-1-http":  {wild, 2},
			"host-1-ep-1-https": {wild, 2},
		}},
		"proxy, both kinds":                      {withTLS(proxy(1, true, "h", 80, domains...), 3, false, false, false), mixed},
		"proxy, both kinds, force HTTPS":         {withTLS(proxy(1, true, "h", 80, domains...), 3, true, false, false), mixed},
		"redirection, both kinds":                {withTLS(redirect(1, true, "https://n.example", true, true, domains...), 3, false, false, false), mixed},
		"redirection, both kinds, force HTTPS":   {withTLS(redirect(1, true, "https://n.example", true, true, domains...), 3, true, false, false), mixed},
		"proxy, both kinds, without certificate": {proxy(1, true, "h", 80, domains...), map[string]wantRouter{"host-1-ep-1-http": {exact, 0}, "host-1-ep-1-wildcard-http": {wild, 2}}},
	} {
		t.Run(name, func(t *testing.T) {
			if got := shapes(buildWildcard(t, "cloudflare", tc.host)); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("routers =\n%+v\nwant\n%+v", got, tc.want)
			}
		})
	}
}

// The two routers of a split listener differ only in rule and priority.
func TestSplitRoutersShareEverythingElse(t *testing.T) {
	h := withList(proxy(1, true, "h", 80, "*.example.com", "example.com"), 1)
	custom := withCustom(proxy(2, true, "h", 80, "*.example.org", "example.org"), 5, true, true)
	m := Build(Input{Entrypoints: []model.Entrypoint{defaultEP(), {ID: 2, Name: "tls", HTTPSPort: 8443}},
		Settings: model.DefaultSettings(), DynamicDir: testDir, CertsDir: "/data/certs",
		Hosts:        []model.Host{on(withTLS(h, 3, true, true, false), 1, 2), custom},
		Resolvers:    dnsResolvers(),
		ACMEStorage:  testACME,
		DNSProvider:  "cloudflare",
		AccessLists:  accessLists(),
		Certificates: []Certificate{fixtureCert(5, "pem")},
	})
	if err := m.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	r := m.Dynamic.HTTP.Routers
	pairs := [][2]string{
		{"host-1-ep-1-http", "host-1-ep-1-wildcard-http"},
		{"host-1-ep-1-https", "host-1-ep-1-wildcard-https"},
		{"host-1-ep-2-https", "host-1-ep-2-wildcard-https"},
		{"host-2-ep-1-http", "host-2-ep-1-wildcard-http"},
		{"host-2-ep-1-https", "host-2-ep-1-wildcard-https"},
	}
	for _, p := range pairs {
		a, aok := r[p[0]]
		b, bok := r[p[1]]
		if !aok || !bok {
			t.Errorf("routers %v: present %v, %v", p, aok, bok)
			continue
		}
		if a.Service != b.Service || !slices.Equal(a.Middlewares, b.Middlewares) ||
			!slices.Equal(a.EntryPoints, b.EntryPoints) || !reflect.DeepEqual(a.TLS, b.TLS) {
			t.Errorf("%v differ: %+v vs %+v", p, a, b)
		}
	}
	// HTTPS only entrypoint: no HTTP router of either kind.
	for _, n := range []string{"host-1-ep-2-http", "host-1-ep-2-wildcard-http"} {
		if _, ok := r[n]; ok {
			t.Errorf("%s must not exist", n)
		}
	}
	// One certificate request for the whole host, on both routers.
	want := []TLSDomain{{Main: "*.example.com", SANs: []string{"example.com"}}}
	if tls := r["host-1-ep-1-wildcard-https"].TLS; tls == nil || !reflect.DeepEqual(tls.Domains, want) {
		t.Errorf("tls of the wildcard router: %+v", tls)
	}
}
