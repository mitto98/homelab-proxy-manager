package render

import (
	"fmt"
	"strings"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

func resolverOf(id int64, challenge string, staging bool) model.Resolver {
	return model.Resolver{ID: id, Name: fmt.Sprintf("r%d", id), Email: fmt.Sprintf("r%d@example.com", id),
		Challenge: challenge, UseStaging: staging}
}

const testACME = "/data/acme.json"

func TestStaticResolversGolden(t *testing.T) {
	cases := []struct {
		name      string
		resolvers []model.Resolver
	}{
		{"no-resolvers", nil},
		{"http-resolver", []model.Resolver{resolverOf(1, model.ChallengeHTTP, false)}},
		{"tls-alpn-resolver", []model.Resolver{resolverOf(2, model.ChallengeTLS, false)}},
		{"staging-http-resolver", []model.Resolver{resolverOf(3, model.ChallengeHTTP, true)}},
		{"staging-tls-alpn-resolver", []model.Resolver{resolverOf(4, model.ChallengeTLS, true)}},
		{"several-resolvers", []model.Resolver{ // deliberately unsorted input
			resolverOf(10, model.ChallengeTLS, true),
			resolverOf(2, model.ChallengeHTTP, false),
			resolverOf(3, model.ChallengeTLS, false),
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := Build(Input{Entrypoints: defaultEPs(), Settings: model.DefaultSettings(), Resolvers: tc.resolvers,
				DynamicDir: testDir, ACMEStorage: testACME})
			if err := m.Validate(); err != nil {
				t.Fatalf("Validate: %v", err)
			}
			b, err := m.StaticYAML()
			if err != nil {
				t.Fatal(err)
			}
			golden(t, "static-"+tc.name, b)
		})
	}
}

// The golden files could be updated by mistake; these assertions cannot.
func TestResolverEntries(t *testing.T) {
	m := Build(Input{Entrypoints: defaultEPs(), Settings: model.DefaultSettings(), DynamicDir: testDir, ACMEStorage: testACME,
		Resolvers: []model.Resolver{
			resolverOf(1, model.ChallengeHTTP, false),
			resolverOf(2, model.ChallengeTLS, true),
		}})
	h := m.Static.CertificatesResolvers[ResolverName(1)].ACME
	if h.HTTPChallenge == nil || h.HTTPChallenge.EntryPoint != "ep-1-web" || h.TLSChallenge != nil {
		t.Errorf("http resolver: %+v", h)
	}
	if h.CAServer != "" {
		t.Errorf("a production resolver must not set caServer, got %q", h.CAServer)
	}
	if h.Storage != testACME || h.Email != "r1@example.com" {
		t.Errorf("http resolver storage/email: %+v", h)
	}
	a := m.Static.CertificatesResolvers[ResolverName(2)].ACME
	if a.TLSChallenge == nil || a.HTTPChallenge != nil {
		t.Errorf("tls resolver: %+v", a)
	}
	if a.CAServer != LetsEncryptStagingCA {
		t.Errorf("staging resolver caServer = %q", a.CAServer)
	}
	b, err := m.StaticYAML()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "tlsChallenge: {}") {
		t.Errorf("TLS-ALPN must render as \"tlsChallenge: {}\":\n%s", b)
	}
}

// Hosts never reach traefik.yml, so a host change must not change its bytes:
// that is what keeps host edits from restarting Traefik.
func TestStaticIgnoresHosts(t *testing.T) {
	rs := []model.Resolver{resolverOf(1, model.ChallengeHTTP, false)}
	static := func(hosts []model.Host) string {
		b, err := Build(Input{Entrypoints: defaultEPs(), Settings: model.DefaultSettings(), Hosts: hosts, Resolvers: rs,
			DynamicDir: testDir, ACMEStorage: testACME}).StaticYAML()
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	base := static(nil)
	for name, hosts := range map[string][]model.Host{
		"one host":      {proxy(1, true, "10.0.0.1", 80, "a.example.com")},
		"many hosts":    {proxy(1, true, "10.0.0.1", 80, "a.example.com"), skipVerify(proxy(2, true, "https://h", 443, "b.example.com"))},
		"disabled host": {proxy(3, false, "10.0.0.1", 80, "c.example.com")},
	} {
		if got := static(hosts); got != base {
			t.Errorf("%s changed traefik.yml:\n%s", name, got)
		}
	}
}

func TestOutputIsIndependentOfResolverOrder(t *testing.T) {
	a := []model.Resolver{resolverOf(1, model.ChallengeHTTP, false), resolverOf(2, model.ChallengeTLS, false), resolverOf(3, model.ChallengeHTTP, true)}
	b := []model.Resolver{a[2], a[0], a[1]}
	render := func(r []model.Resolver) string {
		out, err := Build(Input{Entrypoints: defaultEPs(), Settings: model.DefaultSettings(), Resolvers: r, DynamicDir: testDir, ACMEStorage: testACME}).StaticYAML()
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	if render(a) != render(b) {
		t.Error("output depends on the order of the input resolvers")
	}
}

func TestValidateResolvers(t *testing.T) {
	good := func() Model {
		return Build(Input{Entrypoints: defaultEPs(), Settings: model.DefaultSettings(), DynamicDir: testDir, ACMEStorage: testACME,
			Resolvers: []model.Resolver{resolverOf(1, model.ChallengeHTTP, false)}})
	}
	if err := good().Validate(); err != nil {
		t.Fatalf("baseline is invalid: %v", err)
	}
	set := func(m *Model, f func(*ACME)) {
		r := m.Static.CertificatesResolvers["resolver-1"]
		f(&r.ACME)
		m.Static.CertificatesResolvers["resolver-1"] = r
	}
	cases := []struct {
		name    string
		mutate  func(*ACME)
		wantErr string
	}{
		{"no email", func(a *ACME) { a.Email = " " }, "no email"},
		{"relative storage", func(a *ACME) { a.Storage = "acme.json" }, "absolute"},
		{"no challenge", func(a *ACME) { a.HTTPChallenge = nil }, "exactly one challenge"},
		{"two challenges", func(a *ACME) { a.TLSChallenge = &struct{}{} }, "exactly one challenge"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := good()
			set(&m, tc.mutate)
			if err := m.Validate(); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("Validate() = %v, want an error containing %q", err, tc.wantErr)
			}
		})
	}
}
