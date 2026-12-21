package api

import (
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/traefik"
)

// A host with an ACME resolver is expected on both routers and waits for a
// certificate: warning until /api/certificates lists one covering its domains.
func TestHostWithResolverNeedsACertificate(t *testing.T) {
	e := newStatusEnv(t)
	r, err := e.st.CreateResolver(t.Context(), model.Resolver{Name: "r", Email: "a@example.com", Challenge: model.ChallengeHTTP})
	if err != nil {
		t.Fatal(err)
	}
	h, err := e.st.CreateHost(t.Context(), model.Host{Kind: model.KindProxy, Enabled: true, Domains: []string{"tls.test"},
		UpstreamScheme: "http", UpstreamHost: "10.0.0.1", UpstreamPort: 80, EntrypointIDs: []int64{1}, ACMEResolverID: &r.ID})
	if err != nil {
		t.Fatal(err)
	}
	e.fake.set(func(f *fakeTraefik) {
		f.routers = []traefik.Router{routerNamed(h.ID, "http", "enabled"), routerNamed(h.ID, "https", "enabled")}
	})
	if got := e.hostStatus(t, h.ID); got.State != Warning || got.Message != traefik.MsgCertificatePending {
		t.Errorf("no certificate yet: %+v", got)
	}
	e.fake.set(func(f *fakeTraefik) { f.certs = []traefik.Certificate{{Name: "c", SANs: []string{"tls.test"}}} })
	if got := e.hostStatus(t, h.ID); got.State != Active || got.Message != "" {
		t.Errorf("certificate loaded: %+v", got)
	}
	// The https router missing after the window is a failure.
	e.fake.set(func(f *fakeTraefik) { f.routers = f.routers[:1] })
	if got := e.hostStatus(t, h.ID); got.State != Failed || got.Message != traefik.MsgRouterNotLoaded {
		t.Errorf("https router missing: %+v", got)
	}
}
