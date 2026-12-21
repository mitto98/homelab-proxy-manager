package model

import (
	"strings"
	"testing"
)

func TestParseRedirectTargetAccepts(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		raw, base, baseTrim string
	}{
		{"https://new.example", "https://new.example", "https://new.example"},
		{"HTTP://New.Example:8080/", "http://new.example:8080/", "http://new.example:8080"},
		{"https://new.example:8443/base/", "https://new.example:8443/base/", "https://new.example:8443/base"},
		{"https://192.168.1.5/a/b", "https://192.168.1.5/a/b", "https://192.168.1.5/a/b"},
		{"https://nas/x", "https://nas/x", "https://nas/x"},
		// Anything not valid in a path is re-encoded, "$" is kept for the renderer to double.
		{"https://new.example/a{{b}}", "https://new.example/a%7B%7Bb%7D%7D", "https://new.example/a%7B%7Bb%7D%7D"},
		{"https://new.example/p$q", "https://new.example/p$q", "https://new.example/p$q"},
		{"https://new.example/ü", "https://new.example/%C3%BC", "https://new.example/%C3%BC"},
		{"https://xn--bcher-kva.example", "https://xn--bcher-kva.example", "https://xn--bcher-kva.example"},
		{"https://new.example:65535", "https://new.example:65535", "https://new.example:65535"},
	} {
		got, err := ParseRedirectTarget(tc.raw)
		if err != nil {
			t.Errorf("%q: %v", tc.raw, err)
			continue
		}
		if got.Base(false) != tc.base || got.Base(true) != tc.baseTrim {
			t.Errorf("%q: base %q / trimmed %q, want %q / %q", tc.raw, got.Base(false), got.Base(true), tc.base, tc.baseTrim)
		}
	}
}

func TestParseRedirectTargetRejects(t *testing.T) {
	t.Parallel()
	for name, raw := range map[string]string{
		"empty":                 "",
		"too long":              "https://new.example/" + strings.Repeat("a", 2048),
		"no scheme":             "new.example/path",
		"relative":              "/path",
		"ftp":                   "ftp://new.example",
		"javascript":            "javascript:alert(1)",
		"mailto":                "mailto:a@b.example",
		"space":                 "https://new.example/a b",
		"tab":                   "https://new.example/\t",
		"newline":               "https://new.example/\n",
		"user info":             "https://user:pw@new.example",
		"user only":             "https://user@new.example",
		"fragment":              "https://new.example/#top",
		"empty fragment":        "https://new.example/#",
		"query":                 "https://new.example/?a=1",
		"empty query":           "https://new.example/?",
		"no host":               "https:///path",
		"unicode host":          "https://bücher.example",
		"underscore host":       "https://a_b.example",
		"ipv6":                  "https://[::1]/",
		"port zero":             "https://new.example:0",
		"port too big":          "https://new.example:65536",
		"port not a number":     "https://new.example:abc",
		"bad escape":            "https://new.example/%zz",
		"leading hyphen label":  "https://-a.example",
		"trailing dot":          "https://new.example./",
		"empty label":           "https://a..example",
		"label over 63":         "https://" + strings.Repeat("a", 64) + ".example",
		"opaque":                "https:new.example",
		"percent-encoded space": "https://new.example/a%20b#",
	} {
		if _, err := ParseRedirectTarget(raw); err == nil {
			t.Errorf("%s: %q was accepted", name, raw)
		}
	}
	// The limit itself is allowed.
	long := "https://new.example/" + strings.Repeat("a", MaxRedirectTargetLength-len("https://new.example/"))
	if _, err := ParseRedirectTarget(long); err != nil {
		t.Errorf("a target of exactly %d characters was rejected: %v", MaxRedirectTargetLength, err)
	}
}

func TestSelfRedirect(t *testing.T) {
	t.Parallel()
	tg := func(raw string) RedirectTarget {
		t.Helper()
		v, err := ParseRedirectTarget(raw)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, tc := range []struct {
		target  string
		domains []string
		want    bool
	}{
		{"https://old.example/x", []string{"a.example", "old.example"}, true},
		{"https://OLD.example", []string{"old.example"}, true},
		{"https://new.example", []string{"old.example"}, false},
		{"https://a.old.example", []string{"old.example"}, false},
		{"https://a.old.example", []string{"*.old.example"}, true},
		{"https://old.example", []string{"*.old.example"}, false}, // the apex is not covered
		{"https://a.b.old.example", []string{"*.old.example"}, true},
	} {
		if _, got := tg(tc.target).SelfRedirect(tc.domains); got != tc.want {
			t.Errorf("%s vs %v: %v, want %v", tc.target, tc.domains, got, tc.want)
		}
	}
}

func redirectHost() Host {
	return Host{
		Kind: KindRedirect, Enabled: true, Domains: []string{"old.example.com"},
		RedirectTarget: "https://new.example.com/base", RedirectStatusCode: 301, RedirectPreservePath: true,
		EntrypointIDs: []int64{1},
	}
}

func TestValidateRedirectionHost(t *testing.T) {
	t.Parallel()
	good := redirectHost()
	if err := good.Validate(); err != nil {
		t.Fatalf("good host rejected: %v", err)
	}
	resolver := int64(1)
	withTLS := redirectHost()
	withTLS.ACMEResolverID, withTLS.ForceHTTPS = &resolver, true
	if err := withTLS.Validate(); err != nil {
		t.Fatalf("redirect with certificate and force HTTPS rejected: %v", err)
	}

	for name, tc := range map[string]struct {
		mutate func(*Host)
		field  string
	}{
		"no target":       {func(h *Host) { h.RedirectTarget = "" }, "redirectTarget"},
		"bad target":      {func(h *Host) { h.RedirectTarget = "ftp://x.example" }, "redirectTarget"},
		"own domain":      {func(h *Host) { h.RedirectTarget = "https://old.example.com/other" }, "redirectTarget"},
		"status 303":      {func(h *Host) { h.RedirectStatusCode = 303 }, "redirectStatusCode"},
		"status 307":      {func(h *Host) { h.RedirectStatusCode = 307 }, "redirectStatusCode"},
		"status 0":        {func(h *Host) { h.RedirectStatusCode = 0 }, "redirectStatusCode"},
		"no domains":      {func(h *Host) { h.Domains = nil }, "domains"},
		"bad domain":      {func(h *Host) { h.Domains = []string{"not a domain"} }, "domains"},
		"force no cert":   {func(h *Host) { h.ForceHTTPS = true }, "forceHttps"},
		"hsts":            {func(h *Host) { h.HSTSEnabled = true; h.ACMEResolverID = &resolver }, "hstsEnabled"},
		"both cert kinds": {func(h *Host) { h.ACMEResolverID, h.CustomCertificateID = &resolver, &resolver }, "customCertificateId"},
	} {
		h := redirectHost()
		tc.mutate(&h)
		err := h.Validate()
		ve, ok := err.(*ValidationError)
		if !ok || ve.Field != tc.field {
			t.Errorf("%s: got %v, want a ValidationError on %q", name, err, tc.field)
		}
	}
}

func TestRedirectionHostIgnoresUpstream(t *testing.T) {
	t.Parallel()
	// A Redirection Host has no upstream, so an empty one must not be an error,
	// while a Proxy Host still needs it.
	h := redirectHost()
	if err := h.Validate(); err != nil {
		t.Fatal(err)
	}
	p := proxy()
	p.UpstreamHost = ""
	if err := p.Validate(); err == nil {
		t.Fatal("a Proxy Host without an upstream must stay invalid")
	}
}
