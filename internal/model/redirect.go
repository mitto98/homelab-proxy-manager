package model

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Redirection Host targets, validated by the rules spike 5.4 found by watching a
// real Traefik 3.7.19 (docs/architecture.md section 7.3, "Redirection Host
// rendering"). Each rule below was seen to break the redirect otherwise.

// redirectHostRe: a DNS name (letters, digits, hyphens, dots) or an IPv4
// address. Non-ASCII hosts must be given as punycode: Traefik percent-encodes a
// Unicode host into an invalid Location.
var redirectHostRe = regexp.MustCompile(`^([A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$`)

// MaxRedirectTargetLength is the longest redirect target accepted.
const MaxRedirectTargetLength = 2048

// RedirectTarget is a validated redirect target, split into the parts the
// renderer needs.
type RedirectTarget struct {
	Scheme string // http or https
	Host   string // lower-cased host name
	Port   string // "" or 1..65535
	Path   string // escaped path, "" or starting with "/"
}

// Base is scheme://host[:port] plus the escaped path. With trimSlash the
// trailing slashes of the path are removed, so that appending the request path
// (which starts with "/") does not produce "//".
func (t RedirectTarget) Base(trimSlash bool) string {
	p := t.Path
	if trimSlash {
		p = strings.TrimRight(p, "/")
	}
	h := t.Host
	if t.Port != "" {
		h += ":" + t.Port
	}
	return t.Scheme + "://" + h + p
}

// SelfRedirect reports whether the target host is one of domains (a wildcard
// "*.x" covers every name under x, not x itself), and which one. Traefik skips
// a redirect to an identical URL, but it is never what anybody meant.
func (t RedirectTarget) SelfRedirect(domains []string) (string, bool) {
	for _, d := range domains {
		l := strings.ToLower(d)
		if l == t.Host {
			return d, true
		}
		if rest, ok := strings.CutPrefix(l, "*."); ok && strings.HasSuffix(t.Host, "."+rest) {
			return d, true
		}
	}
	return "", false
}

// ParseRedirectTarget validates a redirect target: an absolute http or https
// URL of at most 2048 characters, with an ASCII host, an optional port from 1
// to 65535, and no whitespace, user info, query or fragment.
func ParseRedirectTarget(raw string) (RedirectTarget, error) {
	var zero RedirectTarget
	if raw == "" {
		return zero, errors.New("a redirect target is required")
	}
	if len(raw) > MaxRedirectTargetLength {
		return zero, fmt.Errorf("the target must be at most %d characters", MaxRedirectTargetLength)
	}
	for _, r := range raw {
		// The user must paste a URL, not text.
		if r <= 0x20 || r == 0x7f {
			return zero, errors.New("the target must not contain spaces or control characters")
		}
	}
	// "#" and "?" are rejected on the raw text: url.Parse would hide an empty
	// fragment or query ("https://x/#") that still ends up in the replacement.
	// A fragment would swallow the request path; a query breaks path
	// preservation.
	if strings.Contains(raw, "#") {
		return zero, errors.New("the target must not contain a fragment (#)")
	}
	if strings.Contains(raw, "?") {
		return zero, errors.New("the target must not contain a query string (?)")
	}
	u, err := url.Parse(raw)
	if err != nil {
		// An invalid percent-escape would make Traefik answer 502 per request.
		return zero, errors.New("the target is not a valid URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return zero, errors.New("the target must be an absolute http:// or https:// URL")
	}
	if u.Opaque != "" || u.User != nil {
		return zero, errors.New("the target must not contain a user name or password")
	}
	host := u.Hostname()
	if host == "" {
		return zero, errors.New("the target needs a host")
	}
	if len(host) > 253 || !redirectHostRe.MatchString(host) {
		return zero, errors.New("the target host must be an ASCII host name (use punycode for internationalised names)")
	}
	port := u.Port()
	if port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return zero, errors.New("the target port must be between 1 and 65535")
		}
	}
	// EscapedPath re-encodes anything that is not valid in a path ("{", "\",
	// non-ASCII, quotes), which also keeps "{{" out of the dynamic file. "$"
	// stays literal here; the renderer doubles it.
	return RedirectTarget{Scheme: u.Scheme, Host: strings.ToLower(host), Port: port, Path: u.EscapedPath()}, nil
}
