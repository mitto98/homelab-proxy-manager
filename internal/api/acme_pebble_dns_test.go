package api

// Slice 4.6: a wildcard certificate over DNS-01, end to end. A host
// "*.example.test" plus the apex "example.test" is created through the Panel's
// API with a DNS provider and a `dns` resolver; Traefik 3.7.19 starts on the
// generated files and obtains ONE certificate for both names from Pebble. There
// is no real DNS provider: the provider is lego's httpreq, pointed through
// traefik.env at a relay that publishes the TXT records to pebble-challtestsrv
// (traefiktest.TXTRelay), and Pebble resolves them through challtestsrv too.
//
// Edits to the generated traefik.yml (all of them test-server plumbing):
//   - caServer, caCertificates and the log on stdout (as in acme_pebble_test.go);
//   - dnsChallenge.resolvers: challtestsrv's DNS port, so Traefik's own
//     propagation check queries the mock;
//   - dnsChallenge.propagation.disableANSChecks: challtestsrv answers SOA
//     queries with NOTIMP, so the authoritative-nameserver check would retry until
//     its 60 s timeout (docs/research/dns01-wildcard-ci.md, section 3).
//
// The issue named lego's "exec" provider; the Panel refuses it (7.6), so the test
// uses httpreq, which the issue lists as the fallback. exec's 60 s wait between
// the two authorizations (EXEC_SEQUENCE_INTERVAL) does not exist for httpreq.
// Renewal, a GitHub-hosted runner and CNAME-delegated _acme-challenge are not
// tested.

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v4"

	"github.com/mitto98/homelab-proxy-manager/internal/render"
	"github.com/mitto98/homelab-proxy-manager/internal/traefiktest"
)

