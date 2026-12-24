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

// A host with a staging certificate moves to a production resolver. The move
// changes only dynamic configuration, so Traefik keeps the certificate; deleting it
// must make a restarted Traefik obtain a new one from the new resolver. The old
// certificate is planted in acme.json, signed by a CA of the test.
func TestPebbleAfterDeletingACertificate(t *testing.T) {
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
	if res.StatusCode != http.StatusOK || res.Header.Get("X-Traefik-Restarted") != "false" {
		t.Errorf("move host: %d, X-Traefik-Restarted %q, want 200 and false", res.StatusCode, res.Header.Get("X-Traefik-Restarted"))
	}
	var issued IssuedCertificates
	if err := json.NewDecoder(do(t, c, "GET", ts.URL+"/api/certificates/issued", "").Body).Decode(&issued); err != nil {
		t.Fatal(err)
	}
	if len(issued.Certificates) != 1 {
		t.Fatalf("issued = %+v, want the planted certificate", issued)
	}
	certURL := ts.URL + "/api/certificates/issued/" + issued.Certificates[0].Id
	res = do(t, c, "DELETE", certURL, "")
	if res.StatusCode != http.StatusNoContent || res.Header.Get("X-Traefik-Restarted") != "true" {
		t.Errorf("delete: %d, X-Traefik-Restarted %q, want 204 and true", res.StatusCode, res.Header.Get("X-Traefik-Restarted"))
	}
	if res = do(t, c, "DELETE", certURL, ""); res.StatusCode != http.StatusNotFound {
		t.Errorf("delete again: %d, want 404", res.StatusCode)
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
