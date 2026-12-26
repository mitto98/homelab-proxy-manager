package render

import (
	"reflect"
	"strings"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

// dnsResolvers has a DNS resolver (3) next to the usual two.
func dnsResolvers() []model.Resolver {
	return append(tlsResolvers(), resolverOf(3, model.ChallengeDNS, false))
}

func buildWildcard(t *testing.T, provider string, hosts ...model.Host) Model {
	t.Helper()
	m := Build(Input{Entrypoints: defaultEPs(), Settings: model.DefaultSettings(), Hosts: hosts, Resolvers: dnsResolvers(),
		DynamicDir: testDir, ACMEStorage: testACME, DNSProvider: provider})
	if err := m.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	return m
}

func TestWildcardGolden(t *testing.T) {
	cases := []struct {
		name  string
		hosts []model.Host
	}{
		{"wildcard-only", []model.Host{
			withTLS(proxy(1, true, "10.0.0.1", 80, "*.example.com"), 3, false, false, false)}},
		{"wildcard-plus-apex", []model.Host{
			withTLS(proxy(1, true, "10.0.0.1", 80, "*.example.com", "example.com"), 3, true, true, false)}},
		// The apex written first must not change the output.
		{"apex-then-wildcard", []model.Host{
			withTLS(proxy(1, true, "10.0.0.1", 80, "example.com", "*.example.com"), 3, false, false, false)}},
		{"wildcard-and-unrelated-domain", []model.Host{
			withTLS(proxy(1, true, "10.0.0.1", 80, "*.example.com", "app.other.org", "www.example.com"), 3, false, false, false)}},
		{"two-wildcards-one-apex", []model.Host{
			withTLS(proxy(1, true, "10.0.0.1", 80, "*.example.com", "*.example.org", "example.org"), 3, false, false, false)}},
		// A DNS resolver does not force a wildcard: an ordinary host keeps the
		// plain router and no domains key.
		{"dns-resolver-ordinary-host", []model.Host{
			withTLS(proxy(1, true, "10.0.0.1", 80, "app.example.com"), 3, false, false, false)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, err := buildWildcard(t, "cloudflare", tc.hosts...).DynamicYAML()
			if err != nil {
				t.Fatal(err)
			}
			golden(t, "dynamic-"+tc.name, b)
		})
	}
}

func TestStaticDNSResolverGolden(t *testing.T) {
	m := Build(Input{Entrypoints: defaultEPs(), Settings: model.DefaultSettings(), DynamicDir: testDir, ACMEStorage: testACME,
		DNSProvider: "cloudflare", Resolvers: []model.Resolver{
			resolverOf(1, model.ChallengeHTTP, false),
			resolverOf(2, model.ChallengeDNS, true),
		}})
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	b, err := m.StaticYAML()
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "static-dns-resolver", b)
}

