package render

import (
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

func ptrInt(n int) *int { return &n }

// staticEntrypoints covers the kinds of listener: one with a bind address and
// no HTTP port, one with a bind address and an HTTP port, one on every
// interface without HTTP.
func staticEntrypoints() []model.Entrypoint {
	return []model.Entrypoint{
		{ID: 1, Name: "external", BindIP: "192.168.1.5", HTTPSPort: 8443, PublicHTTPSPort: 443},
		{ID: 2, Name: "lan", BindIP: "10.0.0.1", HTTPPort: ptrInt(8080), HTTPSPort: 8444},
		{ID: 3, Name: "all", HTTPSPort: 9443},
	}
}

func TestStaticGoldenEntrypoints(t *testing.T) {
	m := Build(Input{Settings: model.DefaultSettings(), Entrypoints: staticEntrypoints(), DynamicDir: testDir})
	if err := m.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	b, err := m.StaticYAML()
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "static-extra-entrypoints", b)
	// The golden file could be updated by mistake; these cannot.
	for name, want := range map[string]string{
		"ep-1-websecure": "192.168.1.5:8443",
		"ep-2-web":       "10.0.0.1:8080",
		"ep-2-websecure": "10.0.0.1:8444",
		"ep-3-websecure": ":9443",
	} {
		if got := m.Static.EntryPoints[name].Address; got != want {
			t.Errorf("%s address = %q, want %q", name, got, want)
		}
	}
	if _, ok := m.Static.EntryPoints["ep-1-web"]; ok {
		t.Error("ep-1 has no HTTP port, so it must not get a web entrypoint")
	}
}

// on sets which entrypoints a host is served on.
func on(h model.Host, ids ...int64) model.Host {
	h.EntrypointIDs = ids
	return h
}

