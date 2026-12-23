package apply

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
	"github.com/mitto98/homelab-proxy-manager/internal/testcert"
	"github.com/mitto98/homelab-proxy-manager/internal/traefik"
)

// writeStaging writes an acme.json in which resolver holds one staging
// certificate for names.
func (e *env) writeStaging(t *testing.T, resolver string, names ...string) {
	t.Helper()
	c := testcert.NewCA(t, "(STAGING) Pseudo Plum E5").Issue(t, testcert.Options{}, names...)
	raw, err := json.Marshal(map[string]any{resolver: map[string]any{"Certificates": []any{map[string]any{
		"domain":      map[string]any{"main": names[0], "sans": names[1:]},
		"certificate": base64.StdEncoding.EncodeToString([]byte(c.CertPEM)),
		"key":         base64.StdEncoding.EncodeToString([]byte(c.KeyPEM)),
	}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.data, ACMEFile), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (e *env) issued(t *testing.T) int {
	t.Helper()
	status, certs := traefik.ReadIssuedCertificates(e.a.ACMEPath())
	if status != traefik.ACMEOK {
		t.Fatalf("acme.json is %s", status)
	}
	return len(certs)
}

// setupStaging stores a staging resolver (1), a production one (2) and a host
// for each entry of hosts, which maps a domain to its resolver.
func setupStaging(t *testing.T, hosts map[string]int64) (*env, map[string]model.Host) {
	t.Helper()
	e := setup(t)
	ctx := context.Background()
	out := map[string]model.Host{}
	e.applyResolver(t, func(tx *store.Tx) error {
		s := newResolver("staging")
		s.UseStaging = true
		if _, err := tx.CreateResolver(ctx, s); err != nil {
			return err
		}
		if _, err := tx.CreateResolver(ctx, newResolver("prod")); err != nil {
			return err
		}
		for domain, resolver := range hosts {
			h := newHost(domain)
			h.ACMEResolverID = &resolver
			var err error
			if out[domain], err = tx.CreateHost(ctx, h); err != nil {
				return err
			}
		}
		return nil
	})
	return e, out
}

func TestMovingAHostToProductionDropsItsStagingCertificate(t *testing.T) {
	ctx := context.Background()
	e, hosts := setupStaging(t, map[string]int64{"app.example.com": 1})
	e.writeStaging(t, "resolver-1", "app.example.com")
	// An unrelated change leaves the certificate of a staging host alone.
	before := e.ctrl.count()
	e.create(t, "other.example.com")
	if e.issued(t) != 1 || e.ctrl.count() != before {
		t.Fatalf("an unrelated change: %d certificates, %d restarts", e.issued(t), e.ctrl.count()-before)
	}

	static, err := os.Stat(e.staticPath())
	if err != nil {
		t.Fatal(err)
	}
	h, prod := hosts["app.example.com"], int64(2)
	h.ACMEResolverID = &prod
	res := e.applyResolver(t, func(tx *store.Tx) error { _, err := tx.UpdateHost(ctx, h); return err })
	if e.issued(t) != 0 {
		t.Error("the staging certificate is still in acme.json")
	}
	if !res.StagingDropped || !res.Restarted || res.StaticChanged || e.ctrl.count() != before+1 {
		t.Errorf("result %+v, %d restarts, want one restart for the dropped certificate", res, e.ctrl.count()-before)
	}
	// The systemd path unit only sees traefik.yml: it must have been replaced.
	if after, err := os.Stat(e.staticPath()); err != nil || os.SameFile(static, after) {
		t.Errorf("traefik.yml was not replaced (%v), so systemd would not restart Traefik", err)
	}
	// Traefik refuses an acme.json others can read.
	if fi, err := os.Stat(e.a.ACMEPath()); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("acme.json: %v, %v, want mode 0600", fi, err)
	}
	if res := e.applyResolver(t, nil); res.Restarted {
		t.Errorf("the next apply restarted Traefik again: %+v", res)
	}
}

func TestClearingTheStagingFlagDropsItsCertificates(t *testing.T) {
	ctx := context.Background()
	e, _ := setupStaging(t, map[string]int64{"app.example.com": 1})
	e.writeStaging(t, "resolver-1", "app.example.com")
	before := e.ctrl.count()
	res := e.applyResolver(t, func(tx *store.Tx) error {
		r := newResolver("staging")
		r.ID = 1
		_, err := tx.UpdateResolver(ctx, r)
		return err
	})
	if e.issued(t) != 0 || !res.StagingDropped || e.ctrl.count() != before+1 {
		t.Errorf("%d certificates left, result %+v, %d restarts", e.issued(t), res, e.ctrl.count()-before)
	}
}

// An installation that switched before the Panel handled it is repaired at start.
func TestStartDropsStaleStagingCertificates(t *testing.T) {
	e, _ := setupStaging(t, map[string]int64{"app.example.com": 2})
	e.writeStaging(t, "resolver-2", "app.example.com")
	before := e.ctrl.count()
	if err := e.a.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e.issued(t) != 0 || e.ctrl.count() != before+1 {
		t.Errorf("%d certificates left, %d restarts", e.issued(t), e.ctrl.count()-before)
	}
}

func TestWhichStagingCertificatesAreStale(t *testing.T) {
	one, two, custom := int64(1), int64(2), int64(7)
	resolvers := []model.Resolver{{ID: 1, UseStaging: true}, {ID: 2}}
	host := func(resolver *int64, domains ...string) model.Host {
		return model.Host{Enabled: true, ACMEResolverID: resolver, Domains: domains}
	}
	disabled := host(&two, "app.example.com")
	disabled.Enabled = false
	withCustom := host(nil, "app.example.com")
	withCustom.CustomCertificateID = &custom

	for name, tc := range map[string]struct {
		hosts    []model.Host
		resolver string
		names    []string
		want     bool
	}{
		"host still on staging":        {[]model.Host{host(&one, "app.example.com")}, "resolver-1", []string{"app.example.com"}, false},
		"host on production":           {[]model.Host{host(&two, "app.example.com")}, "resolver-1", []string{"app.example.com"}, true},
		"host with a custom one":       {[]model.Host{withCustom}, "resolver-1", []string{"app.example.com"}, true},
		"disabled host":                {[]model.Host{disabled}, "resolver-1", []string{"app.example.com"}, false},
		"host without HTTPS":           {[]model.Host{host(nil, "app.example.com")}, "resolver-1", []string{"app.example.com"}, false},
		"unrelated host":               {[]model.Host{host(&two, "x.example.org")}, "resolver-1", []string{"app.example.com"}, false},
		"deleted resolver, not loaded": {[]model.Host{host(&two, "app.example.com")}, "resolver-9", []string{"app.example.com"}, false},
		"unused wildcard covers it":    {[]model.Host{host(&two, "app.example.com")}, "resolver-1", []string{"*.example.com"}, true},
		"served before the wildcard":   {[]model.Host{host(&two, "*.example.com")}, "resolver-1", []string{"app.example.com"}, true},
		// Dropping it would only make Traefik issue it again, at every apply.
		"wildcard still wanted from staging": {[]model.Host{host(&one, "*.example.com"), host(&two, "app.example.com")}, "resolver-1", []string{"*.example.com"}, false},
		"one of two domains moved":           {[]model.Host{host(&one, "a.example.com"), host(&two, "b.example.com")}, "resolver-1", []string{"a.example.com", "b.example.com"}, true},
	} {
		if got := staleStaging(tc.hosts, resolvers)(tc.resolver, tc.names); got != tc.want {
			t.Errorf("%s: stale = %v, want %v", name, got, tc.want)
		}
	}
}

// A file the Panel does not understand is left as it is and fails nothing.
func TestUnreadableACMEFileIsLeftAlone(t *testing.T) {
	e, _ := setupStaging(t, map[string]int64{"app.example.com": 2})
	const half = `{"resolver-1": {"Certif`
	if err := os.WriteFile(e.a.ACMEPath(), []byte(half), 0o600); err != nil {
		t.Fatal(err)
	}
	if res := e.applyResolver(t, nil); res.Restarted {
		t.Errorf("restarted: %+v", res)
	}
	if got := e.read(t, e.a.ACMEPath()); got != half {
		t.Errorf("acme.json = %q", got)
	}
}