// The golden files could be updated by mistake; these assertions cannot.
func TestWildcardShapes(t *testing.T) {
	wc := func(domains ...string) []TLSDomain {
		m := buildWildcard(t, "cloudflare", withTLS(proxy(1, true, "10.0.0.1", 80, domains...), 3, false, false, false))
		r := m.Dynamic.HTTP.Routers["host-1-ep-1-https"]
		if r.TLS == nil || r.TLS.CertResolver != "resolver-3" {
			t.Fatalf("https router: %+v", r)
		}
		return r.TLS.Domains
	}
	cases := []struct {
		name    string
		domains []string
		want    []TLSDomain
	}{
		{"wildcard alone", []string{"*.example.com"}, []TLSDomain{{Main: "*.example.com"}}},
		{"apex becomes a SAN", []string{"*.example.com", "example.com"}, []TLSDomain{{Main: "*.example.com", SANs: []string{"example.com"}}}},
		{"order of the host does not matter", []string{"example.com", "*.example.com"}, []TLSDomain{{Main: "*.example.com", SANs: []string{"example.com"}}}},
		{"one label below is covered by the wildcard", []string{"*.example.com", "www.example.com"}, []TLSDomain{{Main: "*.example.com"}}},
		{"two labels below is not", []string{"*.example.com", "a.b.example.com"}, []TLSDomain{{Main: "*.example.com"}, {Main: "a.b.example.com"}}},
		{"an unrelated domain still gets a certificate", []string{"*.example.com", "app.other.org"}, []TLSDomain{{Main: "*.example.com"}, {Main: "app.other.org"}}},
		{"each apex goes to its own wildcard", []string{"*.example.com", "*.example.org", "example.org"},
			[]TLSDomain{{Main: "*.example.com"}, {Main: "*.example.org", SANs: []string{"example.org"}}}},
		{"a wildcard of a subzone does not cover the parent", []string{"*.lab.example.com", "example.com"},
			[]TLSDomain{{Main: "*.lab.example.com"}, {Main: "example.com"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := wc(tc.domains...); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("domains = %+v, want %+v", got, tc.want)
			}
		})
	}

	t.Run("no wildcard, no domains key", func(t *testing.T) {
		m := buildWildcard(t, "cloudflare", withTLS(proxy(1, true, "10.0.0.1", 80, "a.example.com", "b.example.com"), 3, false, false, false))
		if d := m.Dynamic.HTTP.Routers["host-1-ep-1-https"].TLS.Domains; d != nil {
			t.Errorf("domains = %+v", d)
		}
	})

	t.Run("the rule matches the wildcard", func(t *testing.T) {
		m := buildWildcard(t, "cloudflare", withTLS(proxy(1, true, "10.0.0.1", 80, "*.example.com", "example.com"), 3, false, false, false))
		for name, want := range map[string]string{
			"host-1-ep-1-https":          "Host(`example.com`)",
			"host-1-ep-1-wildcard-https": "Host(`*.example.com`)",
		} {
			if got := m.Dynamic.HTTP.Routers[name].Rule; got != want {
				t.Errorf("%s rule = %q, want %q", name, got, want)
			}
		}
	})

	t.Run("tls domains stay inside the router and never become a top-level section", func(t *testing.T) {
		m := buildWildcard(t, "cloudflare", withTLS(proxy(1, true, "10.0.0.1", 80, "*.example.com", "example.com"), 3, false, false, false))
		if m.Dynamic.TLS != nil {
			t.Errorf("top-level tls section: %+v", m.Dynamic.TLS)
		}
		b, _ := m.DynamicYAML()
		if strings.Contains(string(b), "\ntls:") {
			t.Errorf("top-level tls: in\n%s", b)
		}
	})

	t.Run("the web router has no tls block", func(t *testing.T) {
		m := buildWildcard(t, "cloudflare", withTLS(proxy(1, true, "10.0.0.1", 80, "*.example.com"), 3, false, false, false))
		if m.Dynamic.HTTP.Routers["host-1-ep-1-http"].TLS != nil {
			t.Error("the HTTP router must not carry tls")
		}
	})
}

func TestDNSChallengeEntry(t *testing.T) {
	m := Build(Input{Entrypoints: defaultEPs(), Settings: model.DefaultSettings(), DynamicDir: testDir, ACMEStorage: testACME,
		DNSProvider: "hetzner", Resolvers: []model.Resolver{resolverOf(1, model.ChallengeDNS, false)}})
	a := m.Static.CertificatesResolvers[ResolverName(1)].ACME
	if a.DNSChallenge == nil || a.DNSChallenge.Provider != "hetzner" || a.HTTPChallenge != nil || a.TLSChallenge != nil {
		t.Errorf("dns resolver: %+v", a)
	}
}

// Traefik refuses to start on a dns resolver with no provider, so rendering must
// fail before anything is written; and a plain resolver must not mention it.
func TestDNSResolverNeedsProvider(t *testing.T) {
	in := Input{Entrypoints: defaultEPs(), Settings: model.DefaultSettings(), DynamicDir: testDir, ACMEStorage: testACME,
		Resolvers: []model.Resolver{resolverOf(1, model.ChallengeDNS, false)}}
	if err := Build(in).Validate(); err == nil || !strings.Contains(err.Error(), "DNS provider") {
		t.Errorf("Validate() = %v", err)
	}
	in.Resolvers = []model.Resolver{resolverOf(1, model.ChallengeHTTP, false)}
	if err := Build(in).Validate(); err != nil {
		t.Errorf("an http resolver without a DNS provider must be fine: %v", err)
	}
	b, _ := Build(Input{Entrypoints: defaultEPs(), Settings: model.DefaultSettings(), DynamicDir: testDir, ACMEStorage: testACME,
		DNSProvider: "cloudflare", Resolvers: in.Resolvers}).StaticYAML()
	if strings.Contains(string(b), "dnsChallenge") {
		t.Errorf("the provider leaked into an http resolver:\n%s", b)
	}
}
