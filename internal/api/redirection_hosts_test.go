package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const goodRedirect = `{"entrypointIds":[1],"domains":["Old.Example.com","www.old.example.com"],"redirectTarget":"https://new.example.com/base/"}`

func decodeRedirect(t *testing.T, res *http.Response) RedirectionHost {
	t.Helper()
	var h RedirectionHost
	if err := json.NewDecoder(res.Body).Decode(&h); err != nil {
		t.Fatalf("decode redirection host: %v", err)
	}
	return h
}

func TestRedirectionHostsCRUD(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	ts, _ := newServerAt(t, data)
	c := signedIn(t, ts)

	res := do(t, c, "GET", ts.URL+"/api/redirection-hosts", "")
	var empty []RedirectionHost
	if err := json.NewDecoder(res.Body).Decode(&empty); res.StatusCode != 200 || err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("an empty list must be [] (not null): %d %v %v", res.StatusCode, empty, err)
	}

	// Create: defaults are enabled, 301, path preserved, no certificate.
	res = do(t, c, "POST", ts.URL+"/api/redirection-hosts", goodRedirect)
	if res.StatusCode != 201 {
		t.Fatalf("create: %d %+v", res.StatusCode, decodeError(t, res))
	}
	h := decodeRedirect(t, res)
	if h.Id == 0 || h.Kind != "redirect" || !h.Enabled || h.RedirectStatusCode != 301 || !h.RedirectPreservePath ||
		h.RedirectTarget != "https://new.example.com/base/" || h.AcmeResolverId != nil || h.ForceHttps ||
		strings.Join(h.Domains, ",") != "old.example.com,www.old.example.com" {
		t.Fatalf("created: %+v", h)
	}

	// The file is written, and holds the redirect.
	dyn, err := os.ReadFile(filepath.Join(data, "dynamic", "panel.yml"))
	if err != nil || !strings.Contains(string(dyn), "redirectRegex") || !strings.Contains(string(dyn), "https://new.example.com/base${1}") {
		t.Fatalf("panel.yml: %v\n%s", err, dyn)
	}

	// Read.
	url := fmt.Sprintf("%s/api/redirection-hosts/%d", ts.URL, h.Id)
	if got := decodeRedirect(t, do(t, c, "GET", url, "")); got.Id != h.Id || got.RedirectTarget != h.RedirectTarget {
		t.Errorf("get: %+v", got)
	}

	// Update: 302, no path preservation, disabled.
	res = do(t, c, "PUT", url, `{"entrypointIds":[1],"domains":["old.example.com"],"redirectTarget":"http://other.example:8080","redirectStatusCode":302,"redirectPreservePath":false,"enabled":false}`)
	if res.StatusCode != 200 {
		t.Fatalf("update: %d %+v", res.StatusCode, decodeError(t, res))
	}
	u := decodeRedirect(t, res)
	if u.Enabled || u.RedirectStatusCode != 302 || u.RedirectPreservePath || u.RedirectTarget != "http://other.example:8080" || len(u.Domains) != 1 {
		t.Errorf("updated: %+v", u)
	}
	dyn, _ = os.ReadFile(filepath.Join(data, "dynamic", "panel.yml"))
	if strings.Contains(string(dyn), "other.example") {
		t.Errorf("a disabled host is in panel.yml:\n%s", dyn)
	}

	if list := listRedirects(t, c, ts.URL); len(list) != 1 || list[0].Id != h.Id {
		t.Errorf("list: %+v", list)
	}

	// Delete.
	if got := do(t, c, "DELETE", url, "").StatusCode; got != 204 {
		t.Fatalf("delete: %d", got)
	}
	if got := do(t, c, "GET", url, "").StatusCode; got != 404 {
		t.Errorf("get after delete: %d", got)
	}
}

