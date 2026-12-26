package api

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func wildcardHost(domains string, resolver int64) string {
	return fmt.Sprintf(`{"entrypointIds":[1],"domains":%s,"upstreamScheme":"http","upstreamHost":"nas","upstreamPort":80,"acmeResolverId":%d}`, domains, resolver)
}

// The whole flow through the API: no DNS challenge without a provider, a
// wildcard only on a dns resolver, the generated files, and the locks.
func TestWildcardThroughTheAPI(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	ts, _ := newServerAt(t, data)
	c := signedIn(t, ts)
	resolvers := ts.URL + "/api/acme-resolvers"
	dnsBody := `{"name":"dns","email":"a@example.com","challenge":"dns"}`

	// 1. A dns resolver needs a provider.
	res := do(t, c, "POST", resolvers, dnsBody)
	if res.StatusCode != 400 {
		t.Fatalf("dns resolver without a provider: %d", res.StatusCode)
	}
	if e := decodeError(t, res); e.Field == nil || *e.Field != "challenge" || !strings.Contains(e.Error, "DNS provider") {
		t.Errorf("error: %+v", e)
	}
	if res, body := putDNS(t, c, ts.URL, `{"provider":"cloudflare","variables":[{"name":"CF_DNS_API_TOKEN","value":"tok"}]}`); res.StatusCode != 200 {
		t.Fatalf("dns settings: %d %s", res.StatusCode, body)
	}
	res = do(t, c, "POST", resolvers, dnsBody)
	if res.StatusCode != 201 {
		t.Fatalf("dns resolver with a provider: %d %s", res.StatusCode, bodyOf(t, res))
	}
	if !restarted(t, res) {
		t.Error("a new resolver changes traefik.yml and must restart Traefik")
	}
	dns := decodeResolver(t, res)
	if string(dns.Challenge) != "dns" {
		t.Errorf("challenge: %q", dns.Challenge)
	}
	static, _ := os.ReadFile(filepath.Join(data, "traefik.yml"))
	if !strings.Contains(string(static), "dnsChallenge:\n                provider: cloudflare") {
		t.Errorf("traefik.yml:\n%s", static)
	}

	// 2. A wildcard host needs it.
	http := decodeResolver(t, do(t, c, "POST", resolvers, goodResolver))
	hosts := ts.URL + "/api/hosts"
	for name, body := range map[string]string{
		"no resolver":        `{"entrypointIds":[1],"domains":["*.example.com"],"upstreamScheme":"http","upstreamHost":"nas","upstreamPort":80}`,
		"http resolver":      wildcardHost(`["*.example.com"]`, http.Id),
		"two stars":          wildcardHost(`["*.*.example.com"]`, dns.Id),
		"star in the middle": wildcardHost(`["a.*.example.com"]`, dns.Id),
		"wildcard on a tld":  wildcardHost(`["*.com"]`, dns.Id),
	} {
		res := do(t, c, "POST", hosts, body)
		if res.StatusCode != 400 {
			t.Errorf("%s: status %d, want 400", name, res.StatusCode)
			continue
		}
		if e := decodeError(t, res); e.Field == nil || *e.Field != "domains" {
			t.Errorf("%s: %+v, want field domains", name, e)
		}
	}
	res = do(t, c, "POST", hosts, wildcardHost(`["*.Example.com","example.com"]`, dns.Id))
	if res.StatusCode != 201 {
		t.Fatalf("wildcard host: %d %s", res.StatusCode, bodyOf(t, res))
	}
	if restarted(t, res) {
		t.Error("a host change must never restart Traefik")
	}
	host := decodeHost(t, res)
	if strings.Join(host.Domains, ",") != "*.example.com,example.com" {
		t.Errorf("domains: %v", host.Domains)
	}
	dyn, _ := os.ReadFile(filepath.Join(data, "dynamic", "panel.yml"))
	for _, want := range []string{"rule: Host(`example.com`)", "rule: Host(`*.example.com`)", "priority: 2", "main: '*.example.com'", "- example.com"} {
		if !strings.Contains(string(dyn), want) {
			t.Errorf("panel.yml lacks %q:\n%s", want, dyn)
		}
	}
	if strings.Contains(string(dyn), "\ntls:") {
		t.Errorf("panel.yml has a top-level tls section:\n%s", dyn)
	}

	// 3. The locks.
	url := fmt.Sprintf("%s/%d", resolvers, dns.Id)
	res = do(t, c, "PUT", url, `{"name":"dns","email":"a@example.com","challenge":"http"}`)
	if res.StatusCode != 409 {
		t.Fatalf("leaving dns under a wildcard host: %d %s", res.StatusCode, bodyOf(t, res))
	}
	if e := decodeError(t, res); e.Field == nil || *e.Field != "challenge" || !strings.Contains(e.Error, "*.example.com") {
		t.Errorf("409 body: %+v", e)
	}
	if res := do(t, c, "PUT", url, `{"name":"renamed","email":"b@example.com","challenge":"dns","useStaging":true}`); res.StatusCode != 200 {
		t.Errorf("editing the other fields: %d", res.StatusCode)
	}
	res, body := putDNS(t, c, ts.URL, `{"provider":"","variables":[]}`)
	if res.StatusCode != 400 || !strings.Contains(body, "provider") {
		t.Errorf("clearing the provider under a dns resolver: %d %s", res.StatusCode, body)
	}
	// Switching provider is allowed.
	if res, body := putDNS(t, c, ts.URL, `{"provider":"hetzner","variables":[{"name":"HETZNER_API_KEY","value":"k"}]}`); res.StatusCode != 200 {
		t.Errorf("switching the provider: %d %s", res.StatusCode, body)
	}
	static, _ = os.ReadFile(filepath.Join(data, "traefik.yml"))
	if !strings.Contains(string(static), "provider: hetzner") || strings.Contains(string(static), "cloudflare") {
		t.Errorf("traefik.yml after switching provider:\n%s", static)
	}
}
