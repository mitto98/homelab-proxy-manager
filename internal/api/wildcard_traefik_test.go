package api

// Slice 4.5: wildcard hosts with the DNS challenge, against a real Traefik
// 3.7.19 started on the Panel's own generated files. It proves that Traefik
// accepts the generated configuration: the static dnsChallenge, the router and
// its tls.domains block. It does not issue anything (real issuance over DNS-01
// is slice 4.6), so the CA is pointed at a closed local port and Traefik's
// certificate attempts fail harmlessly instead of reaching Let's Encrypt.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"

	"github.com/mitto98/homelab-proxy-manager/internal/traefiktest"
)

type apiRouter struct {
	Rule     string `json:"rule"`
	Status   string `json:"status"`
	Priority int    `json:"priority"`
	TLS      *struct {
		CertResolver string `json:"certResolver"`
		Domains      []struct {
			Main string   `json:"main"`
			SANs []string `json:"sans"`
		} `json:"domains"`
	} `json:"tls"`
}

func routerJSON(t *testing.T, tr *traefiktest.Traefik, name string) apiRouter {
	t.Helper()
	raw, err := tr.APIGet("/api/http/routers/" + name)
	if err != nil {
		t.Fatalf("%v\n%s", err, tr.Output())
	}
	var r apiRouter
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	return r
}

// logToStdout drops the generated log.filePath so a test's Traefik logs to
// stdout, where tr.Output() (failure messages, log assertions) can read it.
func logToStdout(doc map[string]any) {
	if l, ok := doc["log"].(map[string]any); ok {
		delete(l, "filePath")
	}
}