func TestDynamicEntrypointsGolden(t *testing.T) {
	cases := []struct {
		name        string
		entrypoints []model.Entrypoint
		hosts       []model.Host
	}{
		{"extra-entrypoints", []model.Entrypoint{
			defaultEP(),
			// HTTPS only, the router NATs 443 to 8443.
			{ID: 2, Name: "external", BindIP: "192.168.1.5", HTTPSPort: 8443, PublicHTTPSPort: 443},
			{ID: 3, Name: "internal", BindIP: "10.0.0.1", HTTPPort: ptrInt(8080), HTTPSPort: 8443},
		}, []model.Host{
			on(withTLS(proxy(1, true, "192.168.1.10", 8080, "app.example.com"), 1, true, false, false), 1, 2),
			on(proxy(2, true, "10.0.0.5", 8000, "only3.example.com"), 3),
		}},
		// The shared redirect middleware: no port when the public port is 443,
		// the port otherwise (0 means the HTTPS port).
		{"extra-redirect-ports", []model.Entrypoint{
			{ID: 4, Name: "edge", HTTPPort: ptrInt(8081), HTTPSPort: 8444, PublicHTTPSPort: 443},
			{ID: 5, Name: "nat", HTTPPort: ptrInt(8082), HTTPSPort: 9443},
		}, []model.Host{
			on(withTLS(proxy(3, true, "192.168.1.10", 8080, "nat.example.com"), 1, true, false, false), 4, 5),
		}},
		{"extra-redirect", []model.Entrypoint{
			defaultEP(),
			{ID: 2, Name: "external", BindIP: "192.168.1.5", HTTPSPort: 8443, PublicHTTPSPort: 443},
			{ID: 3, Name: "internal", BindIP: "10.0.0.1", HTTPPort: ptrInt(8080), HTTPSPort: 8443},
		}, []model.Host{
			on(withTLS(redirect(7, true, "https://new.example/landing", true, true, "old.example"), 1, true, false, false), 1, 2),
			on(redirect(8, true, "http://plain.example/", false, false, "r.example.com"), 3),
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := Build(Input{Settings: model.DefaultSettings(), Hosts: tc.hosts, Entrypoints: tc.entrypoints,
				Resolvers: tlsResolvers(), DynamicDir: testDir, ACMEStorage: testACME})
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

func TestValidateEntrypoints(t *testing.T) {
	ep := func(id int64, bind string, http *int, https int) model.Entrypoint {
		return model.Entrypoint{ID: id, Name: "ep", BindIP: bind, HTTPPort: http, HTTPSPort: https}
	}
	cases := []struct {
		name    string
		eps     []model.Entrypoint
		ids     []int64 // entrypoints the host is on
		wantErr bool
	}{
		{"host names an entrypoint that does not exist", []model.Entrypoint{ep(1, "10.0.0.1", nil, 8443)}, []int64{9}, true},
		{"two on every interface, same port", []model.Entrypoint{ep(1, "", nil, 8443), ep(2, "", nil, 8443)}, nil, true},
		{"every interface against an explicit IP, same port", []model.Entrypoint{ep(1, "", nil, 8443), ep(2, "10.0.0.1", nil, 8443)}, nil, true},
		{"reuses the default entrypoint's HTTPS port 443", []model.Entrypoint{defaultEP(), ep(2, "", nil, 443)}, nil, true},
		{"reuses the default entrypoint's HTTP port 80", []model.Entrypoint{defaultEP(), ep(2, "192.168.1.5", ptrInt(80), 8443)}, nil, true},
		{"443 is free once the default entrypoint is gone", []model.Entrypoint{ep(2, "", ptrInt(80), 443)}, nil, false},
		{"reuses the API port", []model.Entrypoint{ep(1, "", nil, 8899)}, nil, true},
		{"same port, different explicit IPs", []model.Entrypoint{ep(1, "192.168.1.5", nil, 8443), ep(2, "10.0.0.1", nil, 8443)}, nil, false},
		{"same port on the API's IP is still a clash", []model.Entrypoint{ep(1, "127.0.0.1", nil, 8899)}, nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ids := tc.ids
			if ids == nil {
				for _, e := range tc.eps {
					ids = append(ids, e.ID)
				}
			}
			h := on(proxy(1, true, "10.0.0.5", 8000, "a.example.com"), ids...)
			m := Build(Input{Settings: model.DefaultSettings(), Hosts: []model.Host{h}, Entrypoints: tc.eps, DynamicDir: testDir})
			if err := m.Validate(); (err != nil) != tc.wantErr {
				t.Errorf("Validate() = %v, want error %v", err, tc.wantErr)
			}
		})
	}
}

// A host is served only where its entrypoints say: nothing is assumed for one
// with none, and an empty table gives Traefik no web listener.
func TestNoEntrypointIsAssumed(t *testing.T) {
	m := Build(Input{Settings: model.DefaultSettings(), DynamicDir: testDir,
		Hosts: []model.Host{on(proxy(1, true, "10.0.0.5", 8000, "a.example.com"))}})
	if err := m.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if len(m.Dynamic.HTTP.Routers) != 0 {
		t.Errorf("a host on no entrypoint got routers: %v", m.Dynamic.HTTP.Routers)
	}
	if len(m.Static.EntryPoints) != 1 || m.Static.EntryPoints[EntryPointAPI].Address == "" {
		t.Errorf("entrypoints = %v, want the API's only", m.Static.EntryPoints)
	}
}

func TestHTTPChallengeEntrypoint(t *testing.T) {
	cases := []struct {
		name string
		eps  []model.Entrypoint
		want string // "" means Validate must fail
	}{
		{"the default row", defaultEPs(), "ep-1-web"},
		{"port 80 wins over an older HTTP entrypoint", []model.Entrypoint{
			{ID: 2, Name: "lan", HTTPPort: ptrInt(8080), HTTPSPort: 8443},
			{ID: 5, Name: "edge", HTTPPort: ptrInt(80), HTTPSPort: 443},
		}, "ep-5-web"},
		{"else the first with an HTTP port", []model.Entrypoint{
			{ID: 2, Name: "tls", HTTPSPort: 8443},
			{ID: 3, Name: "nat", HTTPPort: ptrInt(8081), HTTPSPort: 8444},
			{ID: 4, Name: "nat2", HTTPPort: ptrInt(8082), HTTPSPort: 8445},
		}, "ep-3-web"},
		{"no HTTP port anywhere", []model.Entrypoint{{ID: 2, Name: "tls", HTTPSPort: 8443}}, ""},
		{"no entrypoint at all", nil, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := Build(Input{Settings: model.DefaultSettings(), Entrypoints: tc.eps, DynamicDir: testDir,
				ACMEStorage: testACME, Resolvers: []model.Resolver{resolverOf(1, model.ChallengeHTTP, false)}})
			err := m.Validate()
			if tc.want == "" {
				if err == nil {
					t.Error("Validate accepted an HTTP challenge with no HTTP entrypoint")
				}
				return
			}
			if err != nil {
				t.Fatalf("Validate: %v", err)
			}
			if got := m.Static.CertificatesResolvers[ResolverName(1)].ACME.HTTPChallenge.EntryPoint; got != tc.want {
				t.Errorf("httpChallenge.entryPoint = %q, want %q", got, tc.want)
			}
		})
	}
}
