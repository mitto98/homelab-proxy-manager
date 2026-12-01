package store

import (
	"context"
	"errors"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

func dnsResolver(name string) model.Resolver {
	r := resolver(name)
	r.Challenge = model.ChallengeDNS
	return r
}

func withProvider(t *testing.T, s *Store) {
	t.Helper()
	if err := setDNS(t, s, model.DNSConfig{Provider: "cloudflare", Env: map[string]string{"CF_DNS_API_TOKEN": "x"}}); err != nil {
		t.Fatal(err)
	}
}

// The dns challenge needs a provider in settings, whichever way a resolver is
// saved, and the refusal names the field the form shows it on.
func TestDNSResolverNeedsAProvider(t *testing.T) {
	s, ctx := openWithCipher(t), context.Background()
	var ve *model.ValidationError
	if _, err := s.CreateResolver(ctx, dnsResolver("d")); !errors.As(err, &ve) || ve.Field != "challenge" {
		t.Fatalf("create without a provider: %v", err)
	}
	plain, err := s.CreateResolver(ctx, resolver("p"))
	if err != nil {
		t.Fatal(err)
	}
	up := plain
	up.Challenge = model.ChallengeDNS
	if _, err := s.UpdateResolver(ctx, up); !errors.As(err, &ve) || ve.Field != "challenge" {
		t.Fatalf("update to dns without a provider: %v", err)
	}
	if got, _ := s.GetResolver(ctx, plain.ID); got.Challenge != model.ChallengeHTTP {
		t.Errorf("the refused update changed the resolver: %+v", got)
	}

	withProvider(t, s)
	created, err := s.CreateResolver(ctx, dnsResolver("d"))
	if err != nil || created.Challenge != model.ChallengeDNS {
		t.Fatalf("create with a provider: %+v, %v", created, err)
	}
	if _, err := s.UpdateResolver(ctx, up); err != nil {
		t.Errorf("update to dns with a provider: %v", err)
	}
}

// Taking the provider away would leave a resolver the static config cannot
// describe, which Traefik refuses to start on; changing it is fine.
func TestDNSProviderCannotBeRemovedWhileResolversUseIt(t *testing.T) {
	s, ctx := openWithCipher(t), context.Background()
	withProvider(t, s)
	r, err := s.CreateResolver(ctx, dnsResolver("d"))
	if err != nil {
		t.Fatal(err)
	}
	var ve *model.ValidationError
	if err := setDNS(t, s, model.DNSConfig{}); !errors.As(err, &ve) || ve.Field != "provider" {
		t.Fatalf("clearing the provider: %v", err)
	}
	if got, _ := s.GetDNS(ctx); got.Provider != "cloudflare" {
		t.Errorf("the refused change was applied: %+v", got)
	}
	if err := setDNS(t, s, model.DNSConfig{Provider: "hetzner", Env: map[string]string{"HETZNER_API_KEY": "k"}}); err != nil {
		t.Errorf("switching provider: %v", err)
	}
	if err := s.DeleteResolver(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if err := setDNS(t, s, model.DNSConfig{}); err != nil {
		t.Errorf("clearing the provider once no resolver uses dns: %v", err)
	}
}

func TestWildcardHostNeedsADNSResolver(t *testing.T) {
	s, ctx := openWithCipher(t), context.Background()
	withProvider(t, s)
	dns, _ := s.CreateResolver(ctx, dnsResolver("dns"))
	http, _ := s.CreateResolver(ctx, resolver("http"))

	with := func(id *int64, domains ...string) model.Host { h := host(domains...); h.ACMEResolverID = id; return h }
	for name, h := range map[string]model.Host{
		"no resolver":   with(nil, "*.example.com"),
		"http resolver": with(&http.ID, "*.example.com"),
		"among others":  with(&http.ID, "a.example.org", "*.example.com"),
	} {
		var ve *model.ValidationError
		if _, err := s.CreateHost(ctx, h); !errors.As(err, &ve) || ve.Field != "domains" {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Custom certificates do not count: the slice's rule is the DNS challenge.
	if hosts, _ := s.ListHosts(ctx); len(hosts) != 0 {
		t.Fatalf("a refused host was stored: %+v", hosts)
	}

	ok, err := s.CreateHost(ctx, with(&dns.ID, "*.example.com", "example.com"))
	if err != nil {
		t.Fatalf("wildcard on a dns resolver: %v", err)
	}
	// Ordinary hosts are fine on a dns resolver too.
	if _, err := s.CreateHost(ctx, with(&dns.ID, "plain.example.org")); err != nil {
		t.Errorf("plain host on a dns resolver: %v", err)
	}

	// The same rule holds on update, in both directions.
	var ve *model.ValidationError
	moved := ok
	moved.ACMEResolverID = &http.ID
	if _, err := s.UpdateHost(ctx, moved); !errors.As(err, &ve) {
		t.Errorf("moving a wildcard host to an http resolver: %v", err)
	}
	plain, _ := s.CreateHost(ctx, with(&http.ID, "later.example.net"))
	plain.Domains = []string{"*.example.net"}
	if _, err := s.UpdateHost(ctx, plain); !errors.As(err, &ve) {
		t.Errorf("adding a wildcard to a host on an http resolver: %v", err)
	}
	plain.ACMEResolverID = &dns.ID
	if _, err := s.UpdateHost(ctx, plain); err != nil {
		t.Errorf("adding a wildcard and moving to the dns resolver together: %v", err)
	}
}

// A resolver wildcard hosts use cannot leave the dns challenge (the rule
// deferred from stage 3), and it can once they are gone.
func TestResolverUsedByWildcardHostsKeepsItsChallenge(t *testing.T) {
	s, ctx := openWithCipher(t), context.Background()
	withProvider(t, s)
	dns, _ := s.CreateResolver(ctx, dnsResolver("dns"))
	other, _ := s.CreateResolver(ctx, dnsResolver("other"))
	h := host("plain.example.org")
	h.ACMEResolverID = &dns.ID
	s.CreateHost(ctx, h)

	// Non-wildcard hosts do not lock it.
	back := dns
	back.Challenge = model.ChallengeHTTP
	if _, err := s.UpdateResolver(ctx, back); err != nil {
		t.Fatalf("a resolver with only ordinary hosts: %v", err)
	}
	if _, err := s.UpdateResolver(ctx, dns); err != nil {
		t.Fatal(err)
	}

	w := host("*.example.com", "example.com")
	w.ACMEResolverID = &dns.ID
	wild, err := s.CreateHost(ctx, w)
	if err != nil {
		t.Fatal(err)
	}
	var locked *ResolverChallengeLockedError
	for _, c := range []string{model.ChallengeHTTP, model.ChallengeTLS} {
		back.Challenge = c
		if _, err := s.UpdateResolver(ctx, back); !errors.As(err, &locked) || !errors.Is(err, ErrConflict) {
			t.Fatalf("challenge %s: %v", c, err)
		}
		if len(locked.Domains) != 1 || locked.Domains[0] != "*.example.com" {
			t.Errorf("locked domains: %v", locked.Domains)
		}
	}
	if got, _ := s.GetResolver(ctx, dns.ID); got.Challenge != model.ChallengeDNS {
		t.Errorf("the refused update changed the challenge: %+v", got)
	}
	// Other fields stay editable, and a resolver without wildcard hosts is free.
	same := dns
	same.Email, same.UseStaging = "new@example.com", true
	if _, err := s.UpdateResolver(ctx, same); err != nil {
		t.Errorf("editing the email of a locked resolver: %v", err)
	}
	free := other
	free.Challenge = model.ChallengeHTTP
	if _, err := s.UpdateResolver(ctx, free); err != nil {
		t.Errorf("an unused dns resolver: %v", err)
	}

	// Moving the wildcard host away unlocks it.
	other.Challenge = model.ChallengeDNS
	other, _ = s.UpdateResolver(ctx, other)
	wild.ACMEResolverID = &other.ID
	if _, err := s.UpdateHost(ctx, wild); err != nil {
		t.Fatal(err)
	}
	back.Challenge = model.ChallengeHTTP
	if _, err := s.UpdateResolver(ctx, back); err != nil {
		t.Errorf("after the wildcard host moved: %v", err)
	}
}
