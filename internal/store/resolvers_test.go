package store

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

func resolver(name string) model.Resolver {
	return model.Resolver{Name: name, Email: "admin@example.com", Challenge: model.ChallengeHTTP}
}

func TestResolverRoundTrip(t *testing.T) {
	s, ctx := open(t), context.Background()
	if rs, err := s.ListResolvers(ctx); err != nil || rs == nil || len(rs) != 0 {
		t.Fatalf("empty store: %#v, %v (want an empty, non-nil list)", rs, err)
	}
	in := resolver("prod")
	in.Challenge, in.UseStaging = model.ChallengeTLS, true
	got, err := s.CreateResolver(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID == 0 || got.CreatedAt.IsZero() || got.UpdatedAt.IsZero() {
		t.Fatalf("id and timestamps must be set: %+v", got)
	}
	want := in
	want.ID, want.CreatedAt, want.UpdatedAt = got.ID, got.CreatedAt, got.UpdatedAt
	if !reflect.DeepEqual(got, want) {
		t.Errorf("stored resolver differs:\n got  %+v\n want %+v", got, want)
	}
	again, err := s.GetResolver(ctx, got.ID)
	if err != nil || !reflect.DeepEqual(again, got) {
		t.Fatalf("get: %+v, %v", again, err)
	}

	upd := got
	upd.Name, upd.Email, upd.Challenge, upd.UseStaging = "renamed", "new@example.com", model.ChallengeHTTP, false
	out, err := s.UpdateResolver(ctx, upd)
	if err != nil {
		t.Fatal(err)
	}
	if out.Name != "renamed" || out.Email != "new@example.com" || out.Challenge != "http" || out.UseStaging {
		t.Errorf("update not stored: %+v", out)
	}
	if _, err := s.UpdateResolver(ctx, model.Resolver{ID: 999, Name: "x", Email: "a@example.com", Challenge: "http"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("update of a missing resolver: got %v, want ErrNotFound", err)
	}
	if _, err := s.GetResolver(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Errorf("get of a missing resolver: got %v, want ErrNotFound", err)
	}
}

func TestListResolversOldestFirst(t *testing.T) {
	s, ctx := open(t), context.Background()
	for _, n := range []string{"b", "a", "c"} {
		if _, err := s.CreateResolver(ctx, resolver(n)); err != nil {
			t.Fatal(err)
		}
	}
	rs, err := s.ListResolvers(ctx)
	if err != nil || len(rs) != 3 || rs[0].Name != "b" || rs[1].Name != "a" || rs[2].Name != "c" {
		t.Fatalf("list: %+v, %v", rs, err)
	}
}

func TestResolverNameIsUniqueIgnoringCase(t *testing.T) {
	s, ctx := open(t), context.Background()
	first, err := s.CreateResolver(ctx, resolver("Prod"))
	if err != nil {
		t.Fatal(err)
	}
	var taken *ResolverNameTakenError
	if _, err := s.CreateResolver(ctx, resolver("prod")); !errors.As(err, &taken) || !errors.Is(err, ErrConflict) {
		t.Errorf("duplicate name on create: got %v", err)
	}
	second, err := s.CreateResolver(ctx, resolver("other"))
	if err != nil {
		t.Fatal(err)
	}
	second.Name = "PROD"
	if _, err := s.UpdateResolver(ctx, second); !errors.As(err, &taken) {
		t.Errorf("duplicate name on update: got %v", err)
	}
	// Keeping its own name is not a conflict.
	first.Email = "changed@example.com"
	if _, err := s.UpdateResolver(ctx, first); err != nil {
		t.Errorf("updating a resolver without renaming it: %v", err)
	}
}

// The migration's checks are the backstop behind model validation.
func TestResolverConstraints(t *testing.T) {
	s, ctx := open(t), context.Background()
	for name, r := range map[string]model.Resolver{
		"dns challenge":   {Name: "a", Email: "a@example.com", Challenge: "dns"},
		"empty challenge": {Name: "a", Email: "a@example.com", Challenge: ""},
		"empty name":      {Name: "", Email: "a@example.com", Challenge: "http"},
		"empty email":     {Name: "a", Email: "", Challenge: "http"},
	} {
		if _, err := s.CreateResolver(ctx, r); err == nil {
			t.Errorf("%s: the database accepted it", name)
		}
	}
}

func TestDeleteResolver(t *testing.T) {
	s, ctx := open(t), context.Background()
	r, _ := s.CreateResolver(ctx, resolver("a"))
	if err := s.DeleteResolver(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteResolver(ctx, r.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete: got %v, want ErrNotFound", err)
	}
}

// With the hosts column absent (today) nothing can use a resolver.
func TestHostsUsingResolverWithoutColumn(t *testing.T) {
	s, ctx := open(t), context.Background()
	r, _ := s.CreateResolver(ctx, resolver("a"))
	domains, err := (&Tx{q: s.db}).HostsUsingResolver(ctx, r.ID)
	if err != nil || len(domains) != 0 {
		t.Errorf("HostsUsingResolver = %v, %v, want none", domains, err)
	}
}

// Slice 3.2 adds hosts.acme_resolver_id. This test adds an equivalent column
// itself and checks that the 409 path works with the real query, so the
// protection is proven now and not only when that slice lands.
func TestDeleteResolverInUse(t *testing.T) {
	s, ctx := open(t), context.Background()
	if _, err := s.db.ExecContext(ctx,
		`ALTER TABLE hosts ADD COLUMN acme_resolver_id INTEGER REFERENCES acme_resolvers (id)`); err != nil {
		t.Fatal(err)
	}
	used, _ := s.CreateResolver(ctx, resolver("used"))
	free, _ := s.CreateResolver(ctx, resolver("free"))
	h1, _ := s.CreateHost(ctx, host("a.example.com", "alias.example.com"))
	h2, _ := s.CreateHost(ctx, host("b.example.com"))
	if _, err := s.CreateHost(ctx, host("c.example.com")); err != nil { // uses none
		t.Fatal(err)
	}
	for _, id := range []int64{h1.ID, h2.ID} {
		if _, err := s.db.ExecContext(ctx, `UPDATE hosts SET acme_resolver_id = ? WHERE id = ?`, used.ID, id); err != nil {
			t.Fatal(err)
		}
	}

	err := s.DeleteResolver(ctx, used.ID)
	var inUse *ResolverInUseError
	if !errors.As(err, &inUse) || !errors.Is(err, ErrConflict) {
		t.Fatalf("DeleteResolver of a used resolver: got %v", err)
	}
	if !reflect.DeepEqual(inUse.Domains, []string{"a.example.com", "b.example.com"}) {
		t.Errorf("domains = %v, want the first domain of each host in host order", inUse.Domains)
	}
	if _, err := s.GetResolver(ctx, used.ID); err != nil {
		t.Errorf("the used resolver must survive: %v", err)
	}
	if err := s.DeleteResolver(ctx, free.ID); err != nil {
		t.Errorf("an unused resolver must be deletable: %v", err)
	}
}

func TestSettingsACMEDefaults(t *testing.T) {
	s, ctx := open(t), context.Background()
	got, err := s.GetSettings(ctx)
	if err != nil || got.DefaultACMEEmail != "" || got.DefaultResolverID != nil {
		t.Fatalf("defaults: %+v, %v", got, err)
	}
	r, _ := s.CreateResolver(ctx, resolver("a"))
	got.DefaultACMEEmail, got.DefaultResolverID = "me@example.com", &r.ID
	if err := s.UpdateSettings(ctx, got); err != nil {
		t.Fatal(err)
	}
	back, _ := s.GetSettings(ctx)
	if back.DefaultACMEEmail != "me@example.com" || back.DefaultResolverID == nil || *back.DefaultResolverID != r.ID {
		t.Errorf("stored settings: %+v", back)
	}
	if back.HTTPPort != 80 || back.HTTPSPort != 443 || back.APIPort != 8899 {
		t.Errorf("ports changed: %+v", back)
	}

	bad := back
	missing := int64(999)
	bad.DefaultResolverID = &missing
	var ve *model.ValidationError
	if err := s.UpdateSettings(ctx, bad); !errors.As(err, &ve) || ve.Field != "defaultResolverId" {
		t.Errorf("a missing default resolver: got %v", err)
	}

	// Deleting the default resolver clears the default instead of failing.
	if err := s.DeleteResolver(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if after, _ := s.GetSettings(ctx); after.DefaultResolverID != nil || after.DefaultACMEEmail != "me@example.com" {
		t.Errorf("after deleting the default resolver: %+v", after)
	}
}