func listRedirects(t *testing.T, c *http.Client, base string) []RedirectionHost {
	t.Helper()
	var out []RedirectionHost
	if err := json.NewDecoder(do(t, c, "GET", base+"/api/redirection-hosts", "").Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRedirectionHostValidationErrors(t *testing.T) {
	ts := newServer(t)
	c := signedIn(t, ts)
	for name, tc := range map[string]struct {
		body  string
		field string
	}{
		"no target":        {`{"entrypointIds":[1],"domains":["a.example.com"]}`, ""}, // required property: the contract validator answers
		"empty target":     {`{"entrypointIds":[1],"domains":["a.example.com"],"redirectTarget":""}`, "redirectTarget"},
		"ftp target":       {`{"entrypointIds":[1],"domains":["a.example.com"],"redirectTarget":"ftp://x.example"}`, "redirectTarget"},
		"relative target":  {`{"entrypointIds":[1],"domains":["a.example.com"],"redirectTarget":"/x"}`, "redirectTarget"},
		"query in target":  {`{"entrypointIds":[1],"domains":["a.example.com"],"redirectTarget":"https://x.example/?a=1"}`, "redirectTarget"},
		"fragment":         {`{"entrypointIds":[1],"domains":["a.example.com"],"redirectTarget":"https://x.example/#a"}`, "redirectTarget"},
		"credentials":      {`{"entrypointIds":[1],"domains":["a.example.com"],"redirectTarget":"https://u:p@x.example"}`, "redirectTarget"},
		"own domain":       {`{"entrypointIds":[1],"domains":["a.example.com"],"redirectTarget":"https://A.example.com/x"}`, "redirectTarget"},
		"status 303":       {`{"entrypointIds":[1],"domains":["a.example.com"],"redirectTarget":"https://x.example","redirectStatusCode":303}`, ""},
		"no domains":       {`{"entrypointIds":[1],"domains":[],"redirectTarget":"https://x.example"}`, ""},
		"bad domain":       {`{"entrypointIds":[1],"domains":["a b"],"redirectTarget":"https://x.example"}`, "domains"},
		"force no cert":    {`{"entrypointIds":[1],"domains":["a.example.com"],"redirectTarget":"https://x.example","forceHttps":true}`, "forceHttps"},
		"unknown resolver": {`{"entrypointIds":[1],"domains":["a.example.com"],"redirectTarget":"https://x.example","acmeResolverId":99}`, "acmeResolverId"},
	} {
		res := do(t, c, "POST", ts.URL+"/api/redirection-hosts", tc.body)
		if res.StatusCode != 400 {
			t.Errorf("%s: %d, want 400", name, res.StatusCode)
			continue
		}
		e := decodeError(t, res)
		if tc.field != "" && (e.Field == nil || *e.Field != tc.field) {
			t.Errorf("%s: error %+v, want field %q", name, e, tc.field)
		}
	}
	if list := listRedirects(t, c, ts.URL); len(list) != 0 {
		t.Errorf("refused creates stored %d hosts", len(list))
	}
}

// Domains are unique across both kinds, and an id belongs to one kind only.
func TestRedirectionAndProxyHostsAreSeparate(t *testing.T) {
	ts := newServer(t)
	c := signedIn(t, ts)
	p := decodeHost(t, do(t, c, "POST", ts.URL+"/api/hosts", goodHost))
	r := decodeRedirect(t, do(t, c, "POST", ts.URL+"/api/redirection-hosts",
		`{"entrypointIds":[1],"domains":["r.example.com"],"redirectTarget":"https://x.example"}`))

	// A domain of a Proxy Host cannot be redirected, and the other way round.
	res := do(t, c, "POST", ts.URL+"/api/redirection-hosts", `{"entrypointIds":[1],"domains":["WWW.example.com"],"redirectTarget":"https://x.example"}`)
	if res.StatusCode != 409 {
		t.Fatalf("redirect over a proxied domain: %d", res.StatusCode)
	}
	if e := decodeError(t, res); !strings.Contains(e.Error, "www.example.com") || e.Field == nil || *e.Field != "domains" {
		t.Errorf("conflict must name the domain and field: %+v", e)
	}
	res = do(t, c, "POST", ts.URL+"/api/hosts",
		`{"entrypointIds":[1],"domains":["r.example.com"],"upstreamScheme":"http","upstreamHost":"nas","upstreamPort":80}`)
	if res.StatusCode != 409 {
		t.Fatalf("proxy over a redirected domain: %d", res.StatusCode)
	}
	if got := do(t, c, "PUT", fmt.Sprintf("%s/api/redirection-hosts/%d", ts.URL, r.Id),
		`{"entrypointIds":[1],"domains":["r.example.com","app.example.com"],"redirectTarget":"https://x.example"}`).StatusCode; got != 409 {
		t.Errorf("update onto a proxied domain: %d", got)
	}

	// Lists hold one kind each.
	if hosts := listHosts(t, c, ts); len(hosts) != 1 || hosts[0].Id != p.Id || hosts[0].Kind != "proxy" {
		t.Errorf("GET /hosts: %+v", hosts)
	}
	if rs := listRedirects(t, c, ts.URL); len(rs) != 1 || rs[0].Id != r.Id {
		t.Errorf("GET /redirection-hosts: %+v", rs)
	}

	// An id of the other kind is unknown on every operation, and nothing changes.
	for _, tc := range []struct{ method, path, body string }{
		{"GET", fmt.Sprintf("/api/hosts/%d", r.Id), ""},
		{"PUT", fmt.Sprintf("/api/hosts/%d", r.Id), goodHost},
		{"DELETE", fmt.Sprintf("/api/hosts/%d", r.Id), ""},
		{"GET", fmt.Sprintf("/api/redirection-hosts/%d", p.Id), ""},
		{"PUT", fmt.Sprintf("/api/redirection-hosts/%d", p.Id), goodRedirect},
		{"DELETE", fmt.Sprintf("/api/redirection-hosts/%d", p.Id), ""},
	} {
		if got := do(t, c, tc.method, ts.URL+tc.path, tc.body).StatusCode; got != 404 {
			t.Errorf("%s %s: %d, want 404", tc.method, tc.path, got)
		}
	}
	if len(listHosts(t, c, ts)) != 1 || len(listRedirects(t, c, ts.URL)) != 1 {
		t.Error("a cross-kind request changed something")
	}

	// Status covers both kinds, in id order.
	var sts []HostStatus
	if err := json.NewDecoder(do(t, c, "GET", ts.URL+"/api/hosts/status", "").Body).Decode(&sts); err != nil {
		t.Fatal(err)
	}
	if len(sts) != 2 || sts[0].HostId != p.Id || sts[1].HostId != r.Id {
		t.Errorf("statuses: %+v", sts)
	}
	if got := do(t, c, "GET", fmt.Sprintf("%s/api/hosts/%d/status", ts.URL, r.Id), "").StatusCode; got != 200 {
		t.Errorf("status of a Redirection Host: %d", got)
	}
}

func TestRedirectionHostLoopIsRefused(t *testing.T) {
	ts := newServer(t)
	c := signedIn(t, ts)
	if got := do(t, c, "POST", ts.URL+"/api/redirection-hosts",
		`{"entrypointIds":[1],"domains":["a.example.com"],"redirectTarget":"https://b.example.com"}`).StatusCode; got != 201 {
		t.Fatalf("first: %d", got)
	}
	res := do(t, c, "POST", ts.URL+"/api/redirection-hosts",
		`{"entrypointIds":[1],"domains":["b.example.com"],"redirectTarget":"https://a.example.com/x"}`)
	if res.StatusCode != 400 {
		t.Fatalf("loop: %d", res.StatusCode)
	}
	if e := decodeError(t, res); e.Field == nil || *e.Field != "redirectTarget" {
		t.Errorf("loop error: %+v", e)
	}
}

// A target with a template action must reach neither the file nor Traefik's
// template engine: the path is percent-encoded and nothing with "{{" is written.
func TestRedirectTargetTemplateIsNeutralised(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	ts, _ := newServerAt(t, data)
	c := signedIn(t, ts)
	res := do(t, c, "POST", ts.URL+"/api/redirection-hosts",
		`{"entrypointIds":[1],"domains":["a.example.com"],"redirectTarget":"https://x.example/{{ env \"HOME\" }}"}`)
	// The space is refused outright ...
	if res.StatusCode != 400 {
		t.Fatalf("target with spaces: %d", res.StatusCode)
	}
	// ... and braces alone are encoded.
	res = do(t, c, "POST", ts.URL+"/api/redirection-hosts",
		`{"entrypointIds":[1],"domains":["a.example.com"],"redirectTarget":"https://x.example/{{env}}"}`)
	if res.StatusCode != 201 {
		t.Fatalf("braces: %d", res.StatusCode)
	}
	dyn, _ := os.ReadFile(filepath.Join(data, "dynamic", "panel.yml"))
	if strings.Contains(string(dyn), "{{") || !strings.Contains(string(dyn), "%7B%7Benv%7D%7D") {
		t.Errorf("panel.yml:\n%s", dyn)
	}
}
