package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/render"
	"github.com/mitto98/homelab-proxy-manager/internal/testcert"
	"github.com/mitto98/homelab-proxy-manager/internal/traefiktest"
)

// A host with a staging certificate moves to a production resolver: Traefik,
// restarted, must obtain a new certificate and serve it. The staging certificate
// is planted in acme.json, because Pebble's issuer is not named like Let's
// Encrypt's staging ones. Without the Panel dropping it, Traefik finds the
// domain covered and never contacts the CA.
func TestPebbleAfterStaging(t *testing.T) {
	t.Parallel()
	const domain = "moved.test.example"
	ports := traefiktest.FreePorts(t, 3)
	httpPort, httpsPort, apiPort := ports[0], ports[1], ports[2]
	pebble := traefiktest.StartPebble(t, httpPort, httpsPort)
	data := t.TempDir()
	ts, st := newServerAt(t, data)
	c := signedIn(t, ts)
	usePorts(t, st, httpPort, httpsPort, apiPort)

	resolver := func(name string, staging bool) int64 {
		res := do(t, c, "POST", ts.URL+"/api/acme-resolvers",
			fmt.Sprintf(`{"name":%q,"email":"admin@example.com","challenge":"http","useStaging":%v}`, name, staging))
		if res.StatusCode != http.StatusCreated {
			t.Fatalf("create resolver: %d", res.StatusCode)
		}
		return decodeResolver(t, res).Id
	}
	staging, prod := resolver("staging", true), resolver("prod", false)
	_, upHost, upPort := upstream(t, "moved")
	body := func(resolver int64) string {
		return fmt.Sprintf(`{"entrypointIds":[1],"domains":[%q],"upstreamScheme":"http","upstreamHost":%q,"upstreamPort":%d,"enabled":true,"acmeResolverId":%d}`,
			domain, upHost, upPort, resolver)
	}
	res := do(t, c, "POST", ts.URL+"/api/hosts", body(staging))
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create host: %d", res.StatusCode)
	}
	host := decodeHost(t, res)

	old := testcert.NewCA(t, "(STAGING) Pseudo Plum E5").Issue(t, testcert.Options{}, domain)
	raw, err := json.Marshal(map[string]any{render.ResolverName(staging): map[string]any{"Certificates": []any{map[string]any{
		"domain":      map[string]any{"main": domain},
		"certificate": base64.StdEncoding.EncodeToString([]byte(old.CertPEM)),
		"key":         base64.StdEncoding.EncodeToString([]byte(old.KeyPEM)),
		"Store":       "default",
	}}}})
	if err != nil {
		t.Fatal(err)
	}
	acmePath := filepath.Join(data, "acme.json")
	if err := os.WriteFile(acmePath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	res = do(t, c, "PUT", fmt.Sprintf("%s/api/hosts/%d", ts.URL, host.Id), body(prod))
	if res.StatusCode != http.StatusOK || res.Header.Get("X-Traefik-Restarted") != "true" {
		t.Errorf("move host: %d, X-Traefik-Restarted %q, want 200 and true", res.StatusCode, res.Header.Get("X-Traefik-Restarted"))
	}

	static, err := os.ReadFile(filepath.Join(data, "traefik.yml"))
	if err != nil {
		t.Fatal(err)
	}
	tr := traefiktest.Start(t, traefiktest.WithDir(data), traefiktest.WithPorts(httpPort, httpsPort, apiPort),
		traefiktest.WithStaticConfig(func(traefiktest.Config) string { return pointAtPebble(t, static, pebble) }))
	waitForStoredCert(t, acmePath, render.ResolverName(prod), domain, tr)
	if served := waitForServedLeaf(t, tr, domain); !strings.HasPrefix(served.leaf.Issuer.CommonName, "Pebble Intermediate CA") {
		t.Errorf("served leaf issuer = %q, want a Pebble intermediate", served.leaf.Issuer.CommonName)
	}
}
