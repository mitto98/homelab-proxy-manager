package traefiktest

// Spike 5.4: how Redirection Hosts are rendered for Traefik 3.7.19.
//
// Every test here drives a real Traefik through the harness and looks at the raw
// answer (status and Location) of requests that are NOT followed. The findings are
// summarised in docs/architecture.md section 7.3 and in doc.go ("Finding: redirect
// middleware"). The helpers named redir* are what slice 5.5 would write in its
// renderer; they live here because this is a spike and nothing imports them.

import (
	"bufio"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v4"
)

type rmap = map[string]any

// The two regexes the recommended rendering uses. They contain no user input at all:
// the router rule already restricts the request to the Redirection Host's domains,
// so the regex only has to split "scheme://host[:port]" from the rest of the URL.
const (
	// redirRegexPreserve captures path and query (group 1) for the replacement.
	redirRegexPreserve = `^https?://[^/]+(.*)$`
	// redirRegexDrop matches the whole URL; the replacement ignores it.
	redirRegexDrop = `^https?://[^/]+.*$`
)

// ---- HTTP helpers ----------------------------------------------------------

type redirAnswer struct {
	Status   int
	Location string
	Body     string
}

func (a redirAnswer) String() string {
	return fmt.Sprintf("%d location=%q body=%q", a.Status, a.Location, a.Body)
}