func TestPebbleDNS01Wildcard(t *testing.T) {
	t.Parallel()
	const apex, wildcard, sub = "example.test", "*.example.test", "foo.example.test"

	ports := traefiktest.FreePorts(t, 3)
	httpPort, httpsPort, apiPort := ports[0], ports[1], ports[2]
	// Pebble's HTTP and TLS validation ports are not used by DNS-01 but must be valid.
	pebble := traefiktest.StartPebble(t, httpPort, httpsPort)
	relay := pebble.StartTXTRelay(t)

	data := t.TempDir()
	ts, st := newServerAt(t, data)
	c := signedIn(t, ts)
	settings, err := st.GetSettings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	settings.HTTPPort, settings.HTTPSPort, settings.APIPort = httpPort, httpsPort, apiPort
	if err := st.UpdateSettings(t.Context(), settings); err != nil {
		t.Fatal(err)
	}

	// The credentials go through the Panel like a user's: provider and variable
	// in the settings, written to traefik.env.
	dnsBody := fmt.Sprintf(`{"provider":"httpreq","variables":[{"name":"HTTPREQ_ENDPOINT","value":%q}]}`, relay.URL)
	if res, body := putDNS(t, c, ts.URL, dnsBody); res.StatusCode != http.StatusOK {
		t.Fatalf("dns settings: %d %s", res.StatusCode, body)
	}
	res := do(t, c, "POST", ts.URL+"/api/acme-resolvers", `{"name":"pebble-dns","email":"admin@example.com","challenge":"dns","useStaging":false}`)
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create resolver: %d %s", res.StatusCode, bodyOf(t, res))
	}
	resolver := decodeResolver(t, res)
	_, upHost, upPort := upstream(t, "pebble-dns")
	res = do(t, c, "POST", ts.URL+"/api/hosts", fmt.Sprintf(
		`{"domains":[%q,%q],"upstreamScheme":"http","upstreamHost":%q,"upstreamPort":%d,"enabled":true,"acmeResolverId":%d}`,
		wildcard, apex, upHost, upPort, resolver.Id))
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create host: %d %s", res.StatusCode, bodyOf(t, res))
	}
	host := decodeHost(t, res)

	static, err := os.ReadFile(filepath.Join(data, "traefik.yml"))
	if err != nil {
		t.Fatal(err)
	}
	env := readTraefikEnvLines(t, filepath.Join(data, "traefik.env"))
	if want := "HTTPREQ_ENDPOINT=" + relay.URL; len(env) != 1 || env[0] != want {
		t.Fatalf("traefik.env lines = %q, want [%q]", env, want)
	}
	tr := traefiktest.Start(t, traefiktest.WithDir(data), traefiktest.WithPorts(httpPort, httpsPort, apiPort),
		traefiktest.WithEnv(env...),
		traefiktest.WithStaticConfig(func(traefiktest.Config) string { return pointAtPebbleDNS(t, static, pebble) }))

	// Exactly one acme.json entry, for the wildcard with the apex as a SAN.
	resolverName := render.ResolverName(resolver.Id)
	entries := waitForStoredEntry(t, filepath.Join(data, "acme.json"), resolverName, wildcard, tr)
	if len(entries) != 1 {
		t.Fatalf("acme.json holds %d certificates, want 1: %+v", len(entries), entries)
	}
	if e := entries[0]; e.Main != wildcard || !reflect.DeepEqual(e.SANs, []string{apex}) {
		t.Errorf("acme.json domain = {main: %q, sans: %q}, want {main: %q, sans: [%q]}", e.Main, e.SANs, wildcard, apex)
	}
	stored := entries[0].leaf
	if !reflect.DeepEqual(stored.DNSNames, []string{wildcard, apex}) {
		t.Errorf("stored leaf SANs = %v, want [%s %s]", stored.DNSNames, wildcard, apex)
	}
	if !strings.HasPrefix(stored.Issuer.CommonName, "Pebble Intermediate CA") {
		t.Errorf("stored leaf issuer = %q, want a Pebble intermediate", stored.Issuer.CommonName)
	}

	// The proof of the challenge type: Pebble was told to look for TXT records
	// and the relay published (and later removed) both authorizations' values.
	calls := relay.Calls()
	var presents, cleanups int
	for _, call := range calls {
		switch {
		case strings.HasPrefix(call, "present _acme-challenge.example.test. "):
			presents++
		case call == "cleanup _acme-challenge.example.test.":
			cleanups++
		}
	}
	if presents != 2 || cleanups < 1 {
		t.Errorf("relay calls = %q, want two presents and a cleanup of _acme-challenge.example.test.", calls)
	}
	if out := pebble.Output(); strings.Contains(out, "validate w/ HTTP") {
		t.Errorf("Pebble validated over HTTP-01 for a DNS resolver; its log:\n%s", out)
	}

	// What a browser would see, for the wildcard's label and for the apex: one
	// leaf with both SANs, chaining to Pebble's root.
	roots := pebble.Roots(t)
	for _, name := range []string{sub, apex} {
		leaf, chain := waitForWildcardLeaf(t, tr, name, wildcard)
		if leaf.SerialNumber.Cmp(stored.SerialNumber) != 0 {
			t.Errorf("%s: served serial %v differs from acme.json's %v", name, leaf.SerialNumber, stored.SerialNumber)
		}
		if !reflect.DeepEqual(leaf.DNSNames, []string{wildcard, apex}) {
			t.Errorf("%s: served leaf SANs = %v", name, leaf.DNSNames)
		}
		// Verify's DNSName matching is what a client does: *.example.test covers
		// foo.example.test and the SAN example.test covers the apex.
		if _, err := leaf.Verify(x509.VerifyOptions{DNSName: name, Roots: roots, Intermediates: chain}); err != nil {
			t.Errorf("served certificate does not verify against Pebble's root for %s: %v", name, err)
		}
	}
	// ...and a verified HTTPS request reaches the upstream under each name.
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
		DisableKeepAlives: true,
		TLSClientConfig:   &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, tr.HTTPSAddr())
		},
	}}
	for _, name := range []string{sub, apex} {
		resp, err := client.Get(fmt.Sprintf("https://%s:%d/", name, httpsPort))
		if err != nil {
			t.Fatalf("verified HTTPS request to %s: %v\ntraefik output:\n%s", name, err, tr.Output())
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "upstream=pebble-dns") {
			t.Errorf("%s: status %d, body %q, want the upstream's answer", name, resp.StatusCode, body)
		}
	}

	waitHostState(t, tr, ts, c, host.Id, Active)
}

