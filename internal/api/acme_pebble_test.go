package api

// Slice 3.3: real ACME issuance. A Traefik 3.7.19 started on the Panel's own
// generated configuration obtains a certificate from Pebble (a local ACME test
// server, see internal/traefiktest/pebble.go) for a host created through the
// Panel's API, once over HTTP-01 and once over TLS-ALPN-01.
//
// The only edit made to the generated traefik.yml is what a test server needs:
// every resolver's caServer points at Pebble and caCertificates trusts Pebble's
// ACME endpoint certificate (native keys of Traefik 3.7.19; the LEGO_CA_*
// variables are not used), and log.filePath is dropped so Traefik logs to
// stdout for the failure messages. Everything else, including the entry point ports
// (Pebble dials <domain>:<httpPort> and <domain>:<tlsPort>, not 80 and 443), is
// what the Panel rendered from its settings.
//
// The tests skip when Pebble or Traefik cannot be obtained and fail with
// HPM_REQUIRE_PEBBLE=1 / HPM_REQUIRE_TRAEFIK=1. Renewal is not tested.

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v4"

	"github.com/mitto98/homelab-proxy-manager/internal/render"
	"github.com/mitto98/homelab-proxy-manager/internal/traefiktest"
)

// issueTimeout covers the account registration (a 4096-bit RSA key), the order
// and Traefik saving the result.
const issueTimeout = 90 * time.Second

func TestPebbleHTTP01(t *testing.T) {
	t.Parallel()
	pebble := issueThroughPanel(t, "http", "http01.test.example")
	// Pebble's log is the proof of which challenge ran.
	out := pebble.Output()
	want := fmt.Sprintf("http://http01.test.example:%d/.well-known/acme-challenge/", pebble.HTTPPort)
	if !strings.Contains(out, want) {
		t.Errorf("Pebble never fetched %s; its log:\n%s", want, out)
	}
}

func TestPebbleTLSALPN01(t *testing.T) {
	t.Parallel()
	pebble := issueThroughPanel(t, "tls", "alpn01.test.example")
	out := pebble.Output()
	if strings.Contains(out, "validate w/ HTTP") {
		t.Errorf("Pebble validated over HTTP-01 for a TLS-ALPN-01 resolver; its log:\n%s", out)
	}
	if !strings.Contains(strings.ToLower(out), "alpn") {
		t.Errorf("Pebble's log does not mention a TLS-ALPN validation:\n%s", out)
	}
}

// issueThroughPanel creates a resolver (challenge "http" or "tls") and a host for
// domain through the Panel's API, starts Traefik on the generated files, waits for
// the certificate in acme.json and asserts what Traefik serves. It returns Pebble
// for assertions about the log.
func issueThroughPanel(t *testing.T, challenge, domain string) *traefiktest.Pebble {
	t.Helper()
	// Traefik's web and websecure ports ARE Pebble's validation ports, so all
	// three are chosen first.
	ports := traefiktest.FreePorts(t, 3)
	httpPort, httpsPort, apiPort := ports[0], ports[1], ports[2]
	pebble := traefiktest.StartPebble(t, httpPort, httpsPort)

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

	res := do(t, c, "POST", ts.URL+"/api/acme-resolvers",
		fmt.Sprintf(`{"name":"pebble","email":"admin@example.com","challenge":%q,"useStaging":false}`, challenge))
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create resolver: %d", res.StatusCode)
	}
	resolver := decodeResolver(t, res)
	_, upHost, upPort := upstream(t, "pebble-"+challenge)
	res = do(t, c, "POST", ts.URL+"/api/hosts", fmt.Sprintf(
		`{"domains":[%q],"upstreamScheme":"http","upstreamHost":%q,"upstreamPort":%d,"enabled":true,"acmeResolverId":%d}`,
		domain, upHost, upPort, resolver.Id))
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create host: %d", res.StatusCode)
	}
	host := decodeHost(t, res)

	static, err := os.ReadFile(filepath.Join(data, "traefik.yml"))
	if err != nil {
		t.Fatal(err)
	}
	tr := traefiktest.Start(t, traefiktest.WithDir(data), traefiktest.WithPorts(httpPort, httpsPort, apiPort),
		traefiktest.WithStaticConfig(func(traefiktest.Config) string { return pointAtPebble(t, static, pebble) }))

	// The certificate reaches acme.json first; the served leaf follows.
	stored := waitForStoredCert(t, filepath.Join(data, "acme.json"), render.ResolverName(resolver.Id), domain, tr)
	if !containsString(stored.DNSNames, domain) {
		t.Errorf("stored leaf SANs = %v, want %q", stored.DNSNames, domain)
	}
	if !strings.HasPrefix(stored.Issuer.CommonName, "Pebble Intermediate CA") {
		t.Errorf("stored leaf issuer = %q, want a Pebble intermediate", stored.Issuer.CommonName)
	}
	// Pebble's default profile is valid for 90 days (7776000 s). Reading the
	// expiry means decoding the leaf: acme.json has no notAfter field.
	if left := time.Until(stored.NotAfter); left < 89*24*time.Hour || left > 91*24*time.Hour {
		t.Errorf("stored leaf expires in %s, want about 90 days", left)
	}

	// What a browser would see: the served chain leads to Pebble's root and
	// covers the host, and it is the stored certificate.
	served := waitForServedLeaf(t, tr, domain)
	if served.leaf.SerialNumber.Cmp(stored.SerialNumber) != 0 {
		t.Errorf("served serial %v differs from acme.json's %v", served.leaf.SerialNumber, stored.SerialNumber)
	}
	if !containsString(served.leaf.DNSNames, domain) {
		t.Errorf("served leaf SANs = %v, want %q", served.leaf.DNSNames, domain)
	}
	if !strings.HasPrefix(served.leaf.Issuer.CommonName, "Pebble Intermediate CA") {
		t.Errorf("served leaf issuer = %q, want a Pebble intermediate", served.leaf.Issuer.CommonName)
	}
	roots := pebble.Roots(t)
	if _, err := served.leaf.Verify(x509.VerifyOptions{DNSName: domain, Roots: roots, Intermediates: served.chain}); err != nil {
		t.Errorf("served certificate does not verify against Pebble's root for %s: %v", domain, err)
	}

	// An HTTPS request through Traefik, verified like a browser would, reaches
	// the upstream.
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
		DisableKeepAlives: true,
		TLSClientConfig:   &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, tr.HTTPSAddr())
		},
	}}
	resp, err := client.Get(fmt.Sprintf("https://%s:%d/", domain, httpsPort))
	if err != nil {
		t.Fatalf("verified HTTPS request: %v\ntraefik output:\n%s", err, tr.Output())
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "upstream=pebble-"+challenge) {
		t.Errorf("HTTPS request: status %d, body %q, want the upstream's answer", resp.StatusCode, body)
	}

	// The Panel itself now calls the host active (slice 3.2: "certificate loaded").
	waitHostState(t, tr, ts, c, host.Id, Active)
	return pebble
}

