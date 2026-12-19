package render

import (
	"strconv"
	"strings"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

// Redirection Host rendering, as decided by spike 5.4 against Traefik 3.7.19
// (docs/architecture.md section 7.3, "Redirection Host rendering").

// The two regexes contain no user input at all: the router rule already
// restricts the request to the host's domains, so the regex only has to split
// "scheme://host[:port]" from the rest of the URL. That also means it never
// needs regexp.QuoteMeta, and it accepts a Host header with a port or capitals.
const (
	// RedirectRegexPreserve captures the path and query (group 1) for the replacement.
	RedirectRegexPreserve = `^https?://[^/]+(.*)$`
	// RedirectRegexDrop matches the whole URL; the replacement ignores it.
	RedirectRegexDrop = `^https?://[^/]+.*$`
)

// RedirectRegex is Traefik's redirectRegex middleware. Permanent answers 301
// (308 for methods other than GET), otherwise 302 (307).
type RedirectRegex struct {
	Regex       string `yaml:"regex"`
	Replacement string `yaml:"replacement"`
	Permanent   bool   `yaml:"permanent"`
}

// replacementEscape escapes s for a redirectRegex replacement. Traefik expands
// it with Go's regexp.Expand, where "$" starts a group reference and "$$" is a
// literal dollar. Nothing else is special.
func replacementEscape(s string) string { return strings.ReplaceAll(s, "$", "$$") }

// redirectReplacement builds the replacement for a target. With preservePath the
// request's path and query (group 1, which starts with "/") are appended to the
// target; the group is always written as ${1}, because "$1x" would be read as
// the group named "1x" and silently vanish.
func redirectReplacement(t model.RedirectTarget, preservePath bool) string {
	if preservePath {
		return replacementEscape(t.Base(true)) + "${1}"
	}
	return replacementEscape(t.Base(false))
}

// redirectMiddleware renders the middleware for a Redirection Host.
func redirectMiddleware(t model.RedirectTarget, preservePath, permanent bool) Middleware {
	re := RedirectRegexDrop
	if preservePath {
		re = RedirectRegexPreserve
	}
	return Middleware{RedirectRegex: &RedirectRegex{
		Regex: re, Replacement: redirectReplacement(t, preservePath), Permanent: permanent,
	}}
}

// buildRedirect adds the routers and middlewares of one enabled Redirection
// Host on each of its listeners. Redirecting routers point at Traefik's internal
// noop service, so the redirect does not depend on any upstream. It returns true
// when the router name was already taken. A target that does not parse (it was
// validated when stored, so only a damaged database gets here) is noted in bad
// and the host is left out; Validate then refuses the whole model.
func buildRedirect(http *HTTP, ls []listener, h model.Host, usedCerts map[int64]bool, bad *[]string) (dup bool) {
	target, err := model.ParseRedirectTarget(h.RedirectTarget)
	if err != nil {
		*bad = append(*bad, strconv.FormatInt(h.ID, 10))
		return false
	}
	if http.Middlewares == nil {
		http.Middlewares = map[string]Middleware{}
	}
	mw := targetRedirectName(h.ID)
	http.Middlewares[mw] = redirectMiddleware(target, h.RedirectPreservePath, h.RedirectStatusCode == model.RedirectPermanent)

	_, dup = http.Routers[routerName(h.ID)]
	rule := hostRule(h.Domains)
	for _, l := range ls {
		addRouters(http, l, rule, NoopService, []string{mw}, []string{mw}, hostTLS(h, usedCerts), h.ForceHTTPS)
	}
	return dup
}

// hostRule is the router rule matching any of the domains. Domains are
// validated as plain host names, so they need no escaping inside the backticks.
func hostRule(domains []string) string {
	rules := make([]string, len(domains))
	for i, d := range domains {
		rules[i] = "Host(`" + d + "`)"
	}
	return strings.Join(rules, " || ")
}
