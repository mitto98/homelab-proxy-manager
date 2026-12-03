package traefiktest

import (
	"crypto/x509"
	"fmt"
	"strings"
	"testing"
	"time"
)

// These tests are the spike for slice 4.3 (custom certificates): how an uploaded
// certificate and key reach Traefik through the dynamic file. The findings are in
// the package comment (doc.go) and docs/architecture.md section 7.3. The YAML
// built here is what the renderer of slice 4.3 should emit, so keep the two in step.

// certRef is one entry of tls.certificates: each side is inline PEM or a file path.
type certRef struct{ certFile, keyFile string }

func inlineRef(c testCert) certRef { return certRef{c.certPEM, c.keyPEM} }

// yamlScalar renders s as a YAML value at the given indent. A path is a plain
// double-quoted scalar; PEM (several lines) is a literal block scalar, which keeps
// the line breaks that PEM needs without any escaping.
func yamlScalar(s string, indent int) string {
	if !strings.Contains(s, "\n") {
		return fmt.Sprintf("%q", s)
	}
	pad := strings.Repeat(" ", indent)
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	return "|\n" + pad + strings.Join(lines, "\n"+pad)
}

// tlsYAML renders the tls.certificates section; "{}" when there is none.
func tlsYAML(refs ...certRef) string {
	if len(refs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("tls:\n  certificates:\n")
	for _, r := range refs {
		fmt.Fprintf(&b, "    - certFile: %s\n      keyFile: %s\n", yamlScalar(r.certFile, 8), yamlScalar(r.keyFile, 8))
	}
	return b.String()
}

// routerName is the router name tlsRoutersYAML gives host.
func routerName(host string) string { return "r-" + strings.ReplaceAll(host, ".", "-") }

// tlsRoutersYAML renders one router per host on the websecure entry point with
// "tls: {}" (no certResolver, as for a custom certificate), all to one service.
func tlsRoutersYAML(upstreamURL string, hosts ...string) string {
	var b strings.Builder
	b.WriteString("http:\n  routers:\n")
	for _, h := range hosts {
		fmt.Fprintf(&b, "    %s:\n      rule: Host(`%s`)\n      entryPoints: [websecure]\n      service: svc\n      tls: {}\n", routerName(h), h)
	}
	fmt.Fprintf(&b, "  services:\n    svc:\n      loadBalancer:\n        servers:\n          - url: %q\n", upstreamURL)
	return b.String()
}

// panelYAML is one dynamic file with certificates and routers, the shape of panel.yml.
func panelYAML(upstreamURL string, hosts []string, refs ...certRef) string {
	return tlsRoutersYAML(upstreamURL, hosts...) + tlsYAML(refs...)
}

func waitRouters(tr *Traefik, hosts ...string) {
	tr.t.Helper()
	for _, h := range hosts {
		tr.WaitForRouter(routerName(h)+"@file", reloadTimeout)
	}
}

// assertServes waits until sni is served a leaf with the given serial and returns the chain.
func assertServes(tr *Traefik, sni string, c testCert) []*x509.Certificate {
	tr.t.Helper()
	return tr.WaitForChain(sni, SerialIs(c.serial), reloadTimeout)
}

// serialNow is the serial of the leaf served for sni right now.
func serialNow(t *testing.T, tr *Traefik, sni string) int64 {
	t.Helper()
	chain, err := tr.ServedChain(sni)
	if err != nil {
		t.Fatalf("handshake for %q: %v", sni, err)
	}
	return chain[0].SerialNumber.Int64()
}

// staysSerial polls for window and fails as soon as sni is served another serial.
// It proves a negative ("no reload happened") only as far as window reaches, so it
// is several times Traefik's 2 s provider throttle.
func staysSerial(t *testing.T, tr *Traefik, sni string, serial int64, window time.Duration) {
	t.Helper()
	deadline := time.Now().Add(window)
	for time.Now().Before(deadline) {
		if got := serialNow(t, tr, sni); got != serial {
			t.Fatalf("%q now served serial %d, expected the old %d to stay for %s", sni, got, serial, window)
		}
		time.Sleep(pollInterval)
	}
}

// negativeWindow is how long a "this does not trigger a reload" observation watches.
const negativeWindow = 6 * time.Second

// Experiment 1: the PEM can be inline, for EC, RSA and a chain (leaf + intermediate
// in one PEM), and Traefik picks the certificate by SNI.
func TestInlinePEMIsServedBySNI(t *testing.T) {
	t.Parallel()
	up := upstream(t, "x")
	tr := Start(t)

	ec := newSelfSigned(t, keyEC, 101, "ec.test")
	rsaC := newSelfSigned(t, keyRSA, 102, "rsa.test")
	chained := newChained(t, 103, "chain.test")
	hosts := []string{"ec.test", "rsa.test", "chain.test"}

	tr.WriteDynamic("panel", panelYAML(up.URL, hosts, inlineRef(ec), inlineRef(rsaC), inlineRef(chained)))
	waitRouters(tr, hosts...)

	if chain := assertServes(tr, "ec.test", ec); len(chain) != 1 {
		t.Errorf("ec.test: %d certificates presented, want the lone leaf", len(chain))
	}
	assertServes(tr, "rsa.test", rsaC)
	chain := assertServes(tr, "chain.test", chained)
	if len(chain) != 2 || chain[1].Subject.CommonName != "test intermediate" {
		t.Errorf("chain.test: presented %d certificates, want leaf then intermediate", len(chain))
	}
	// The API must not hand out the private keys it was given inline.
	raw, err := tr.APIGet("/api/rawdata")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw, "PRIVATE KEY") {
		t.Error("/api/rawdata contains private key material")
	}
	if chain[0].IsCA || !chain[1].IsCA {
		t.Errorf("chain.test: leaf IsCA=%v, intermediate IsCA=%v, want false and true", chain[0].IsCA, chain[1].IsCA)
	}
}