// redirDo sends one request on a fresh connection and returns the answer without
// following redirects. It writes the request line itself so a test can send exactly
// the bytes it wants (Go's client would normalise the target); Host is sent as given
// (it can carry a port or upper case). With useTLS the handshake uses host as SNI and
// does not verify the certificate (Traefik's default certificate is self-signed).
func redirDo(addr string, useTLS bool, method, host, uri string) (redirAnswer, error) {
	var conn net.Conn
	var err error
	if useTLS {
		sni := host
		if h, _, err := net.SplitHostPort(host); err == nil {
			sni = h
		}
		d := &net.Dialer{Timeout: 5 * time.Second}
		conn, err = tls.DialWithDialer(d, "tcp", addr, &tls.Config{ServerName: sni, InsecureSkipVerify: true, MinVersion: tls.VersionTLS12})
	} else {
		conn, err = net.DialTimeout("tcp", addr, 5*time.Second)
	}
	if err != nil {
		return redirAnswer{}, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := fmt.Fprintf(conn, "%s %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", method, uri, host); err != nil {
		return redirAnswer{}, err
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		return redirAnswer{}, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	return redirAnswer{resp.StatusCode, resp.Header.Get("Location"), string(b)}, nil
}

// redirReq describes one request and the answer it must get.
type redirReq struct {
	TLS    bool   // use the websecure entry point
	Method string // default GET
	Host   string
	URI    string
	Status int
	Loc    string // exact Location; "" means no Location header expected
}

func (r redirReq) String() string {
	m := r.Method
	if m == "" {
		m = http.MethodGet
	}
	scheme := "http"
	if r.TLS {
		scheme = "https"
	}
	return fmt.Sprintf("%s %s://%s%s", m, scheme, r.Host, r.URI)
}

// redirExpect polls until r.String() is answered as wanted. A new configuration is
// served only after the provider's 2 s throttle, so the first requests after a write
// may still see the old one; polling on the full expectation avoids sleeps.
func redirExpect(tr *Traefik, r redirReq) {
	tr.t.Helper()
	m := r.Method
	if m == "" {
		m = http.MethodGet
	}
	addr := tr.HTTPAddr()
	if r.TLS {
		addr = tr.HTTPSAddr()
	}
	var last string
	err := tr.poll(reloadTimeout, func() error {
		a, err := redirDo(addr, r.TLS, m, r.Host, r.URI)
		if err != nil {
			last = err.Error()
			return err
		}
		last = a.String()
		if a.Status != r.Status || a.Location != r.Loc {
			return fmt.Errorf("got %s", a)
		}
		return nil
	})
	if err != nil {
		tr.t.Errorf("%s: want %d location=%q, last answer: %s", r, r.Status, r.Loc, last)
	}
}

// redirObserve returns the answer once the router for host is live: it polls until
// the status is anything but Traefik's own 404 (no router yet).
func redirObserve(tr *Traefik, tls bool, method, host, uri string) redirAnswer {
	tr.t.Helper()
	addr := tr.HTTPAddr()
	if tls {
		addr = tr.HTTPSAddr()
	}
	var got redirAnswer
	err := tr.poll(reloadTimeout, func() error {
		a, err := redirDo(addr, tls, method, host, uri)
		if err != nil {
			return err
		}
		got = a
		if a.Status == http.StatusNotFound {
			return errors.New("404: no router yet")
		}
		return nil
	})
	if err != nil {
		tr.t.Fatalf("%s %s%s: %v", method, host, uri, err)
	}
	return got
}

// ---- config helpers (what the renderer will emit) ---------------------------

// redirSpec is one Redirection Host as rendered: a router, a middleware, and the
// internal no-op service.
type redirSpec struct {
	Name    string
	Domains []string
	MW      rmap     // the middleware definition, e.g. redirRegexMW(...)
	EPs     []string // default [web]
	TLS     bool     // add "tls: {}" (default certificate)
	Service string   // default noop@internal; "-" omits the service
}

func redirRegexMW(regex, replacement string, permanent bool) rmap {
	rr := rmap{"regex": regex, "replacement": replacement}
	if permanent {
		rr["permanent"] = true
	}
	return rmap{"redirectRegex": rr}
}

// redirRule is the router rule for a set of domains, in the shape the renderer uses.
func redirRule(domains ...string) string {
	parts := make([]string, len(domains))
	for i, d := range domains {
		parts[i] = "Host(`" + d + "`)"
	}
	return strings.Join(parts, " || ")
}

// redirYAML marshals the specs with the same YAML library the renderer uses, so all
// quoting is the library's job (the tests below contain `$`, `{{`, quotes ...).
func redirYAML(t testing.TB, specs ...redirSpec) string {
	t.Helper()
	routers, mws := rmap{}, rmap{}
	for _, s := range specs {
		eps := s.EPs
		if eps == nil {
			eps = []string{"web"}
		}
		r := rmap{"rule": redirRule(s.Domains...), "entryPoints": eps, "middlewares": []string{"m-" + s.Name}}
		switch s.Service {
		case "":
			r["service"] = "noop@internal"
		case "-":
		default:
			r["service"] = s.Service
		}
		if s.TLS {
			r["tls"] = rmap{}
		}
		routers["r-"+s.Name] = r
		mws["m-"+s.Name] = s.MW
	}
	b, err := yaml.Marshal(rmap{"http": rmap{"routers": routers, "middlewares": mws}})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// redirWait waits until the named routers (without suffix) are enabled.
func redirWait(tr *Traefik, names ...string) {
	tr.t.Helper()
	for _, n := range names {
		tr.WaitForRouter("r-"+n+"@file", reloadTimeout)
	}
}

// redirRouter returns a router's status and errors as listed by the API.
func redirRouter(tr *Traefik, name string) (status string, errs []string, found bool) {
	tr.t.Helper()
	rs, err := tr.Routers()
	if err != nil {
		tr.t.Fatal(err)
	}
	for _, r := range rs {
		if r.Name == name {
			return r.Status, r.Errors, true
		}
	}
	return "", nil, false
}

type redirMiddleware struct {
	Name   string   `json:"name"`
	Status string   `json:"status"`
	Errors []string `json:"error"`
}

// redirMiddlewareStatus returns a middleware's status and errors from /api/http/middlewares.
func redirMiddlewareStatus(tr *Traefik, name string) (status string, errs []string, found bool) {
	tr.t.Helper()
	body, err := tr.APIGet("/api/http/middlewares?per_page=1000")
	if err != nil {
		tr.t.Fatal(err)
	}
	var all []redirMiddleware
	if err := json.Unmarshal([]byte(body), &all); err != nil {
		tr.t.Fatal(err)
	}
	for _, m := range all {
		if m.Name == name {
			return m.Status, m.Errors, true
		}
	}
	return "", nil, false
}

// ---- the renderer's rules, as executable spike code -------------------------

// redirReplacementEscape escapes s for use inside a redirectRegex replacement.
// Traefik expands the replacement with Go's regexp.Expand, where "$" starts a group
// reference ("$1", "${name}") and "$$" is a literal dollar. Nothing else is special:
// a backslash is literal, and "{" "(" "+" are plain characters.
func redirReplacementEscape(s string) string { return strings.ReplaceAll(s, "$", "$$") }

var (
	// redirHostRe: a DNS name (letters, digits, hyphens, dots) or a bracket-free IPv4.
	// Non-ASCII hosts must be given as punycode: Traefik percent-encodes a Unicode
	// host into an invalid Location.
	redirHostRe = regexp.MustCompile(`^([A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$`)
)

// redirTarget is a validated redirect_target.
type redirTarget struct {
	Scheme string // http or https
	Host   string // lower-cased host name
	Port   string // "" or 1..65535
	Path   string // escaped path, "" or starting with "/"; as the user gave it
}

// Base is scheme://host[:port] plus the escaped path; with trimSlash the trailing
// slashes of the path are removed so that appending the request path (which starts
// with "/") does not produce "//".
func (t redirTarget) Base(trimSlash bool) string {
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

// redirParseTarget validates redirect_target. It returns an error for everything the
// spike found that Traefik would turn into a broken or surprising redirect.
func redirParseTarget(raw string) (redirTarget, error) {
	var zero redirTarget
	if raw == "" || len(raw) > 2048 {
		return zero, errors.New("target must be 1 to 2048 characters")
	}
	for _, r := range raw {
		// Whitespace and control characters: the user must paste a URL, not text.
		if r <= 0x20 || r == 0x7f {
			return zero, errors.New("target must not contain spaces or control characters")
		}
	}
	// "#" and "?" are rejected on the raw text: url.Parse would hide an empty fragment
	// or query ("https://x/#", "https://x/?") that still ends up in the replacement.
	if strings.Contains(raw, "#") {
		return zero, errors.New("target must not contain a fragment")
	}
	if strings.Contains(raw, "?") {
		return zero, errors.New("target must not contain a query string")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return zero, fmt.Errorf("target is not a valid URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return zero, errors.New("target scheme must be http or https")
	}
	if u.Opaque != "" || u.User != nil {
		return zero, errors.New("target must not contain credentials")
	}
	host := u.Hostname()
	if host == "" {
		return zero, errors.New("target needs a host")
	}
	if !redirHostRe.MatchString(host) || len(host) > 253 {
		return zero, errors.New("target host must be an ASCII host name (use punycode for internationalised names)")
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return zero, errors.New("target port must be 1 to 65535")
		}
	}
	// EscapedPath re-encodes anything that is not valid in a path ("{", "\", non-ASCII),
	// which is also what keeps "{{" out of the dynamic file (see TestRedirectGoTemplate).
	// "$" stays literal here and is doubled by redirReplacementEscape.
	return redirTarget{Scheme: u.Scheme, Host: strings.ToLower(host), Port: port, Path: u.EscapedPath()}, nil
}

// redirReplacement builds the replacement string for a target.
func redirReplacement(t redirTarget, preservePath bool) string {
	if preservePath {
		// ${1} is the request path and query; it starts with "/".
		return redirReplacementEscape(t.Base(true)) + "${1}"
	}
	return redirReplacementEscape(t.Base(false))
}

// redirMiddleware renders the middleware for a Redirection Host.
func redirRender(t redirTarget, preservePath, permanent bool) rmap {
	re := redirRegexDrop
	if preservePath {
		re = redirRegexPreserve
	}
	return redirRegexMW(re, redirReplacement(t, preservePath), permanent)
}

// redirSelfRedirect reports whether the target host is one of the host's own domains
// (a wildcard domain "*.x" covers every name under x).
func redirSelfRedirect(t redirTarget, domains []string) bool {
	for _, d := range domains {
		d = strings.ToLower(d)
		if d == t.Host {
			return true
		}
		if rest, ok := strings.CutPrefix(d, "*."); ok && strings.HasSuffix(t.Host, "."+rest) {
			return true
		}
	}
	return false
}

// ---- unit tests (no Traefik) ------------------------------------------------

// The escaping rule is checked against the same function Traefik uses (regexp's
// ReplaceAllString expands "$" the same way as in redirect.go line 64).
func TestRedirectReplacementEscapeRoundTrip(t *testing.T) {
	t.Parallel()
	re := regexp.MustCompile(`^(.*)$`)
	for _, s := range []string{
		"https://new.example/p$q", "$", "$$", "$1", "${1}", "$name", "a$", "https://x/$$$", "plain", `a\b+(c)?`,
	} {
		if got := re.ReplaceAllString("whatever", redirReplacementEscape(s)); got != s {
			t.Errorf("escape(%q) expands to %q", s, got)
		}
		// Mutation guard: without the escape, a "$" is NOT preserved.
		if strings.Contains(s, "$") && re.ReplaceAllString("whatever", s) == s && s != "$" && s != "a$" {
			t.Errorf("%q unexpectedly survives expansion unescaped", s)
		}
	}
}

// A domain put into a regex needs regexp.QuoteMeta (a bare "." matches any
// character), and Traefik compiles with Go's regexp, so QuoteMeta is the exact rule.
// The recommended rendering avoids the problem by not putting domains in the regex.
func TestRedirectQuoteMeta(t *testing.T) {
	t.Parallel()
	d := "old-site.example.com"
	bare := regexp.MustCompile("^" + d + "$")
	quoted := regexp.MustCompile("^" + regexp.QuoteMeta(d) + "$")
	if !bare.MatchString("old-siteXexampleYcom") {
		t.Fatal("the unescaped dot should match any character")
	}
	if quoted.MatchString("old-siteXexampleYcom") || !quoted.MatchString(d) {
		t.Error("QuoteMeta'd domain must match only itself")
	}
	if got := regexp.QuoteMeta("a+b(c)$"); got != `a\+b\(c\)\$` {
		t.Errorf("QuoteMeta = %q", got)
	}
}

func TestRedirectParseTarget(t *testing.T) {
	t.Parallel()
	good := []struct{ in, base, baseTrim string }{
		{"https://new.example", "https://new.example", "https://new.example"},
		{"https://new.example/", "https://new.example/", "https://new.example"},
		{"HTTPS://New.Example:8443/base/", "https://new.example:8443/base/", "https://new.example:8443/base"},
		{"http://10.0.0.5:8080/a/b", "http://10.0.0.5:8080/a/b", "http://10.0.0.5:8080/a/b"},
		{"https://new.example/p$q", "https://new.example/p$q", "https://new.example/p$q"},
		{"https://new.example/a+b(c)", "https://new.example/a+b(c)", "https://new.example/a+b(c)"},
		{"https://new.example/h\u00e9llo", "https://new.example/h%C3%A9llo", "https://new.example/h%C3%A9llo"},
		{"https://new.example/a%20b", "https://new.example/a%20b", "https://new.example/a%20b"},
		{`https://new.example/a\b`, "https://new.example/a%5Cb", "https://new.example/a%5Cb"},
		{"https://new.example/{{x}}", "https://new.example/%7B%7Bx%7D%7D", "https://new.example/%7B%7Bx%7D%7D"},
		{"https://xn--mnchen-3ya.example/", "https://xn--mnchen-3ya.example/", "https://xn--mnchen-3ya.example"},
	}
	for _, c := range good {
		got, err := redirParseTarget(c.in)
		if err != nil {
			t.Errorf("%q rejected: %v", c.in, err)
			continue
		}
		if got.Base(false) != c.base || got.Base(true) != c.baseTrim {
			t.Errorf("%q: base %q / trimmed %q, want %q / %q", c.in, got.Base(false), got.Base(true), c.base, c.baseTrim)
		}
		if strings.Contains(got.Base(false), "{") || strings.Contains(got.Base(false), " ") {
			t.Errorf("%q: rendered base %q still holds a brace or space", c.in, got.Base(false))
		}
	}
	bad := []string{
		"", "new.example", "//new.example/", "/relative", "ftp://new.example", "javascript:alert(1)",
		"https://", "https:///path", "https://user:pw@new.example/", "https://new.example/a b",
		"https://new.example/#frag", "https://new.example/#", "https://new.example/?a=1", "https://new.example/?",
		"https://new.example:0/", "https://new.example:70000/", "https://new.example:abc/",
		"https://m\u00fcnchen.example/", "https://new_host.example/", "https://-bad.example/",
		"https://new.example/%zz", "https://new.example/a\nb", "https://[::1]/", "https://new.example:8443:1/",
		"https://" + strings.Repeat("a", 64) + ".example/", "https://new.example/" + strings.Repeat("a", 2100),
	}
	for _, in := range bad {
		if got, err := redirParseTarget(in); err == nil {
			t.Errorf("%q accepted as %+v", in, got)
		}
	}
}

func TestRedirectSelfRedirect(t *testing.T) {
	t.Parallel()
	tg := func(s string) redirTarget {
		r, err := redirParseTarget(s)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	for _, c := range []struct {
		target  string
		domains []string
		loop    bool
	}{
		{"https://old.example/", []string{"old.example"}, true},
		{"http://OLD.example:8080/x", []string{"old.example"}, true},
		{"https://www.old.example/", []string{"*.old.example"}, true},
		{"https://old.example/", []string{"*.old.example"}, false}, // a wildcard does not cover its apex
		{"https://new.example/", []string{"old.example", "www.old.example"}, false},
	} {
		if got := redirSelfRedirect(tg(c.target), c.domains); got != c.loop {
			t.Errorf("%s vs %v: loop=%v, want %v", c.target, c.domains, got, c.loop)
		}
	}
}

// ---- integration tests (real Traefik 3.7.19) --------------------------------

// Experiment 1a to 1e and 1g: the recommended redirectRegex, path preserved or
// dropped, status codes, base path, several domains on one host, odd requests.
func TestRedirectRegexPathPreservedAndDropped(t *testing.T) {
	t.Parallel()
	tr := Start(t)

	tgt := func(s string) redirTarget {
		r, err := redirParseTarget(s)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	base := tgt("https://new.example:8443/base/") // trailing slash on purpose
	root := tgt("https://new.example")

	tr.WriteDynamic("redir", redirYAML(t,
		redirSpec{Name: "keep302", Domains: []string{"keep302.test"}, MW: redirRender(base, true, false)},
		redirSpec{Name: "keep301", Domains: []string{"keep301.test"}, MW: redirRender(base, true, true)},
		redirSpec{Name: "keeproot", Domains: []string{"keeproot.test"}, MW: redirRender(root, true, false)},
		redirSpec{Name: "drop302", Domains: []string{"drop302.test"}, MW: redirRender(base, false, false)},
		redirSpec{Name: "drop301", Domains: []string{"drop301.test"}, MW: redirRender(root, false, true)},
		// Alternative for slice 5.5 if "drop the path" should still carry the query:
		// capture only the query. Not the recommended default.
		redirSpec{Name: "dropkeepq", Domains: []string{"dropkeepq.test"}, MW: redirRegexMW(`^https?://[^/]+[^?]*(\?.*)?$`, "https://new.example/landing${1}", false)},
		// One Redirection Host with several domains: one router, one middleware.
		redirSpec{Name: "multi", Domains: []string{"a.multi.test", "b.multi.test", "*.wild.test"}, MW: redirRender(root, true, false)},
	))
	redirWait(tr, "keep302", "keep301", "keeproot", "drop302", "drop301", "dropkeepq", "multi")

	for _, r := range []redirReq{
		// (a) path preserved, with query, 302 (permanent: false)
		{Host: "keep302.test", URI: "/a/b?x=1", Status: 302, Loc: "https://new.example:8443/base/a/b?x=1"},
		{Host: "keep302.test", URI: "/", Status: 302, Loc: "https://new.example:8443/base/"},
		// (c) permanent: true is 301 for GET
		{Host: "keep301.test", URI: "/a/b?x=1", Status: 301, Loc: "https://new.example:8443/base/a/b?x=1"},
		// (e) a target without a path
		{Host: "keeproot.test", URI: "/a?x=1", Status: 302, Loc: "https://new.example/a?x=1"},
		{Host: "keeproot.test", URI: "/", Status: 302, Loc: "https://new.example/"},
		// the client's Host may carry a port and any case: Host() matches, the regex copes
		{Host: "keep302.test:8080", URI: "/a", Status: 302, Loc: "https://new.example:8443/base/a"},
		{Host: "KEEP302.Test", URI: "/a", Status: 302, Loc: "https://new.example:8443/base/a"},
		// path and query are passed through byte for byte (encoded slash, space, UTF-8 in the query)
		{Host: "keep302.test", URI: "/a%2Fb?x=%20y&z=%C3%A9", Status: 302, Loc: "https://new.example:8443/base/a%2Fb?x=%20y&z=%C3%A9"},
		// "//evil.example/x": Traefik cleans the doubled slash; the host cannot be hijacked
		{Host: "keeproot.test", URI: "//evil.example/x", Status: 302, Loc: "https://new.example/evil.example/x"},
		// (b) path dropped: the query goes with it
		{Host: "drop302.test", URI: "/a/b?x=1", Status: 302, Loc: "https://new.example:8443/base/"},
		{Host: "drop301.test", URI: "/a/b?x=1", Status: 301, Loc: "https://new.example"},
		// (d) alternative: path dropped, query kept
		{Host: "dropkeepq.test", URI: "/a/b?x=1", Status: 302, Loc: "https://new.example/landing?x=1"},
		{Host: "dropkeepq.test", URI: "/a/b", Status: 302, Loc: "https://new.example/landing"},
		// (g) every domain of the host, wildcard included
		{Host: "a.multi.test", URI: "/p?q=1", Status: 302, Loc: "https://new.example/p?q=1"},
		{Host: "b.multi.test", URI: "/p", Status: 302, Loc: "https://new.example/p"},
		{Host: "deep.wild.test", URI: "/p", Status: 302, Loc: "https://new.example/p"},
		// a domain that is not on the host is not redirected
		{Host: "c.multi.test", URI: "/p", Status: 404},
		// (c) other methods get 307 (302) or 308 (301): Traefik keeps the method
		{Method: "POST", Host: "keep302.test", URI: "/a", Status: 307, Loc: "https://new.example:8443/base/a"},
		{Method: "PUT", Host: "keep301.test", URI: "/a", Status: 308, Loc: "https://new.example:8443/base/a"},
		{Method: "HEAD", Host: "keep301.test", URI: "/a", Status: 308, Loc: "https://new.example:8443/base/a"},
	} {
		redirExpect(tr, r)
	}

	// Traefik itself refuses a request path that is not valid: the middleware is
	// never reached, so no redirect can be built from it.
	for _, uri := range []string{"/%zz", "/a b"} {
		if a, err := redirDo(tr.HTTPAddr(), false, "GET", "keep302.test", uri); err != nil || a.Status != 400 {
			t.Errorf("GET %s: %v %v, want 400 from Traefik", uri, a, err)
		}
	}
}

// Experiment 1(f): the same middleware on the websecure entry point, with the
// default certificate ("tls: {}"), and what happens when both routers point at the
// same target host.
func TestRedirectWebsecure(t *testing.T) {
	t.Parallel()
	tr := Start(t)
	target, err := redirParseTarget("https://new.example/base")
	if err != nil {
		t.Fatal(err)
	}
	mw := redirRender(target, true, true)
	same := redirRender(redirTarget{Scheme: "https", Host: "same.test"}, true, true)

	tr.WriteDynamic("redir", redirYAML(t,
		redirSpec{Name: "old-web", Domains: []string{"old.test"}, MW: mw},
		redirSpec{Name: "old-sec", Domains: []string{"old.test"}, MW: mw, EPs: []string{"websecure"}, TLS: true},
		// A host whose target is itself, https on both entry points (a mistake the
		// validation rejects; shown here to know what Traefik does).
		redirSpec{Name: "same-web", Domains: []string{"same.test"}, MW: same},
		redirSpec{Name: "same-sec", Domains: []string{"same.test"}, MW: same, EPs: []string{"websecure"}, TLS: true},
	))
	redirWait(tr, "old-web", "old-sec", "same-web", "same-sec")

	for _, r := range []redirReq{
		{Host: "old.test", URI: "/a?x=1", Status: 301, Loc: "https://new.example/base/a?x=1"},
		{TLS: true, Host: "old.test", URI: "/a?x=1", Status: 301, Loc: "https://new.example/base/a?x=1"},
		{TLS: true, Method: "POST", Host: "old.test", URI: "/a", Status: 308, Loc: "https://new.example/base/a"},
		// http reaches the https target once; the https request is then answered by
		// the no-op service (418), not redirected again: a redirect to the exact same
		// URL is skipped by Traefik (redirect.go line 73, "newURL != oldURL").
		{Host: "same.test", URI: "/a?x=1", Status: 301, Loc: "https://same.test/a?x=1"},
		{TLS: true, Host: "same.test", URI: "/a?x=1", Status: 418},
	} {
		redirExpect(tr, r)
	}
}

// Experiment 1 (comparison): the other candidates Traefik 3.7.19 offers.
func TestRedirectOtherCandidates(t *testing.T) {
	t.Parallel()
	tr := Start(t)
	tr.WriteDynamic("redir", redirYAML(t,
		// redirectScheme only changes scheme and port; the host is always the request's.
		redirSpec{Name: "scheme", Domains: []string{"scheme.test"}, MW: rmap{"redirectScheme": rmap{"scheme": "https", "port": "8443", "permanent": true}}},
		// "statusCode" exists on the Go struct but is tagged yaml:"-": the file provider
		// ignores it silently, the middleware loads and answers 302, not 303.
		redirSpec{Name: "statuscode", Domains: []string{"statuscode.test"}, MW: rmap{"redirectRegex": rmap{"regex": redirRegexDrop, "replacement": "https://new.example/", "statusCode": 303}}},
		redirSpec{Name: "statuscode200", Domains: []string{"statuscode200.test"}, MW: rmap{"redirectRegex": rmap{"regex": redirRegexDrop, "replacement": "https://new.example/", "statusCode": 200}}},
		// The "headers" middleware can redirect through its deprecated sslRedirect/sslHost.
		redirSpec{Name: "hdr", Domains: []string{"hdr.test"}, MW: rmap{"headers": rmap{"sslRedirect": true, "sslHost": "new.example"}}},
	))
	redirWait(tr, "scheme", "statuscode", "statuscode200", "hdr")

	for _, r := range []redirReq{
		{Host: "scheme.test", URI: "/a/b?x=1", Status: 301, Loc: "https://scheme.test:8443/a/b?x=1"},
		{Host: "scheme.test:8080", URI: "/a", Status: 301, Loc: "https://scheme.test:8443/a"},
		{Host: "statuscode.test", URI: "/a", Status: 302, Loc: "https://new.example/"},
		{Host: "statuscode200.test", URI: "/a", Status: 302, Loc: "https://new.example/"},
		// deprecated headers.sslRedirect/sslHost: no redirect at all on this request, the no-op answers
		{Host: "hdr.test", URI: "/a/b?x=1", Status: 418},
	} {
		redirExpect(tr, r)
	}
}

// Experiment 2: the service a redirect-only router points at.
func TestRedirectNoopService(t *testing.T) {
	t.Parallel()
	tr := Start(t)
	target, _ := redirParseTarget("https://new.example")
	mw := redirRender(target, true, false)

	tr.WriteDynamic("redir", redirYAML(t,
		redirSpec{Name: "ok", Domains: []string{"ok.test"}, MW: mw},
		redirSpec{Name: "nosvc", Domains: []string{"nosvc.test"}, MW: mw, Service: "-"},
		// A regex that does not match falls through to the next handler: the no-op service.
		redirSpec{Name: "nomatch", Domains: []string{"nomatch.test"}, MW: redirRegexMW(`^https?://nothing\.example(.*)$`, "https://new.example${1}", false)},
	))
	redirWait(tr, "ok", "nomatch")

	status, errs, found := redirRouter(tr, "r-ok@file")
	if !found || status != "enabled" || len(errs) != 0 {
		t.Errorf("redirect-only router with noop@internal: found=%v status=%q errors=%v", found, status, errs)
	}

	// Without a service the router is disabled (an error of that router only) and its
	// host answers 404 as if it did not exist.
	status, errs, found = redirRouter(tr, "r-nosvc@file")
	if !found || status != "disabled" || !strings.Contains(strings.Join(errs, ";"), "router has no service") {
		t.Errorf("service-less router: found=%v status=%q errors=%v, want disabled with 'router has no service'", found, status, errs)
	}

	for _, r := range []redirReq{
		{Host: "ok.test", URI: "/a", Status: 302, Loc: "https://new.example/a"},
		{Host: "nosvc.test", URI: "/a", Status: 404},
		// noop@internal answers 418 with an empty body when nothing redirected.
		{Host: "nomatch.test", URI: "/a", Status: 418},
	} {
		redirExpect(tr, r)
	}
	if a, _ := redirDo(tr.HTTPAddr(), false, "GET", "nomatch.test", "/a"); a.Body != "" {
		t.Errorf("noop@internal body = %q, want empty", a.Body)
	}
}

// Experiment 3: what the replacement does with the characters of a target.
func TestRedirectReplacementEscapingLive(t *testing.T) {
	t.Parallel()
	tr := Start(t)

	// Raw replacement strings, deliberately NOT built by redirReplacement, to see what
	// Traefik does with them. The expectations use the preserve regex, request "/a".
	raw := []struct {
		name, repl string
		status     int
		loc        string
	}{
		{"dollar-escaped", "https://new.example/p$$q${1}", 302, "https://new.example/p$q/a"},
		{"dollar-unescaped", "https://new.example/p$q${1}", 302, "https://new.example/p/a"}, // "$q" is an empty group: silent data loss
		{"dollar-digit-unescaped", "https://new.example/$1${1}", 302, "https://new.example//a/a"},
		{"plus-parens", "https://new.example/a+b(c)${1}", 302, "https://new.example/a+b(c)/a"},
		{"backslash", `https://new.example/a\b${1}`, 302, "https://new.example/a%5Cb/a"},
		{"percent-valid", "https://new.example/a%41${1}", 302, "https://new.example/a%41/a"},
		{"quote", `https://new.example/"q"${1}`, 302, "https://new.example/%22q%22/a"},
		{"space", "https://new.example/a b${1}", 302, "https://new.example/a%20b/a"},
		{"unicode-path", "https://new.example/h\u00e9llo${1}", 302, "https://new.example/h%C3%A9llo/a"},
		{"unicode-host", "https://m\u00fcnchen.example${1}", 302, "https://m%C3%BCnchen.example/a"}, // invalid Location: reject
		{"fragment", "https://new.example/a#f${1}", 302, "https://new.example/a#f/a"},               // path ends up inside the fragment: reject
		{"query-in-target", "https://new.example/a?b=1&c=2", 302, "https://new.example/a?b=1&c=2"},
		// An invalid escape makes url.Parse fail while serving the request: 502, per request.
		{"percent-invalid", "https://new.example/%zz${1}", 502, ""},
	}
	var specs []redirSpec
	for _, c := range raw {
		re := redirRegexPreserve
		if c.name == "query-in-target" {
			re = redirRegexDrop
		}
		specs = append(specs, redirSpec{Name: c.name, Domains: []string{c.name + ".test"}, MW: redirRegexMW(re, c.repl, false)})
	}
	tr.WriteDynamic("redir", redirYAML(t, specs...))
	redirWait(tr, raw[len(raw)-1].name)
	for _, c := range raw {
		redirExpect(tr, redirReq{Host: c.name + ".test", URI: "/a", Status: c.status, Loc: c.loc})
	}

	// The renderer's output for the same inputs round-trips.
	for in, want := range map[string]string{
		"https://new.example/p$q":     "https://new.example/p$q/a",
		"https://new.example/a+b(c)":  "https://new.example/a+b(c)/a",
		"https://new.example/h\u00e9": "https://new.example/h%C3%A9/a",
		"https://new.example/x/":      "https://new.example/x/a",
	} {
		tg, err := redirParseTarget(in)
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		tr.WriteDynamic("redir2", redirYAML(t, redirSpec{Name: "rt", Domains: []string{"rt.test"}, MW: redirRender(tg, true, false)}))
		redirExpect(tr, redirReq{Host: "rt.test", URI: "/a", Status: 302, Loc: want})
	}
}

// Surprise found by this spike: the file provider evaluates Go templates in every
// dynamic file of the watched directory, so user text containing "{{" is executed,
// not stored. "{{ env ... }}" reads the Traefik process's environment. The renderer
// must make sure no user-controlled string reaches the file with "{{" in it. For
// redirect_target, validation encodes "{" as %7B (see redirParseTarget).
func TestRedirectGoTemplate(t *testing.T) {
	t.Parallel()
	tr := Start(t)
	home := os.Getenv("HOME")
	if home == "" {
		t.Skip("HOME is not set")
	}
	tr.WriteDynamic("redir", redirYAML(t,
		redirSpec{Name: "tpl", Domains: []string{"tpl.test"}, MW: redirRegexMW(redirRegexPreserve, `https://new.example/{{ env "HOME" }}-{{ "T" }}${1}`, false)},
	))
	redirWait(tr, "tpl")
	want := "https://new.example/" + url.PathEscape(home) + "-T/a"
	if strings.HasPrefix(home, "/") {
		want = "https://new.example/" + home + "-T/a" // "/" stays a path separator
	}
	redirExpect(tr, redirReq{Host: "tpl.test", URI: "/a", Status: 302, Loc: want})

	// A template that does not parse is an invalid file: it freezes all reloads (the
	// "invalid dynamic file" finding in doc.go), so it is far worse than a wrong redirect.
	tr.WriteDynamic("redir2", redirYAML(t,
		redirSpec{Name: "tplbad", Domains: []string{"tplbad.test"}, MW: redirRegexMW(redirRegexPreserve, "https://new.example/{{x}}${1}", false)},
	))
	tr.WaitForLog(`function \"x\" not defined`, reloadTimeout)
	if _, _, found := redirRouter(tr, "r-tplbad@file"); found {
		t.Error("router from a file with an invalid template was loaded")
	}
}

// Experiment 4: loops. Traefik skips a redirect to the exact same URL (answering
// from the no-op service) but cannot see a cycle between two hosts.
func TestRedirectLoops(t *testing.T) {
	t.Parallel()
	tr := Start(t)
	tg := func(s string) redirTarget {
		r, err := redirParseTarget(s)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	tr.WriteDynamic("redir", redirYAML(t,
		// http://self.test/... -> http://self.test/... is the identical URL
		redirSpec{Name: "self", Domains: []string{"self.test"}, MW: redirRender(tg("http://self.test"), true, false)},
		// same host, other path, path dropped: a different URL, so it redirects, and its
		// target (/landing) then redirects to itself, which is skipped (418)
		redirSpec{Name: "selfdrop", Domains: []string{"selfdrop.test"}, MW: redirRender(tg("http://selfdrop.test/landing"), false, false)},
		redirSpec{Name: "a", Domains: []string{"a.loop.test"}, MW: redirRender(tg("http://b.loop.test"), true, false)},
		redirSpec{Name: "b", Domains: []string{"b.loop.test"}, MW: redirRender(tg("http://a.loop.test"), true, false)},
	))
	redirWait(tr, "self", "selfdrop", "a", "b")
	for _, r := range []redirReq{
		{Host: "self.test", URI: "/a", Status: 418},
		{Host: "selfdrop.test", URI: "/a", Status: 302, Loc: "http://selfdrop.test/landing"},
		{Host: "selfdrop.test", URI: "/landing", Status: 418},
		// the cycle a -> b -> a is served forever: no protection
		{Host: "a.loop.test", URI: "/x", Status: 302, Loc: "http://b.loop.test/x"},
		{Host: "b.loop.test", URI: "/x", Status: 302, Loc: "http://a.loop.test/x"},
	} {
		redirExpect(tr, r)
	}
}

// Experiment 5: a regex that does not compile.
func TestRedirectInvalidRegexIsPerRouter(t *testing.T) {
	t.Parallel()
	tr := Start(t)
	tr.WriteDynamic("redir", redirYAML(t,
		redirSpec{Name: "bad", Domains: []string{"bad.test"}, MW: redirRegexMW(`^https?://[^/]+(.*`, "https://new.example${1}", false)},
		redirSpec{Name: "good", Domains: []string{"good.test"}, MW: redirRegexMW(redirRegexPreserve, "https://new.example${1}", false)},
	))
	redirWait(tr, "good")

	status, errs, found := redirRouter(tr, "r-bad@file")
	if !found || status != "disabled" || !strings.Contains(strings.Join(errs, ";"), "error parsing regexp") {
		t.Errorf("router with a bad regex: found=%v status=%q errors=%v, want disabled with the regexp error", found, status, errs)
	}
	mstatus, merrs, found := redirMiddlewareStatus(tr, "m-bad@file")
	if !found || mstatus != "disabled" || !strings.Contains(strings.Join(merrs, ";"), "error parsing regexp") {
		t.Errorf("bad middleware: found=%v status=%q errors=%v", found, mstatus, merrs)
	}
	redirExpect(tr, redirReq{Host: "bad.test", URI: "/a", Status: 404})
	redirExpect(tr, redirReq{Host: "good.test", URI: "/a", Status: 302, Loc: "https://new.example/a"})

	// The provider is not frozen: a change made while the bad middleware is present is
	// applied (unlike a file that is invalid YAML, see doc.go).
	tr.WriteDynamic("redir2", redirYAML(t,
		redirSpec{Name: "later", Domains: []string{"later.test"}, MW: redirRegexMW(redirRegexPreserve, "https://later.example${1}", false)},
	))
	redirExpect(tr, redirReq{Host: "later.test", URI: "/a", Status: 302, Loc: "https://later.example/a"})
	redirExpect(tr, redirReq{Host: "good.test", URI: "/a", Status: 302, Loc: "https://new.example/a"})

	// Fixing the regex brings the host back.
	tr.WriteDynamic("redir", redirYAML(t,
		redirSpec{Name: "bad", Domains: []string{"bad.test"}, MW: redirRegexMW(redirRegexPreserve, "https://fixed.example${1}", false)},
		redirSpec{Name: "good", Domains: []string{"good.test"}, MW: redirRegexMW(redirRegexPreserve, "https://new.example${1}", false)},
	))
	redirExpect(tr, redirReq{Host: "bad.test", URI: "/a", Status: 302, Loc: "https://fixed.example/a"})
}

// An empty regex is VALID and matches everywhere, so the replacement is inserted at
// every position of the URL and the Location is garbage. Never render an empty regex.
// Also: a regex built from the domain with QuoteMeta works but is fragile, because
// a request the regex does not cover silently falls to the no-op service (418).
func TestRedirectEmptyAndDomainAnchoredRegex(t *testing.T) {
	t.Parallel()
	tr := Start(t)
	quoted := `^https?://` + regexp.QuoteMeta("old.test") + `(?::[0-9]+)?(.*)$`
	tr.WriteDynamic("redir", redirYAML(t,
		redirSpec{Name: "empty", Domains: []string{"empty.test"}, MW: redirRegexMW("", "https://new.example${1}", false)},
		// The rule matches old.test and the second domain; the regex only the first.
		redirSpec{Name: "quoted", Domains: []string{"old.test", "other.test"}, MW: redirRegexMW(quoted, "https://new.example${1}", false)},
	))
	redirWait(tr, "empty", "quoted")
	a := redirObserve(tr, false, "GET", "empty.test", "/a")
	if a.Status != 302 || !strings.HasPrefix(a.Location, "https://new.examplehhttps://new.example") || len(a.Location) < 100 {
		t.Errorf("empty regex: %s, want a 302 with a garbage Location", a)
	}
	for _, r := range []redirReq{
		{Host: "old.test", URI: "/a?x=1", Status: 302, Loc: "https://new.example/a?x=1"},
		{Host: "old.test:8080", URI: "/a", Status: 302, Loc: "https://new.example/a"},
		{Host: "other.test", URI: "/a", Status: 418}, // matched by the rule, not by the regex
	} {
		redirExpect(tr, r)
	}
}