// pointAtPebbleDNS is pointAtPebble plus the two dnsChallenge settings a mock DNS
// needs (see the file comment).
func pointAtPebbleDNS(t *testing.T, static []byte, p *traefiktest.Pebble) string {
	t.Helper()
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(pointAtPebble(t, static, p)), &doc); err != nil {
		t.Fatal(err)
	}
	for _, r := range doc["certificatesResolvers"].(map[string]any) {
		acme := r.(map[string]any)["acme"].(map[string]any)
		dns, ok := acme["dnsChallenge"].(map[string]any)
		if !ok {
			t.Fatalf("a resolver has no dnsChallenge:\n%s", static)
		}
		dns["resolvers"] = []string{p.DNSAddr}
		dns["propagation"] = map[string]any{"disableANSChecks": true}
	}
	out, err := yaml.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// readTraefikEnvLines returns the NAME=value lines of traefik.env, as the run
// script and the systemd unit would hand them to Traefik.
func readTraefikEnvLines(t *testing.T, file string) []string {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var env []string
	for _, line := range strings.Split(string(raw), "\n") {
		if line != "" && !strings.HasPrefix(line, "#") {
			env = append(env, line)
		}
	}
	return env
}

// storedEntry is one certificate of acme.json with its domain block and leaf.
type storedEntry struct {
	Main string
	SANs []string
	leaf *x509.Certificate
}

// waitForStoredEntry polls acme.json until the resolver holds an entry whose main
// domain is main, then returns ALL the resolver's entries (the test asserts there
// is exactly one). acme.json is read through storedCerts' shape; see there.
func waitForStoredEntry(t *testing.T, file, resolver, main string, tr *traefiktest.Traefik) []storedEntry {
	t.Helper()
	deadline := time.Now().Add(issueTimeout)
	for {
		entries, err := readStoredEntries(file, resolver)
		for _, e := range entries {
			if e.Main == main {
				return entries
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no certificate for %s in acme.json after %s (last read: %v)\ntraefik output:\n%s", main, issueTimeout, err, tr.Output())
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func readStoredEntries(file, resolver string) ([]storedEntry, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var doc map[string]struct {
		Certificates []struct {
			Domain struct {
				Main string   `json:"main"`
				Sans []string `json:"sans"`
			} `json:"domain"`
		} `json:"Certificates"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	leaves, err := storedCerts(file, resolver) // keyed by main
	if err != nil {
		return nil, err
	}
	var out []storedEntry
	for _, c := range doc[resolver].Certificates {
		out = append(out, storedEntry{Main: c.Domain.Main, SANs: c.Domain.Sans, leaf: leaves[c.Domain.Main]})
	}
	return out, nil
}

// waitForWildcardLeaf handshakes for SNI name until the served leaf lists the
// wildcard (that is, is no longer Traefik's default certificate). The caller
// verifies it.
func waitForWildcardLeaf(t *testing.T, tr *traefiktest.Traefik, name, wildcard string) (*x509.Certificate, *x509.CertPool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", tr.HTTPSAddr(),
			&tls.Config{ServerName: name, InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}) //nolint:gosec // the chain is verified by the caller
		if err == nil {
			peers := conn.ConnectionState().PeerCertificates
			conn.Close()
			if len(peers) > 0 && containsString(peers[0].DNSNames, wildcard) {
				pool := x509.NewCertPool()
				for _, c := range peers[1:] {
					pool.AddCert(c)
				}
				return peers[0], pool
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("Traefik never served a certificate with %s for SNI %s (last error %v)\ntraefik output:\n%s", wildcard, name, err, tr.Output())
		}
		time.Sleep(250 * time.Millisecond)
	}
}
