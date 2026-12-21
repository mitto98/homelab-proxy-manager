package render_test

// Slice 3.2: a real Traefik 3.7.19 loads the Panel's GENERATED static config
// (with ACME resolvers) and the GENERATED dynamic config of hosts with HTTPS
// options, and serves redirects and HSTS as designed. Real certificate issuance
// is slice 3.3; until a certificate exists Traefik serves its default
// certificate, which is enough for header and redirect assertions (the client
// skips verification).
//
// The tests skip when the Traefik binary cannot be obtained and fail with
// HPM_REQUIRE_TRAEFIK=1 (see internal/traefiktest).

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v4"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/render"
	"github.com/mitto98/homelab-proxy-manager/internal/traefiktest"
)

const liveTimeout = 30 * time.Second // Traefik applies file changes after a 2 s throttle

// unreachableCA is where the resolvers' ACME client is pointed so that no test
// ever talks to Let's Encrypt. Nothing listens on port 1; Traefik logs that it
// cannot register an account and keeps running, which is what slice 3.3 will
// replace with a real ACME server (Pebble).
const unreachableCA = "https://127.0.0.1:1/dir"

func liveResolvers() []model.Resolver {
	return []model.Resolver{
		{ID: 1, Name: "http", Email: "admin@example.com", Challenge: model.ChallengeHTTP},
		{ID: 2, Name: "alpn", Email: "admin@example.com", Challenge: model.ChallengeTLS, UseStaging: true},
	}
}

func liveHost(id int64, domain string, port int, rid int64, force, hsts, sub bool) model.Host {
	h := model.Host{ID: id, Kind: model.KindProxy, Enabled: true, Domains: []string{domain},
		UpstreamScheme: "http", UpstreamHost: "127.0.0.1", UpstreamPort: port, EntrypointIDs: []int64{1}}
	if rid != 0 {
		h.ACMEResolverID = &rid
		h.ForceHTTPS, h.HSTSEnabled, h.HSTSIncludeSubdomains = force, hsts, sub
	}
	return h
}

// startPanelTraefik starts Traefik on the Panel-generated static config (the
// only edit: every resolver's caServer is replaced by unreachableCA) and returns
// the entrypoint it listens on: entrypoint 1, on the harness's ports.
func startPanelTraefik(t *testing.T) (*traefiktest.Traefik, model.Entrypoint, string) {
	t.Helper()
	var ep model.Entrypoint
	acme := filepath.Join(t.TempDir(), "acme.json")
	tr := traefiktest.Start(t, traefiktest.WithStaticConfig(func(c traefiktest.Config) string {
		httpPort := c.HTTPPort
		ep = model.Entrypoint{ID: 1, Name: "default", HTTPPort: &httpPort, HTTPSPort: c.HTTPSPort}
		m := render.Build(render.Input{Settings: model.Settings{APIPort: c.APIPort}, Entrypoints: []model.Entrypoint{ep},
			Resolvers:  liveResolvers(),
			DynamicDir: c.DynamicDir, ACMEStorage: acme})
		if err := m.Validate(); err != nil {
			t.Fatal(err)
		}
		b, err := m.StaticYAML()
		if err != nil {
			t.Fatal(err)
		}
		// Re-read the generated YAML generically so only caServer changes.
		var doc map[string]any
		if err := yaml.Unmarshal(b, &doc); err != nil {
			t.Fatal(err)
		}
		for _, r := range doc["certificatesResolvers"].(map[string]any) {
			r.(map[string]any)["acme"].(map[string]any)["caServer"] = unreachableCA
		}
		out, err := yaml.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}))
	return tr, ep, acme
}

func upstreamServer(t *testing.T) int {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "upstream host=%s path=%s", r.Host, r.URL.RequestURI())
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	p, _ := strconv.Atoi(u.Port())
	return p
}