// pointAtPebble applies the one edit a test server needs to the generated
// traefik.yml: caServer and caCertificates on every resolver, and the log on
// stdout so tr.Output() has it.
func pointAtPebble(t *testing.T, static []byte, p *traefiktest.Pebble) string {
	t.Helper()
	var doc map[string]any
	if err := yaml.Unmarshal(static, &doc); err != nil {
		t.Fatal(err)
	}
	resolvers, _ := doc["certificatesResolvers"].(map[string]any)
	if len(resolvers) == 0 {
		t.Fatalf("the generated traefik.yml has no certificatesResolvers:\n%s", static)
	}
	logToStdout(doc)
	for _, r := range resolvers {
		acme := r.(map[string]any)["acme"].(map[string]any)
		acme["caServer"] = p.ACMEURL
		acme["caCertificates"] = []string{p.CACertFile}
	}
	out, err := yaml.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// storedCerts reads the certificates Traefik saved for one resolver. acme.json
// is not a public contract of Traefik (docs/research/pebble-acme-ci.md section
// 5), so this is the only place that knows its shape: a map keyed by resolver
// name, each value with a "Certificates" list whose entries have a "domain"
// object and base64 "certificate" (the PEM bundle, leaf first).
func storedCerts(file, resolver string) (map[string]*x509.Certificate, error) {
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
			Certificate string `json:"certificate"`
		} `json:"Certificates"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse acme.json: %w", err)
	}
	out := map[string]*x509.Certificate{}
	for _, c := range doc[resolver].Certificates {
		bundle, err := base64.StdEncoding.DecodeString(c.Certificate)
		if err != nil {
			return nil, fmt.Errorf("decode certificate of %s: %w", c.Domain.Main, err)
		}
		block, _ := pem.Decode(bundle) // the first block is the leaf
		if block == nil {
			return nil, fmt.Errorf("certificate of %s holds no PEM block", c.Domain.Main)
		}
		leaf, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, err
		}
		out[c.Domain.Main] = leaf
	}
	return out, nil
}

// waitForStoredCert polls acme.json (Traefik writes it asynchronously) until the
// resolver holds a certificate whose main domain is domain, and returns its leaf.
func waitForStoredCert(t *testing.T, file, resolver, domain string, tr *traefiktest.Traefik) *x509.Certificate {
	t.Helper()
	deadline := time.Now().Add(issueTimeout)
	for {
		certs, err := storedCerts(file, resolver)
		if err == nil && certs[domain] != nil {
			return certs[domain]
		}
		// Traefik creates acme.json empty at start and rewrites it in place, so a
		// missing, empty or half-written file only means "not yet".
		if time.Now().After(deadline) {
			t.Fatalf("no certificate for %s in acme.json after %s (last read: %v)\ntraefik output:\n%s", domain, issueTimeout, err, tr.Output())
		}
		time.Sleep(250 * time.Millisecond)
	}
}

type servedCert struct {
	leaf  *x509.Certificate
	chain *x509.CertPool // the intermediates the server sent
}

// waitForServedLeaf handshakes with the websecure entry point for SNI domain until
// the leaf is no longer Traefik's default certificate. Verification is done by the
// caller, so the handshake itself accepts anything.
func waitForServedLeaf(t *testing.T, tr *traefiktest.Traefik, domain string) servedCert {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", tr.HTTPSAddr(),
			&tls.Config{ServerName: domain, InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}) //nolint:gosec // the chain is verified by the caller
		if err == nil {
			peers := conn.ConnectionState().PeerCertificates
			conn.Close()
			if len(peers) > 0 && containsString(peers[0].DNSNames, domain) {
				pool := x509.NewCertPool()
				for _, c := range peers[1:] {
					pool.AddCert(c)
				}
				return servedCert{leaf: peers[0], chain: pool}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("Traefik never served a certificate for %s (last error %v)\ntraefik output:\n%s", domain, err, tr.Output())
		}
		time.Sleep(250 * time.Millisecond)
	}
}
