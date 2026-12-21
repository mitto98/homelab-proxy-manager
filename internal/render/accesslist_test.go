package render

import (
	"strings"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

func withList(h model.Host, id int64) model.Host { h.AccessListID = &id; return h }

func accessLists() []model.AccessList {
	user := func(n string) model.AccessListUser {
		return model.AccessListUser{Username: n, PasswordHash: "$2a$10$abcdefghijklmnopqrstuuABCDEFGHIJKLMNOPQRSTUVWXYZ01234"}
	}
	return []model.AccessList{
		{ID: 1, Name: "rules", Rules: []string{"192.168.0.0/16", "2001:db8::/32"}},
		{ID: 2, Name: "users", Users: []model.AccessListUser{user("alice"), user("bob")}},
		{ID: 3, Name: "both", Rules: []string{"10.0.0.0/8"}, Users: []model.AccessListUser{user("carol")}},
		{ID: 4, Name: "empty"},
	}
}

func TestDynamicAccessListGolden(t *testing.T) {
	app := func(id int64) model.Host { return proxy(id, true, "192.168.1.10", 8080, "app.example.com") }
	cases := []struct {
		name  string
		hosts []model.Host
	}{
		{"access-rules-only", []model.Host{withList(app(1), 1)}},
		{"access-users-only", []model.Host{withList(app(1), 2)}},
		{"access-both", []model.Host{withList(app(1), 3)}},
		// An empty list restricts nothing and renders no middleware at all.
		{"access-empty", []model.Host{withList(app(1), 4)}},
		// HTTPS: access middlewares first, then HSTS; the plain-HTTP router that
		// redirects carries only the redirect (no password over plain HTTP).
		{"access-https-force-hsts", []model.Host{withList(withTLS(app(1), 1, true, true, false), 3)}},
		// Without force HTTPS both routers are protected.
		{"access-https-no-force", []model.Host{withList(withTLS(app(1), 1, false, false, false), 3)}},
		// One list shared by two hosts renders its middlewares once; a host
		// without a list and a disabled host with one render nothing extra.
		{"access-shared", []model.Host{
			withList(app(1), 3),
			withList(proxy(2, true, "10.0.0.2", 80, "b.example.com"), 3),
			proxy(3, true, "10.0.0.3", 80, "c.example.com"),
			withList(proxy(4, false, "10.0.0.4", 80, "d.example.com"), 1),
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := Build(Input{Entrypoints: defaultEPs(), Settings: model.DefaultSettings(), Hosts: tc.hosts, Resolvers: tlsResolvers(),
				AccessLists: accessLists(), DynamicDir: testDir, ACMEStorage: testACME})
			if err := m.Validate(); err != nil {
				t.Fatal(err)
			}
			b, err := m.DynamicYAML()
			if err != nil {
				t.Fatal(err)
			}
			golden(t, "dynamic-"+tc.name, b)
		})
	}
}

// A host naming a list that is not in the input would load unrestricted, which
// must never be written.
func TestMissingAccessListIsRefused(t *testing.T) {
	h := withList(proxy(1, true, "10.0.0.1", 80, "a.example.com"), 9)
	m := Build(Input{Entrypoints: defaultEPs(), Settings: model.DefaultSettings(), Hosts: []model.Host{h}, DynamicDir: testDir})
	if err := m.Validate(); err == nil || !strings.Contains(err.Error(), "access list 9") {
		t.Fatalf("Validate() = %v, want an error naming access list 9", err)
	}
}
