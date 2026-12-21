package api

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func hostWith(domain, extra string) string {
	return fmt.Sprintf(`{"entrypointIds":[1],"domains":[%q],"upstreamScheme":"http","upstreamHost":"192.168.1.20","upstreamPort":8080%s}`, domain, extra)
}

func TestHostTLSOptionsRoundTrip(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	ts, _ := newServerAt(t, data)
	c := signedIn(t, ts)
	r := decodeResolver(t, do(t, c, "POST", ts.URL+"/api/acme-resolvers", goodResolver))

	// Without the new fields a host has no certificate and every option off.
	plain := decodeHost(t, do(t, c, "POST", ts.URL+"/api/hosts", goodHost))
	if plain.AcmeResolverId != nil || plain.ForceHttps || plain.HstsEnabled || plain.HstsIncludeSubdomains {
		t.Errorf("defaults: %+v", plain)
	}

	body := hostWith("secure.example.com", fmt.Sprintf(`,"acmeResolverId":%d,"forceHttps":true,"hstsEnabled":true,"hstsIncludeSubdomains":true`, r.Id))
	res := do(t, c, "POST", ts.URL+"/api/hosts", body)
	if res.StatusCode != 201 {
		t.Fatalf("create: %d", res.StatusCode)
	}
	if restarted(t, res) {
		t.Error("a host change must never restart Traefik")
	}
	h := decodeHost(t, res)
	if h.AcmeResolverId == nil || *h.AcmeResolverId != r.Id || !h.ForceHttps || !h.HstsEnabled || !h.HstsIncludeSubdomains {
		t.Fatalf("created: %+v", h)
	}
	url := fmt.Sprintf("%s/api/hosts/%d", ts.URL, h.Id)
	if got := decodeHost(t, do(t, c, "GET", url, "")); !reflect.DeepEqual(got, h) {
		t.Errorf("get differs from create:\n got  %+v\n want %+v", got, h)
	}
	var listed []Host
	for _, x := range listHosts(t, c, ts) {
		if x.Id == h.Id {
			listed = append(listed, x)
		}
	}
	if len(listed) != 1 || !reflect.DeepEqual(listed[0], h) {
		t.Errorf("GET /hosts: %+v", listed)
	}

	// The generated file has the routers.
	dyn, err := os.ReadFile(filepath.Join(data, "dynamic", "panel.yml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{fmt.Sprintf("host-%d-ep-1-https:", h.Id), fmt.Sprintf("certResolver: resolver-%d", r.Id),
		"ep-1-redirect-https:", fmt.Sprintf("host-%d-hsts:", h.Id)} {
		if !strings.Contains(string(dyn), want) {
			t.Errorf("panel.yml lacks %q:\n%s", want, dyn)
		}
	}

	// PUT with null and false clears everything.
	res = do(t, c, "PUT", url, hostWith("secure.example.com", `,"acmeResolverId":null,"forceHttps":false,"hstsEnabled":false`))
	if res.StatusCode != 200 || restarted(t, res) {
		t.Fatalf("clear: %d", res.StatusCode)
	}
	if h = decodeHost(t, res); h.AcmeResolverId != nil || h.ForceHttps || h.HstsEnabled || h.HstsIncludeSubdomains {
		t.Errorf("cleared host: %+v", h)
	}
	dyn, _ = os.ReadFile(filepath.Join(data, "dynamic", "panel.yml"))
	if strings.Contains(string(dyn), "-https:") {
		t.Errorf("panel.yml still has an https router:\n%s", dyn)
	}
}

func TestHostTLSValidationErrors(t *testing.T) {
	ts := newServer(t)
	c := signedIn(t, ts)
	r := decodeResolver(t, do(t, c, "POST", ts.URL+"/api/acme-resolvers", goodResolver))
	withR := func(rest string) string { return fmt.Sprintf(`,"acmeResolverId":%d%s`, r.Id, rest) }
	for name, tc := range map[string]struct{ extra, field string }{
		"force https without certificate":   {`,"forceHttps":true`, "forceHttps"},
		"hsts without certificate":          {`,"hstsEnabled":true`, "hstsEnabled"},
		"subdomains without hsts":           {withR(`,"hstsIncludeSubdomains":true`), "hstsIncludeSubdomains"},
		"subdomains with neither":           {`,"hstsIncludeSubdomains":true`, "hstsIncludeSubdomains"},
		"force https with null certificate": {`,"acmeResolverId":null,"forceHttps":true`, "forceHttps"},
		"unknown resolver":                  {`,"acmeResolverId":9999`, "acmeResolverId"},
		"unknown resolver with force":       {`,"acmeResolverId":9999,"forceHttps":true`, "acmeResolverId"},
		"resolver id zero":                  {`,"acmeResolverId":0`, "acmeResolverId"},
		"resolver id negative":              {`,"acmeResolverId":-1`, "acmeResolverId"},
	} {
		for _, call := range []struct{ method, path string }{{"POST", "/api/hosts"}, {"PUT", "/api/hosts/1"}} {
			t.Run(name+" "+call.method, func(t *testing.T) {
				if call.method == "PUT" {
					do(t, c, "POST", ts.URL+"/api/hosts", hostWith("seed.example.com", "")) // so id 1 exists
				}
				res := do(t, c, call.method, ts.URL+call.path, hostWith("a.example.com", tc.extra))
				if res.StatusCode != 400 {
					t.Fatalf("status %d, want 400", res.StatusCode)
				}
				e := decodeError(t, res)
				if e.Field == nil || *e.Field != tc.field {
					t.Errorf("field %v, want %q (message %q)", e.Field, tc.field, e.Error)
				}
				if !strings.Contains(strings.ToLower(e.Error), strings.ToLower(map[string]string{
					"forceHttps": "force https", "hstsEnabled": "hsts", "hstsIncludeSubdomains": "subdomains", "acmeResolverId": "resolver",
				}[tc.field])) {
					t.Errorf("the message should name the field: %q", e.Error)
				}
			})
		}
	}
	// A wildcard stays refused on a resolver that does not use the DNS challenge.
	res := do(t, c, "POST", ts.URL+"/api/hosts", fmt.Sprintf(`{"entrypointIds":[1],"domains":["*.example.com"],"upstreamScheme":"http","upstreamHost":"nas","upstreamPort":80,"acmeResolverId":%d}`, r.Id))
	if res.StatusCode != 400 {
		t.Errorf("wildcard: %d", res.StatusCode)
	}
	// Nothing was stored by any rejected request except the PUT seeds.
	for _, h := range listHosts(t, c, ts) {
		if h.Domains[0] != "seed.example.com" {
			t.Errorf("a rejected request stored %v", h.Domains)
		}
	}
}

// The resolver in use is protected, with real data now: the 409 names the
// domain of the host that uses it, and goes away when the host does.
func TestDeleteResolverUsedByHostIs409(t *testing.T) {
	ts := newServer(t)
	c := signedIn(t, ts)
	r := decodeResolver(t, do(t, c, "POST", ts.URL+"/api/acme-resolvers", goodResolver))
	free := decodeResolver(t, do(t, c, "POST", ts.URL+"/api/acme-resolvers", `{"name":"Spare","email":"a@example.com","challenge":"tls"}`))
	h := decodeHost(t, do(t, c, "POST", ts.URL+"/api/hosts", hostWith("used.example.com", fmt.Sprintf(`,"acmeResolverId":%d`, r.Id))))
	decodeHost(t, do(t, c, "POST", ts.URL+"/api/hosts", hostWith("also.example.com", fmt.Sprintf(`,"acmeResolverId":%d`, r.Id))))

	url := fmt.Sprintf("%s/api/acme-resolvers/%d", ts.URL, r.Id)
	res := do(t, c, "DELETE", url, "")
	if res.StatusCode != 409 {
		t.Fatalf("status %d, want 409", res.StatusCode)
	}
	var body ResolverInUse
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(body.Domains, []string{"used.example.com", "also.example.com"}) {
		t.Errorf("domains = %v", body.Domains)
	}
	if got := do(t, c, "DELETE", fmt.Sprintf("%s/api/acme-resolvers/%d", ts.URL, free.Id), "").StatusCode; got != 204 {
		t.Errorf("an unused resolver: %d", got)
	}

	// Repointing or deleting the hosts frees it.
	do(t, c, "DELETE", fmt.Sprintf("%s/api/hosts/%d", ts.URL, h.Id), "")
	if got := do(t, c, "DELETE", url, "").StatusCode; got != 409 {
		t.Errorf("one host still uses it: %d", got)
	}
	for _, x := range listHosts(t, c, ts) {
		do(t, c, "DELETE", fmt.Sprintf("%s/api/hosts/%d", ts.URL, x.Id), "")
	}
	if got := do(t, c, "DELETE", url, "").StatusCode; got != 204 {
		t.Errorf("no host uses it any more: %d", got)
	}
}
