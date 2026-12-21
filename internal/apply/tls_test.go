package apply

import (
	"context"
	"strings"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
)

// Host changes never restart Traefik, including the HTTPS options: the
// resolver lives in traefik.yml, the host only refers to it from panel.yml.
func TestHostTLSChangesDoNotRestartTraefik(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	var r model.Resolver
	e.applyResolver(t, func(tx *store.Tx) (err error) {
		r, err = tx.CreateResolver(ctx, newResolver("prod"))
		return err
	})
	static := e.read(t, e.staticPath())
	base := e.ctrl.count()

	var h model.Host
	res := e.applyResolver(t, func(tx *store.Tx) (err error) {
		h, err = tx.CreateHost(ctx, model.Host{Kind: model.KindProxy, Enabled: true, Domains: []string{"a.example.com"},
			UpstreamScheme: "http", UpstreamHost: "10.0.0.1", UpstreamPort: 80, EntrypointIDs: []int64{1},
			ACMEResolverID: &r.ID, ForceHTTPS: true, HSTSEnabled: true, HSTSIncludeSubdomains: true})
		return err
	})
	if res.Restarted || !res.DynamicChanged || res.StaticChanged || e.ctrl.count() != base {
		t.Fatalf("creating a host with TLS options: %+v, restarts %d -> %d", res, base, e.ctrl.count())
	}
	dyn := e.read(t, e.dynamicPath())
	for _, want := range []string{"host-1-ep-1-https:", "certResolver: resolver-1", "ep-1-redirect-https:", "host-1-hsts:", "stsIncludeSubdomains: true"} {
		if !strings.Contains(dyn, want) {
			t.Errorf("panel.yml lacks %q:\n%s", want, dyn)
		}
	}

	h.ForceHTTPS, h.HSTSEnabled, h.HSTSIncludeSubdomains = false, false, false
	res = e.applyResolver(t, func(tx *store.Tx) error { _, err := tx.UpdateHost(ctx, h); return err })
	if res.Restarted || e.ctrl.count() != base {
		t.Errorf("changing the HTTPS options restarted Traefik: %+v", res)
	}
	h.ACMEResolverID = nil
	res = e.applyResolver(t, func(tx *store.Tx) error { _, err := tx.UpdateHost(ctx, h); return err })
	if res.Restarted || e.ctrl.count() != base || e.read(t, e.staticPath()) != static {
		t.Errorf("removing the certificate changed the static config: %+v", res)
	}
	if strings.Contains(e.read(t, e.dynamicPath()), "host-1-ep-1-https") {
		t.Error("the https router is still rendered after the certificate was removed")
	}
}

// The renderer's own check is the backstop for a host that names a resolver
// that is not stored (the store refuses it too, so this is called directly).
func TestHostWithMissingResolverRollsBack(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.create(t, "a.example.com")
	before := e.read(t, e.dynamicPath())
	missing := int64(77)
	_, err := e.a.Apply(ctx, func(tx *store.Tx) error {
		_, err := tx.CreateHost(ctx, model.Host{Kind: model.KindProxy, Enabled: true, Domains: []string{"b.example.com"},
			UpstreamScheme: "http", UpstreamHost: "10.0.0.1", UpstreamPort: 80, EntrypointIDs: []int64{1}, ACMEResolverID: &missing})
		return err
	})
	if err == nil {
		t.Fatal("a host with a missing resolver was stored")
	}
	if e.read(t, e.dynamicPath()) != before {
		t.Error("panel.yml changed although the apply failed")
	}
}
