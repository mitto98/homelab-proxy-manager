package api

import (
	"crypto/x509"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/testcert"
	"github.com/mitto98/homelab-proxy-manager/internal/traefiktest"
)

// An uploaded certificate is served by a real Traefik for the host that chose it,
// follows a replacement under the same id, and is no longer served once the host
// lets go of it. Skips without the Traefik binary, fails under HPM_REQUIRE_TRAEFIK=1.
func TestCustomCertificateIsServedByTraefik(t *testing.T) {
	t.Parallel()
	tr := traefiktest.Start(t, panelNames)
	data := filepath.Dir(tr.DynamicDir())
	ts, _ := newServerAt(t, data)
	c := signedIn(t, ts)
	_, uh, up := upstream(t, "one")

	// A chain (leaf and its CA) with a wildcard and an exact name.
	ca := testcert.NewCA(t, "Integration CA")
	first := ca.Issue(t, testcert.Options{Serial: 4101}, "*.cert.test", "exact.other.test")
	cert := upload(t, c, ts, "wild", first)
	if len(cert.Domains) != 2 {
		t.Fatalf("domains: %v", cert.Domains)
	}

	// Before any host picks it nothing is written or served: the key stays encrypted.
	if _, err := os.Stat(filepath.Join(data, "certs")); err == nil {
		t.Error("certs/ exists before a host uses a certificate")
	}

	body := fmt.Sprintf(`{"entrypointIds":[1],"domains":["app.cert.test","exact.other.test"],"upstreamScheme":"http","upstreamHost":%q,"upstreamPort":%d,"customCertificateId":%d,"forceHttps":true,"hstsEnabled":true}`,
		uh, up, cert.Id)
	res := do(t, c, "POST", ts.URL+"/api/hosts", body)
	if res.StatusCode != 201 {
		t.Fatalf("create host: %d %s", res.StatusCode, bodyOf(t, res))
	}
	host := decodeHost(t, res)
	tr.WaitForRouter(fmt.Sprintf("host-%d-ep-1-https@file", host.Id), reloadTimeout)

	serial := func(n int64) func([]*x509.Certificate) error { return traefiktest.SerialIs(n) }
	for _, sni := range []string{"app.cert.test", "exact.other.test"} {
		chain := tr.WaitForChain(sni, serial(4101), reloadTimeout)
		if len(chain) != 2 {
			t.Errorf("%s: Traefik presented %d certificates, want the leaf and its CA", sni, len(chain))
		}
	}
	// A name the certificate does not cover gets Traefik's default certificate.
	chain, err := tr.ServedChain("uncovered.test")
	if err != nil || chain[0].SerialNumber.Int64() == 4101 {
		t.Errorf("uncovered name: %v (serial %v)", err, chain)
	}

	// The file is private and holds both the chain and the key; panel.yml has no key.
	files, _ := os.ReadDir(filepath.Join(data, "certs"))
	if len(files) != 1 {
		t.Fatalf("certs/: %v", files)
	}
	oldName := files[0].Name()
	info, _ := files[0].Info()
	if info.Mode().Perm() != 0o600 {
		t.Errorf("certificate file mode %v", info.Mode().Perm())
	}
	dyn, _ := os.ReadFile(filepath.Join(data, "dynamic", "panel.yml"))
	if strings.Contains(string(dyn), "PRIVATE KEY") {
		t.Error("panel.yml contains the private key")
	}

	// Replace the certificate under the same id: Traefik must serve the new serial,
	// which needs panel.yml to change (the spike's finding), and the host keeps its reference.
	second := ca.Issue(t, testcert.Options{Serial: 4102}, "*.cert.test", "exact.other.test")
	res = do(t, c, "PUT", fmt.Sprintf("%s/api/custom-certificates/%d", ts.URL, cert.Id), certUpdateBody("wild", second.CertPEM, second.KeyPEM))
	if res.StatusCode != 200 {
		t.Fatalf("replace: %d %s", res.StatusCode, bodyOf(t, res))
	}
	tr.WaitForChain("app.cert.test", serial(4102), reloadTimeout)
	files, _ = os.ReadDir(filepath.Join(data, "certs"))
	if len(files) != 1 || files[0].Name() == oldName {
		t.Errorf("certs/ after replacement: %v (was %s): the old file must be deleted and the name must change", files, oldName)
	}

	// Disabling the host stops serving it (and removes the key file).
	url := fmt.Sprintf("%s/api/hosts/%d", ts.URL, host.Id)
	off := fmt.Sprintf(`{"entrypointIds":[1],"domains":["app.cert.test","exact.other.test"],"upstreamScheme":"http","upstreamHost":%q,"upstreamPort":%d,"customCertificateId":%d,"enabled":false}`, uh, up, cert.Id)
	if res := do(t, c, "PUT", url, off); res.StatusCode != 200 {
		t.Fatalf("disable: %d", res.StatusCode)
	}
	tr.WaitForChain("app.cert.test", func(ch []*x509.Certificate) error {
		if ch[0].SerialNumber.Int64() == 4102 {
			return fmt.Errorf("still serving the custom certificate")
		}
		return nil
	}, reloadTimeout)
	if files, _ := os.ReadDir(filepath.Join(data, "certs")); len(files) != 0 {
		t.Errorf("the key of a disabled host's certificate is still on disk: %v", files)
	}
}