// get sends one request that is not followed. https dials the websecure
// entrypoint with SNI host and skips certificate verification.
func get(t *testing.T, tr *traefiktest.Traefik, https bool, host, uri string) (*http.Response, string) {
	t.Helper()
	addr, scheme := tr.HTTPAddr(), "http"
	if https {
		addr, scheme = tr.HTTPSAddr(), "https"
	}
	req, err := http.NewRequest(http.MethodGet, scheme+"://"+addr+uri, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = host
	c := &http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{DisableKeepAlives: true,
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true, ServerName: host, MinVersion: tls.VersionTLS12}},
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("GET %s %s: %v", scheme, host+uri, err)
	}
	defer resp.Body.Close()
	var sb strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		sb.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return resp, sb.String()
}

// waitFor polls until the answer satisfies ok, so tests wait on behaviour.
func waitFor(t *testing.T, tr *traefiktest.Traefik, https bool, host, uri string, ok func(*http.Response, string) bool) (*http.Response, string) {
	t.Helper()
	deadline := time.Now().Add(liveTimeout)
	for {
		resp, body := get(t, tr, https, host, uri)
		if ok(resp, body) {
			return resp, body
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s %s: status %d, headers %v, body %q\ntraefik output:\n%s", host, uri, resp.StatusCode, resp.Header, body, tr.Output())
		}
		time.Sleep(100 * time.Millisecond)
	}
}

type apiItem struct {
	Name   string   `json:"name"`
	Status string   `json:"status"`
	Type   string   `json:"type"`
	Errors []string `json:"error"`
}

func apiList(t *testing.T, tr *traefiktest.Traefik, path string) map[string]apiItem {
	t.Helper()
	body, err := tr.APIGet(path + "?per_page=1000")
	if err != nil {
		t.Fatal(err)
	}
	var items []apiItem
	if err := json.Unmarshal([]byte(body), &items); err != nil {
		t.Fatal(err)
	}
	out := map[string]apiItem{}
	for _, it := range items {
		out[it.Name] = it
	}
	return out
}

func mustEnabled(t *testing.T, items map[string]apiItem, names ...string) {
	t.Helper()
	for _, n := range names {
		it, ok := items[n]
		if !ok {
			t.Errorf("%s is not listed", n)
		} else if it.Status != "enabled" || len(it.Errors) > 0 {
			t.Errorf("%s: status %q, errors %v", n, it.Status, it.Errors)
		}
	}
}

