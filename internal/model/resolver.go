package model

import (
	"net/mail"
	"strings"
	"time"
)

// ACME challenge methods. The DNS challenge needs a DNS provider in settings
// (docs/architecture.md 7.6); the store checks that, because the model has no
// database to ask.
const (
	ChallengeHTTP = "http"
	ChallengeTLS  = "tls"
	ChallengeDNS  = "dns"
)

// Limits shared with the migration's CHECK constraints.
const (
	maxResolverName = 64
	maxEmail        = 254
)

// Resolver is an ACME Resolver: a contact email and a challenge method for
// obtaining Let's Encrypt certificates automatically.
type Resolver struct {
	ID        int64
	Name      string
	Email     string
	Challenge string
	// UseStaging points the resolver at Let's Encrypt's staging CA, whose
	// certificates are not trusted but whose rate limits are generous.
	UseStaging bool
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// Normalize trims surrounding space and lower-cases the challenge.
func (r *Resolver) Normalize() {
	r.Name = strings.TrimSpace(r.Name)
	r.Email = strings.TrimSpace(r.Email)
	r.Challenge = strings.ToLower(strings.TrimSpace(r.Challenge))
}

// Validate checks a normalized resolver and returns a *ValidationError for the
// first problem found. Uniqueness of the name is the store's business.
func (r *Resolver) Validate() error {
	if r.Name == "" {
		return invalid("name", "a name is required")
	}
	if len(r.Name) > maxResolverName {
		return invalid("name", "the name must be at most %d characters", maxResolverName)
	}
	if err := ValidateEmail("email", r.Email); err != nil {
		return err
	}
	switch r.Challenge {
	case ChallengeHTTP, ChallengeTLS, ChallengeDNS:
	default:
		return invalid("challenge", "challenge must be %q, %q or %q", ChallengeHTTP, ChallengeTLS, ChallengeDNS)
	}
	return nil
}

// ValidateEmail accepts a bare address such as "admin@example.com". The display
// name form ("Admin <admin@example.com>") parses with net/mail but is not what
// an ACME account wants, so it is rejected. field names the offending field.
// It returns a nil *ValidationError when the address is fine, so assign the
// result to an error only after checking it against nil.
func ValidateEmail(field, s string) *ValidationError {
	if s == "" {
		return invalid(field, "an email address is required")
	}
	if len(s) > maxEmail {
		return invalid(field, "the email address must be at most %d characters", maxEmail)
	}
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s || a.Name != "" {
		return invalid(field, "%q is not a valid email address", s)
	}
	return nil
}