// offlineCA gives every resolver a CA that nothing listens on, and logs to stdout.
func offlineCA(t *testing.T, static []byte) string {
	t.Helper()
	var doc map[string]any
	if err := yaml.Unmarshal(static, &doc); err != nil {
		t.Fatal(err)
	}
	logToStdout(doc)
	for _, r := range doc["certificatesResolvers"].(map[string]any) {
		r.(map[string]any)["acme"].(map[string]any)["caServer"] = "https://127.0.0.1:1/directory"
	}
	out, err := yaml.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestWildcardHostLoadsInTraefik(t *testing.T) {
	t.Parallel()
	data := t.TempDir()
	ts, st := newServerAt(t, data)
	c := signedIn(t, ts)
	ports := traefiktest.FreePorts(t, 3)
	usePorts(t, st, ports[0], ports[1], ports[2])

	if res, body := putDNS(t, c, ts.URL, `{"provider":"cloudflare","variables":[{"name":"CF_DNS_API_TOKEN","value":"not-a-real-token"}]}`); res.StatusCode != 200 {
		t.Fatalf("dns settings: %d %s", res.StatusCode, body)
	}
	res := do(t, c, "POST", ts.URL+"/api/acme-resolvers", `{"name":"wild","email":"admin@example.com","challenge":"dns"}`)
	if res.StatusCode != 201 {
		t.Fatalf("create resolver: %d %s", res.StatusCode, bodyOf(t, res))
	}
	resolver := decodeResolver(t, res)
	_, uh, up := upstream(t, "wild")
	create := func(domains string) Host {
		res := do(t, c, "POST", ts.URL+"/api/hosts", fmt.Sprintf(
			`{"entrypointIds":[1],"domains":%s,"upstreamScheme":"http","upstreamHost":%q,"upstreamPort":%d,"acmeResolverId":%d}`, domains, uh, up, resolver.Id))
		if res.StatusCode != 201 {
			t.Fatalf("create host %s: %d %s", domains, res.StatusCode, bodyOf(t, res))
		}
		return decodeHost(t, res)
	}
	both := create(`["*.wild.test","wild.test"]`)
	alone := create(`["*.alone.test"]`)

	// The credentials the Panel wrote are what Traefik gets, as the container's
	// run script and the systemd unit would pass them.
	envFile, err := os.ReadFile(filepath.Join(data, "traefik.env"))
	if err != nil {
		t.Fatal(err)
	}
	var env []string
	for _, line := range strings.Split(string(envFile), "\n") {
		if line != "" && !strings.HasPrefix(line, "#") {
			env = append(env, line)
		}
	}
	if len(env) != 1 || !strings.HasPrefix(env[0], "CF_DNS_API_TOKEN=") {
		t.Fatalf("traefik.env lines: %q", env)
	}
	static, err := os.ReadFile(filepath.Join(data, "traefik.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(static), "dnsChallenge:\n                provider: cloudflare") {
		t.Fatalf("the static config has no dnsChallenge for the provider:\n%s", static)
	}
	tr := traefiktest.Start(t, traefiktest.WithDir(data), traefiktest.WithPorts(ports[0], ports[1], ports[2]),
		traefiktest.WithEnv(env...),
		traefiktest.WithStaticConfig(func(traefiktest.Config) string { return offlineCA(t, static) }))

	for _, h := range []Host{both, alone} {
		tr.WaitForRouter(fmt.Sprintf("host-%d-ep-1-https@file", h.Id), reloadTimeout)
	}
	// A host with exact and wildcard domains has a second router pair for the
	// wildcard, so that other hosts' exact domains can win over it.
	tr.WaitForRouter(fmt.Sprintf("host-%d-ep-1-wildcard-https@file", both.Id), reloadTimeout)

	// The shape is what the spec says: the domains list is inside each router's
	// tls block, and the wildcard and its apex are one request.
	for name, want := range map[string]struct {
		rule     string
		priority int
	}{
		"https":          {"Host(`wild.test`)", len("Host(`wild.test`)")}, // Traefik's default
		"wildcard-https": {"Host(`*.wild.test`)", 2},
	} {
		r := routerJSON(t, tr, fmt.Sprintf("host-%d-ep-1-%s@file", both.Id, name))
		if r.Status != "enabled" || r.Rule != want.rule || r.Priority != want.priority {
			t.Errorf("%s router: %+v", name, r)
		}
		if r.TLS == nil || r.TLS.CertResolver != fmt.Sprintf("resolver-%d", resolver.Id) || len(r.TLS.Domains) != 1 ||
			r.TLS.Domains[0].Main != "*.wild.test" || !reflect.DeepEqual(r.TLS.Domains[0].SANs, []string{"wild.test"}) {
			t.Errorf("%s: tls block Traefik loaded: %+v", name, r.TLS)
		}
	}
	r := routerJSON(t, tr, fmt.Sprintf("host-%d-ep-1-https@file", alone.Id))
	if r.TLS == nil || len(r.TLS.Domains) != 1 || r.TLS.Domains[0].Main != "*.alone.test" || len(r.TLS.Domains[0].SANs) != 0 {
		t.Errorf("wildcard without apex: %+v", r.TLS)
	}
	// The plain-HTTP routers of a wildcard host have no tls block.
	for _, name := range []string{"http", "wildcard-http"} {
		if r := routerJSON(t, tr, fmt.Sprintf("host-%d-ep-1-%s@file", both.Id, name)); r.TLS != nil {
			t.Errorf("the web router has a tls block: %+v", r.TLS)
		}
	}
	// The DNS provider was constructed from the environment: with a missing
	// variable Traefik would log this and leave the resolver unusable.
	if strings.Contains(tr.Output(), "credentials information are missing") {
		t.Errorf("Traefik could not create the DNS provider:\n%s", tr.Output())
	}

	// The research left open whether the apex can be a second "domains" item of
	// the same router instead of a SAN. Traefik loads it (this does not show what
	// it would issue, which needs 4.6): recorded in docs/architecture.md 7.5.
	tr.WriteDynamic("zz-experiment", fmt.Sprintf("http:\n  routers:\n    two-items:\n      rule: Host(`*.two.test`) || Host(`two.test`)\n"+
		"      entryPoints: [ep-1-websecure]\n      service: noop@internal\n      tls:\n        certResolver: resolver-%d\n"+
		"        domains:\n          - main: '*.two.test'\n          - main: two.test\n", resolver.Id))
	tr.WaitForRouter("two-items@file", reloadTimeout)
	if r := routerJSON(t, tr, "two-items@file"); r.TLS == nil || len(r.TLS.Domains) != 2 {
		t.Errorf("two domains items: %+v", r.TLS)
	}
}