func TestPanelTLSConfigLoadsInTraefik(t *testing.T) {
	tr, ep, _ := startPanelTraefik(t)
	port := upstreamServer(t)
	hosts := []model.Host{
		liveHost(1, "force.test", port, 1, true, true, true),   // force + HSTS with subdomains, HTTP-01 resolver
		liveHost(2, "cert.test", port, 1, false, false, false), // certificate only
		liveHost(3, "hsts.test", port, 2, false, true, false),  // HSTS only, TLS-ALPN resolver
		liveHost(4, "plain.test", port, 0, false, false, false),
		liveHost(5, "alpn-force.test", port, 2, true, false, false),
	}
	m := render.Build(render.Input{Settings: model.DefaultSettings(), Entrypoints: []model.Entrypoint{ep}, Hosts: hosts, Resolvers: liveResolvers(),
		DynamicDir: tr.DynamicDir(), ACMEStorage: "/unused/acme.json"})
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	b, err := m.DynamicYAML()
	if err != nil {
		t.Fatal(err)
	}
	tr.WriteDynamic("panel", string(b))

	// Everything the Panel rendered is loaded and enabled, without errors.
	tr.WaitForRouter("host-1-ep-1-https@file", liveTimeout)
	tr.WaitForRouter("host-5-ep-1-http@file", liveTimeout)
	routers := apiList(t, tr, "/api/http/routers")
	mustEnabled(t, routers, "host-1-ep-1-http@file", "host-1-ep-1-https@file", "host-2-ep-1-http@file", "host-2-ep-1-https@file",
		"host-3-ep-1-http@file", "host-3-ep-1-https@file", "host-4-ep-1-http@file", "host-5-ep-1-http@file", "host-5-ep-1-https@file")
	if _, ok := routers["host-4-ep-1-https@file"]; ok {
		t.Error("a host without a certificate got a websecure router")
	}
	mws := apiList(t, tr, "/api/http/middlewares")
	// The redirect to HTTPS is the entrypoint's, shared by hosts 1 and 5.
	mustEnabled(t, mws, "ep-1-redirect-https@file", "host-1-hsts@file", "host-3-hsts@file")
	if mws["ep-1-redirect-https@file"].Type != "redirectscheme" || mws["host-1-hsts@file"].Type != "headers" {
		t.Errorf("middleware types: %+v", mws)
	}
	for _, name := range []string{"host-2-hsts@file", "host-4-hsts@file"} {
		if _, ok := mws[name]; ok {
			t.Errorf("%s must not exist", name)
		}
	}

	// Force HTTPS: permanent, to the real HTTPS port (not the default 443),
	// path and query kept, whatever port the client put in the Host header.
	httpsPort := strconv.Itoa(ep.HTTPSPort)
	for _, host := range []string{"force.test", "force.test:" + strconv.Itoa(*ep.HTTPPort)} {
		resp, _ := waitFor(t, tr, false, host, "/a/b?x=1&y=2", func(r *http.Response, _ string) bool { return r.StatusCode != 404 })
		if resp.StatusCode != http.StatusMovedPermanently {
			t.Errorf("Host %q: status %d, want 301", host, resp.StatusCode)
		}
		if want := "https://force.test:" + httpsPort + "/a/b?x=1&y=2"; resp.Header.Get("Location") != want {
			t.Errorf("Host %q: Location %q, want %q", host, resp.Header.Get("Location"), want)
		}
	}
	// POST is redirected with 308, which keeps the method.
	req, _ := http.NewRequest(http.MethodPost, "http://"+tr.HTTPAddr()+"/submit", nil)
	req.Host = "force.test"
	pr, err := (&http.Client{Timeout: 5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	pr.Body.Close()
	if pr.StatusCode != http.StatusPermanentRedirect {
		t.Errorf("POST: status %d, want 308", pr.StatusCode)
	}
	if got := pr.Header.Get("Location"); got != "https://force.test:"+httpsPort+"/submit" {
		t.Errorf("POST Location %q", got)
	}
	// The other forcing host redirects to its own name.
	resp, _ := waitFor(t, tr, false, "alpn-force.test", "/", func(r *http.Response, _ string) bool { return r.StatusCode != 404 })
	if resp.StatusCode != 301 || resp.Header.Get("Location") != "https://alpn-force.test:"+httpsPort+"/" {
		t.Errorf("alpn-force: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}

	// Without force the HTTP router forwards to the upstream.
	for _, host := range []string{"cert.test", "hsts.test", "plain.test"} {
		resp, body := waitFor(t, tr, false, host, "/p?q=1", func(r *http.Response, _ string) bool { return r.StatusCode == 200 })
		if !strings.Contains(body, "upstream host="+host) || !strings.Contains(body, "path=/p?q=1") {
			t.Errorf("%s over HTTP: %q", host, body)
		}
		if resp.Header.Get("Strict-Transport-Security") != "" {
			t.Errorf("%s: HSTS must not be sent over plain HTTP routers", host)
		}
	}

	// HSTS is served on the websecure router (Traefik's default certificate
	// until one is issued), and only where it is enabled.
	resp, body := waitFor(t, tr, true, "force.test", "/x", func(r *http.Response, _ string) bool { return r.StatusCode == 200 })
	if got := resp.Header.Get("Strict-Transport-Security"); got != "max-age=31536000; includeSubDomains" {
		t.Errorf("force.test HSTS = %q", got)
	}
	if !strings.Contains(body, "upstream host=force.test path=/x") {
		t.Errorf("force.test over HTTPS: %q", body)
	}
	resp, _ = waitFor(t, tr, true, "hsts.test", "/", func(r *http.Response, _ string) bool { return r.StatusCode == 200 })
	if got := resp.Header.Get("Strict-Transport-Security"); got != "max-age=31536000" {
		t.Errorf("hsts.test HSTS = %q, want one year without includeSubDomains", got)
	}
	resp, _ = waitFor(t, tr, true, "cert.test", "/", func(r *http.Response, _ string) bool { return r.StatusCode == 200 })
	if got := resp.Header.Get("Strict-Transport-Security"); got != "" {
		t.Errorf("cert.test must not send HSTS, got %q", got)
	}

	// The HTTP-01 challenge path is answered by Traefik's internal acme-http
	// router before any user router: a forced-HTTPS host does not redirect it.
	// (No token is registered, so the answer is Traefik's own 404, never 301.)
	resp, _ = get(t, tr, false, "force.test", "/.well-known/acme-challenge/no-such-token")
	if resp.StatusCode == http.StatusMovedPermanently || resp.Header.Get("Location") != "" {
		t.Errorf("the ACME challenge path was redirected: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	internal := apiList(t, tr, "/api/http/routers")
	if it, ok := internal["acme-http@internal"]; !ok || it.Status != "enabled" {
		t.Errorf("Traefik's internal acme-http router is missing: %+v", it)
	}

	// The default certificate is served until issuance (slice 3.3).
	chain, err := tr.ServedChain("force.test")
	if err != nil || len(chain) == 0 {
		t.Fatalf("served chain: %v", err)
	}
	if !strings.Contains(chain[0].Subject.CommonName, "TRAEFIK DEFAULT CERT") {
		t.Logf("served certificate subject: %s", chain[0].Subject)
	}
}

// Findings about redirectScheme on Traefik 3.7.19 that decide how the renderer
// builds the redirect (docs/architecture.md section 7.3). Each variant is a
// hand-written file, so a change in Traefik's behaviour shows up here and not
// as a wrong Location in production.
func TestRedirectSchemePortBehaviour(t *testing.T) {
	tr, ep, _ := startPanelTraefik(t)
	port := upstreamServer(t)
	_ = port
	httpsPort := strconv.Itoa(ep.HTTPSPort)
	rule := func(h string) string { return "Host(`" + h + "`)" }
	cfg := fmt.Sprintf(`http:
  routers:
    noport:
      rule: %s
      entryPoints: [ep-1-web]
      service: noop@internal
      middlewares: [r-noport]
    port443:
      rule: %s
      entryPoints: [ep-1-web]
      service: noop@internal
      middlewares: [r-443]
    explicit:
      rule: %s
      entryPoints: [ep-1-web]
      service: noop@internal
      middlewares: [r-explicit]
    withservice:
      rule: %s
      entryPoints: [ep-1-web]
      service: svc
      middlewares: [r-explicit]
  middlewares:
    r-noport:
      redirectScheme: {scheme: https, permanent: true}
    r-443:
      redirectScheme: {scheme: https, permanent: true, port: "443"}
    r-explicit:
      redirectScheme: {scheme: https, permanent: true, port: %q}
  services:
    svc:
      loadBalancer:
        servers: [{url: "http://127.0.0.1:%d"}]
`, "'"+rule("noport.test")+"'", "'"+rule("p443.test")+"'", "'"+rule("explicit.test")+"'", "'"+rule("svc.test")+"'", httpsPort, port)
	tr.WriteDynamic("probe", cfg)
	tr.WaitForRouter("withservice@file", liveTimeout)

	loc := func(host string) string {
		resp, _ := waitFor(t, tr, false, host, "/p?q=1", func(r *http.Response, _ string) bool { return r.StatusCode != 404 })
		return fmt.Sprintf("%d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	// Without a port Traefik DROPS the port: the redirect goes to the default
	// HTTPS port, wrong whenever https_port is not 443.
	if got, want := loc("noport.test"), "301 https://noport.test/p?q=1"; got != want {
		t.Errorf("no port: %q, want %q", got, want)
	}
	// "443" is the same as no port.
	if got, want := loc("p443.test"), "301 https://p443.test/p?q=1"; got != want {
		t.Errorf("port 443: %q, want %q", got, want)
	}
	if got, want := loc("explicit.test"), "301 https://explicit.test:"+httpsPort+"/p?q=1"; got != want {
		t.Errorf("explicit port: %q, want %q", got, want)
	}
	// A real service works as well as noop@internal; the redirect answers first.
	if got, want := loc("svc.test"), "301 https://svc.test:"+httpsPort+"/p?q=1"; got != want {
		t.Errorf("redirect with a real service: %q, want %q", got, want)
	}
}
