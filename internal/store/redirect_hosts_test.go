package store

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

func redirectHost(target string, domains ...string) model.Host {
	return model.Host{
		Kind: model.KindRedirect, Enabled: true, Domains: domains,
		RedirectTarget: target, RedirectStatusCode: model.RedirectPermanent, RedirectPreservePath: true,
		// Entrypoint 1 is the "default" row migration 0014 seeds.
		EntrypointIDs: []int64{1},
	}
}

func TestRedirectionHostRoundTrip(t *testing.T) {
	s, ctx := open(t), context.Background()
	in := redirectHost("https://new.example:8443/base/", "b.old.example", "a.old.example")
	in.RedirectStatusCode, in.RedirectPreservePath, in.Enabled = model.RedirectTemporary, false, false

	got, err := s.CreateHost(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	want := in
	want.ID, want.CreatedAt, want.UpdatedAt = got.ID, got.CreatedAt, got.UpdatedAt
	if !reflect.DeepEqual(got, want) {
		t.Errorf("stored host differs:\n got  %+v\n want %+v", got, want)
	}
	if got.UpstreamHost != "" || got.UpstreamPort != 0 || got.UpstreamScheme != "" {
		t.Errorf("a Redirection Host has no upstream: %+v", got)
	}

	// Update keeps the kind and replaces every redirect field.
	upd := got
	upd.RedirectTarget, upd.RedirectStatusCode, upd.RedirectPreservePath = "http://other.example", model.RedirectPermanent, true
	upd.Domains = []string{"c.old.example"}
	after, err := s.UpdateHost(ctx, upd)
	if err != nil {
		t.Fatal(err)
	}
	if after.RedirectTarget != "http://other.example" || after.RedirectStatusCode != 301 || !after.RedirectPreservePath ||
		!reflect.DeepEqual(after.Domains, []string{"c.old.example"}) {
		t.Errorf("update did not apply: %+v", after)
	}
}

// A Proxy Host reads back without redirect fields, whatever the columns hold.
func TestProxyHostHasNoRedirectFields(t *testing.T) {
	s, ctx := open(t), context.Background()
	got, err := s.CreateHost(ctx, host("p.example.com"))
	if err != nil {
		t.Fatal(err)
	}
	if got.RedirectTarget != "" || got.RedirectStatusCode != 0 || got.RedirectPreservePath {
		t.Errorf("proxy host carries redirect fields: %+v", got)
	}
}

// The unique constraint spans both kinds: a domain is proxied or redirected, never both.
func TestDomainsAreUniqueAcrossKinds(t *testing.T) {
	s, ctx := open(t), context.Background()
	if _, err := s.CreateHost(ctx, host("shared.example.com")); err != nil {
		t.Fatal(err)
	}
	_, err := s.CreateHost(ctx, redirectHost("https://new.example", "other.example.com", "shared.example.com"))
	var taken *DomainTakenError
	if !errors.As(err, &taken) || taken.Domain != "shared.example.com" || !errors.Is(err, ErrConflict) {
		t.Fatalf("redirect over a proxy domain: %v", err)
	}
	r, err := s.CreateHost(ctx, redirectHost("https://new.example", "r.example.com"))
	if err != nil {
		t.Fatal(err)
	}
	// The other way round, and case-insensitively.
	if _, err := s.CreateHost(ctx, host("R.example.com")); !errors.As(err, &taken) {
		t.Fatalf("proxy over a redirect domain: %v", err)
	}
	// Moving a Redirection Host's domain onto a Proxy Host's is refused too.
	upd := r
	upd.Domains = []string{"shared.example.com"}
	if _, err := s.UpdateHost(ctx, upd); !errors.As(err, &taken) {
		t.Fatalf("update onto a proxy domain: %v", err)
	}
}

// An update never changes a host's kind: the id of a Proxy Host is unknown to a
// Redirection Host update and the other way round.
func TestUpdateRequiresTheSameKind(t *testing.T) {
	s, ctx := open(t), context.Background()
	p, err := s.CreateHost(ctx, host("p.example.com"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.CreateHost(ctx, redirectHost("https://new.example", "r.example.com"))
	if err != nil {
		t.Fatal(err)
	}
	asRedirect := redirectHost("https://new.example", "p.example.com")
	asRedirect.ID = p.ID
	if _, err := s.UpdateHost(ctx, asRedirect); !errors.Is(err, ErrNotFound) {
		t.Errorf("redirect update on a proxy id: %v", err)
	}
	asProxy := host("r.example.com")
	asProxy.ID = r.ID
	if _, err := s.UpdateHost(ctx, asProxy); !errors.Is(err, ErrNotFound) {
		t.Errorf("proxy update on a redirect id: %v", err)
	}
}

func TestRedirectLoopsAreRefused(t *testing.T) {
	s, ctx := open(t), context.Background()
	_, err := s.CreateHost(ctx, redirectHost("https://b.example", "a.example"))
	if err != nil {
		t.Fatal(err)
	}
	// B -> A closes the loop A -> B -> A.
	_, err = s.CreateHost(ctx, redirectHost("https://a.example/x", "b.example"))
	var ve *model.ValidationError
	if !errors.As(err, &ve) || ve.Field != "redirectTarget" {
		t.Fatalf("direct loop: %v", err)
	}
	// A three-host loop: A -> B (stored), B -> C, C -> A.
	b, err := s.CreateHost(ctx, redirectHost("https://c.example", "b.example"))
	if err != nil {
		t.Fatalf("a chain is fine: %v", err)
	}
	if _, err := s.CreateHost(ctx, redirectHost("https://a.example", "c.example")); !errors.As(err, &ve) || ve.Field != "redirectTarget" {
		t.Fatalf("three-host loop: %v", err)
	}
	// A chain that ends outside is fine, and so is a target at a Proxy Host.
	if _, err := s.CreateHost(ctx, host("proxied.example")); err != nil {
		t.Fatal(err)
	}
	c, err := s.CreateHost(ctx, redirectHost("https://proxied.example", "c.example"))
	if err != nil {
		t.Fatalf("redirect to a proxied domain: %v", err)
	}
	// Chain: A -> B -> C -> proxied. Editing C to point back at A or B closes a loop.
	for _, target := range []string{"https://a.example", "https://b.example"} {
		upd := c
		upd.RedirectTarget = target
		if _, err := s.UpdateHost(ctx, upd); !errors.As(err, &ve) || ve.Field != "redirectTarget" {
			t.Errorf("editing C to point at %s: %v", target, err)
		}
	}
	// Editing a host without changing its target never trips over itself.
	upd := b
	upd.Enabled = false
	if _, err := s.UpdateHost(ctx, upd); err != nil {
		t.Fatalf("a harmless edit of B: %v", err)
	}
}

func TestSchemaRejectsOtherStatusCodes(t *testing.T) {
	s, ctx := open(t), context.Background()
	h, err := s.CreateHost(ctx, redirectHost("https://new.example", "r.example.com"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE hosts SET redirect_status_code = 307 WHERE id = ?`, h.ID); err == nil {
		t.Error("the database accepted status 307")
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE hosts SET redirect_target = '' WHERE id = ?`, h.ID); err == nil {
		t.Error("the database accepted an empty target")
	}
}
