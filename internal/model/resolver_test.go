package model

import (
	"errors"
	"strings"
	"testing"
)

func goodResolver() Resolver {
	return Resolver{Name: "letsencrypt", Email: "admin@example.com", Challenge: ChallengeHTTP}
}

func TestResolverValidate(t *testing.T) {
	r := goodResolver()
	if err := r.Validate(); err != nil {
		t.Fatalf("baseline is invalid: %v", err)
	}
	tls := goodResolver()
	tls.Challenge = ChallengeTLS
	if err := tls.Validate(); err != nil {
		t.Errorf("tls challenge rejected: %v", err)
	}
	dns := goodResolver()
	dns.Challenge = ChallengeDNS
	if err := dns.Validate(); err != nil {
		t.Errorf("dns challenge rejected (the store checks the provider): %v", err)
	}

	cases := []struct {
		name      string
		mutate    func(*Resolver)
		wantField string
		wantMsg   string
	}{
		{"empty name", func(r *Resolver) { r.Name = "" }, "name", "required"},
		{"long name", func(r *Resolver) { r.Name = strings.Repeat("a", 65) }, "name", "at most 64"},
		{"empty email", func(r *Resolver) { r.Email = "" }, "email", "required"},
		{"no at sign", func(r *Resolver) { r.Email = "admin.example.com" }, "email", "not a valid"},
		{"display name form", func(r *Resolver) { r.Email = "Admin <admin@example.com>" }, "email", "not a valid"},
		{"two addresses", func(r *Resolver) { r.Email = "a@example.com, b@example.com" }, "email", "not a valid"},
		{"long email", func(r *Resolver) { r.Email = strings.Repeat("a", 250) + "@example.com" }, "email", "at most 254"},
		{"unknown challenge", func(r *Resolver) { r.Challenge = "ftp" }, "challenge", "must be"},
		{"empty challenge", func(r *Resolver) { r.Challenge = "" }, "challenge", "must be"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := goodResolver()
			tc.mutate(&r)
			err := r.Validate()
			var ve *ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("Validate() = %v, want a *ValidationError", err)
			}
			if ve.Field != tc.wantField || !strings.Contains(ve.Message, tc.wantMsg) {
				t.Errorf("got field %q message %q, want field %q containing %q", ve.Field, ve.Message, tc.wantField, tc.wantMsg)
			}
		})
	}
}

func TestResolverNormalize(t *testing.T) {
	r := Resolver{Name: "  prod ", Email: " a@example.com ", Challenge: " TLS "}
	r.Normalize()
	if r.Name != "prod" || r.Email != "a@example.com" || r.Challenge != ChallengeTLS {
		t.Errorf("Normalize() = %+v", r)
	}
	if err := r.Validate(); err != nil {
		t.Errorf("a normalized resolver should be valid: %v", err)
	}
}

func TestSettingsValidateACME(t *testing.T) {
	ok := Settings{DefaultACMEEmail: ""}
	if err := ok.ValidateACME(); err != nil {
		t.Errorf("an empty default email must be valid: %v", err)
	}
	ok.DefaultACMEEmail = "admin@example.com"
	if err := ok.ValidateACME(); err != nil {
		t.Errorf("valid default email rejected: %v", err)
	}
	bad := Settings{DefaultACMEEmail: "nope"}
	var ve *ValidationError
	if err := bad.ValidateACME(); !errors.As(err, &ve) || ve.Field != "defaultAcmeEmail" {
		t.Errorf("ValidateACME() = %v, want a defaultAcmeEmail validation error", err)
	}
	s := Settings{DefaultACMEEmail: "  a@example.com "}
	s.Normalize()
	if s.DefaultACMEEmail != "a@example.com" {
		t.Errorf("Normalize() left %q", s.DefaultACMEEmail)
	}
}
