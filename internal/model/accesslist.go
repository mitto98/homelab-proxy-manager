package model

import (
	"errors"
	"net/netip"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Limits of an Access List. MaxAccessListUsers bounds the bcrypt work one
// request can ask for (every new password is hashed).
const (
	maxAccessListName  = 64
	MaxAccessListUsers = 100
	MaxAccessListRules = 200
)

// AccessList restricts who may reach a Proxy Host: a request must come from an
// allowed address (when there are Rules) and carry valid credentials (when
// there are Users). A list with neither restricts nothing and renders nothing.
type AccessList struct {
	ID    int64
	Name  string
	Users []AccessListUser
	// Rules are allowed networks in CIDR form. Allow-only: Traefik has no
	// deny-list middleware.
	Rules []string
	// HostCount is how many hosts use the list; filled by the store on reads.
	HostCount int
}

// AccessListUser is a basic-auth user. PasswordHash is bcrypt and never leaves
// the Panel. An empty hash in an update means "keep the stored one".
type AccessListUser struct {
	Username     string
	PasswordHash string
}

// Normalize trims names and puts every rule into canonical form (a bare
// address becomes /32 or /128, host bits are cleared). Rules that do not parse
// are left as typed for Validate to report.
func (l *AccessList) Normalize() {
	l.Name = strings.TrimSpace(l.Name)
	for i, u := range l.Users {
		l.Users[i].Username = strings.TrimSpace(u.Username)
	}
	for i, r := range l.Rules {
		if p, err := ParseCIDR(r); err == nil {
			l.Rules[i] = p.String()
		} else {
			l.Rules[i] = strings.TrimSpace(r)
		}
	}
}

// ParseCIDR accepts a CIDR such as 192.168.0.0/16 or a bare address, and
// returns the masked prefix.
func ParseCIDR(s string) (netip.Prefix, error) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "/") {
		a, err := netip.ParseAddr(s)
		if err != nil {
			return netip.Prefix{}, err
		}
		if a.Zone() != "" {
			return netip.Prefix{}, errZone
		}
		a = a.Unmap()
		return netip.PrefixFrom(a, a.BitLen()), nil
	}
	p, err := netip.ParsePrefix(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	if p.Addr().Zone() != "" {
		return netip.Prefix{}, errZone
	}
	return p.Masked(), nil
}

var errZone = errors.New("an IPv6 zone is not allowed")

// Validate checks a normalized list and returns a *ValidationError for the
// first problem. Uniqueness of the name is the store's business. Users carry
// hashes already, so passwords are checked where they are hashed.
func (l *AccessList) Validate() error {
	if l.Name == "" {
		return invalid("name", "a name is required")
	}
	if utf8.RuneCountInString(l.Name) > maxAccessListName {
		return invalid("name", "the name must be at most %d characters", maxAccessListName)
	}
	if len(l.Users) > MaxAccessListUsers {
		return invalid("users", "a list can have at most %d users", MaxAccessListUsers)
	}
	seen := map[string]bool{}
	for _, u := range l.Users {
		if err := ValidateBasicAuthUsername(u.Username); err != nil {
			return err
		}
		if seen[u.Username] {
			return invalid("users", "user %q is listed twice", u.Username)
		}
		seen[u.Username] = true
	}
	if len(l.Rules) > MaxAccessListRules {
		return invalid("rules", "a list can have at most %d rules", MaxAccessListRules)
	}
	seen = map[string]bool{}
	for _, r := range l.Rules {
		if _, err := ParseCIDR(r); err != nil {
			return invalid("rules", "%q is not a valid CIDR or IP address", r)
		}
		if seen[r] {
			return invalid("rules", "rule %q is listed twice", r)
		}
		seen[r] = true
	}
	return nil
}

// ValidateBasicAuthUsername checks a normalized basic-auth username. It ends
// up in a "user:hash" string of the dynamic file, so a colon would split it
// wrongly, and "{{" would be run by Traefik's file provider as a Go template
// (the apply pipeline refuses it too; rejecting here gives a field error).
func ValidateBasicAuthUsername(s string) error {
	if s == "" {
		return invalid("users", "a username is required")
	}
	if utf8.RuneCountInString(s) > MaxUsernameLength {
		return invalid("users", "a username must be at most %d characters", MaxUsernameLength)
	}
	if strings.Contains(s, ":") {
		return invalid("users", "username %q must not contain a colon", s)
	}
	if strings.Contains(s, "{{") {
		return invalid("users", "username %q must not contain \"{{\"", s)
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return invalid("users", "a username must not contain control characters")
		}
	}
	return nil
}
