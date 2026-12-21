package render

import (
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

func ptrInt(n int) *int { return &n }

// staticEntrypoints covers both kinds of listener: one with a bind address and
// an HTTP port, one on every interface without HTTP, one on a different IP.
func staticEntrypoints() []model.Entrypoint {
	return []model.Entrypoint{
		{ID: 1, Name: "external", BindIP: "192.168.1.5", HTTPSPort: 8443, PublicHTTPSPort: 443},
		{ID: 2, Name: "lan", BindIP: "10.0.0.1", HTTPPort: ptrInt(8080), HTTPSPort: 8444},
		{ID: 3, Name: "all", HTTPSPort: 9443},
	}
}

func TestStaticGoldenExtraEntrypoints(t *testing.T) {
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
func on(h model.Host, def bool, ids ...int64) model.Host {
	h.DefaultEntrypoint, h.EntrypointIDs = def, ids
	return h
}

func TestDynamicEntrypointsGolden(t *testing.T) {
	cases := []struct {
		name        string
		entrypoints []model.Entrypoint
		hosts       []model.Host
	}{
		{"extra-entrypoints", []model.Entrypoint{
			// HTTPS only, the router NATs 443 to 8443.
			{ID: 2, Name: "external", BindIP: "192.168.1.5", HTTPSPort: 8443, PublicHTTPSPort: 443},
			{ID: 3, Name: "internal", BindIP: "10.0.0.1", HTTPPort: ptrInt(8080), HTTPSPort: 8443},
		}, []model.Host{
			on(withTLS(proxy(1, true, "192.168.1.10", 8080, "app.example.com"), 1, true, false, false), true, 2),
			on(proxy(2, true, "10.0.0.5", 8000, "only3.example.com"), false, 3),
		}},
		// The shared redirect middleware: no port when the public port is 443,
		// the port otherwise (0 means the HTTPS port).
		{"extra-redirect-ports", []model.Entrypoint{
			{ID: 4, Name: "edge", HTTPPort: ptrInt(8081), HTTPSPort: 8444, PublicHTTPSPort: 443},
			{ID: 5, Name: "nat", HTTPPort: ptrInt(8082), HTTPSPort: 9443},
		}, []model.Host{
			on(withTLS(proxy(3, true, "192.168.1.10", 8080, "nat.example.com"), 1, true, false, false), false, 4, 5),
		}},
		{"extra-redirect", []model.Entrypoint{
			{ID: 2, Name: "external", BindIP: "192.168.1.5", HTTPSPort: 8443, PublicHTTPSPort: 443},
			{ID: 3, Name: "internal", BindIP: "10.0.0.1", HTTPPort: ptrInt(8080), HTTPSPort: 8443},
		}, []model.Host{
			on(withTLS(redirect(7, true, "https://new.example/landing", true, true, "old.example"), 1, true, false, false), true, 2),
			on(redirect(8, true, "http://plain.example/", false, false, "r.example.com"), false, 3),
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
		{"reuses the default HTTPS port 443", []model.Entrypoint{ep(1, "", nil, 443)}, nil, true},
		{"reuses the default HTTP port 80", []model.Entrypoint{ep(1, "192.168.1.5", ptrInt(80), 8443)}, nil, true},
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
			h := on(proxy(1, true, "10.0.0.5", 8000, "a.example.com"), false, ids...)
			m := Build(Input{Settings: model.DefaultSettings(), Hosts: []model.Host{h}, Entrypoints: tc.eps, DynamicDir: testDir})
			if err := m.Validate(); (err != nil) != tc.wantErr {
				t.Errorf("Validate() = %v, want error %v", err, tc.wantErr)
			}
		})
	}
}
