package traefiktest

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// defaultCertCN is the subject of the certificate Traefik generates for itself and
// serves when no stored certificate matches the requested name.
const defaultCertCN = "TRAEFIK DEFAULT CERT"

// httpsGet requests https://host/ through the websecure entry point, with SNI and
// Host set to host, and does not verify the certificate.
func httpsGet(t *testing.T, tr *Traefik, host string) (int, string) {
	t.Helper()
	client := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			DisableKeepAlives: true,
			TLSClientConfig:   &tls.Config{ServerName: host, InsecureSkipVerify: true, MinVersion: tls.VersionTLS12},
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, tr.HTTPSAddr())
			},
		},
	}
	resp, err := client.Get("https://" + host + "/")
	if err != nil {
		t.Fatalf("GET https://%s/: %v", host, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// Experiment 4: a router with "tls: {}" and no certResolver serves the uploaded
// certificate whose names cover its host (an exact name and a wildcard). A name no
// certificate covers, with or without a router, gets Traefik's own default
// certificate, never an uploaded one for another name.
func TestTLSRouterServesMatchingCertOrDefault(t *testing.T) {
	t.Parallel()
	up := upstream(t, "hello")
	tr := Start(t)

	app := newSelfSigned(t, keyEC, 801, "app.test")
	wild := newSelfSigned(t, keyEC, 802, "*.wild.test")
	hosts := []string{"app.test", "sub.wild.test", "nocert.test"}

	tr.WriteDynamic("panel", panelYAML(up.URL, hosts, inlineRef(app), inlineRef(wild)))
	waitRouters(tr, hosts...)

	assertServes(tr, "app.test", app)
	assertServes(tr, "sub.wild.test", wild)
	if status, body := httpsGet(t, tr, "app.test"); status != http.StatusOK || !strings.HasPrefix(body, "hello") {
		t.Errorf("HTTPS request to app.test: status %d body %q, want the upstream's answer", status, body)
	}

	for _, sni := range []string{
		"nocert.test",     // has a tls router, no certificate covers it
		"unrouted.test",   // no router, no certificate
		"wild.test",       // a wildcard does not cover its own apex
		"a.sub.wild.test", // nor a second label
	} {
		chain, err := tr.ServedChain(sni)
		if err != nil {
			t.Errorf("%s: handshake failed: %v", sni, err)
			continue
		}
		if cn := chain[0].Subject.CommonName; cn != defaultCertCN {
			t.Errorf("%s: served %q (serial %v), want Traefik's default certificate", sni, cn, chain[0].SerialNumber)
		}
	}
}

// Experiment 5: an invalid certificate in an otherwise valid dynamic file.
//
// The YAML is valid, so the new configuration IS applied (new routers appear), unlike
// an invalid YAML file, which freezes the whole directory. But Traefik rebuilds its
// certificate store from scratch on every reload and skips the entries it cannot
// parse, so nothing of the previous certificate is kept: its name falls back to the
// default certificate, while a valid certificate in the same file keeps working. The
// only signal is one ERR line in the log; the API reports the routers as enabled and
// no errors.
func TestInvalidCertificateIsDroppedNotFrozen(t *testing.T) {
	t.Parallel()
	up := upstream(t, "x")
	good := newSelfSigned(t, keyEC, 901, "a.test")
	other := newSelfSigned(t, keyEC, 902, "a.test")
	keep := newSelfSigned(t, keyEC, 903, "keep.test")

	cases := []struct {
		name    string
		ref     func(tr *Traefik) certRef
		wantLog string // the error Traefik logs
	}{
		{"not PEM", func(*Traefik) certRef { return certRef{"not a pem", "not a key"} },
			"tls: failed to find any PEM data in certificate input"},
		{"key does not match", func(*Traefik) certRef { return certRef{good.certPEM, other.keyPEM} },
			"tls: private key does not match public key"},
		{"missing file", func(tr *Traefik) certRef {
			return certRef{filepath.Join(tr.dir, "certs", "nope.pem"), filepath.Join(tr.dir, "certs", "nope.key")}
		}, "tls: failed to find any PEM data in certificate input"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tr := Start(t)
			hosts := []string{"a.test", "keep.test"}
			tr.WriteDynamic("panel", panelYAML(up.URL, hosts, inlineRef(good), inlineRef(keep)))
			waitRouters(tr, hosts...)
			assertServes(tr, "a.test", good)
			assertServes(tr, "keep.test", keep)

			// Same file, a.test's certificate now broken, plus a new router.
			tr.WriteDynamic("panel", panelYAML(up.URL, append(hosts, "new.test"), tc.ref(tr), inlineRef(keep)))
			tr.WaitForRouter(routerName("new.test")+"@file", reloadTimeout)
			tr.WaitForLog(tc.wantLog, reloadTimeout)

			// The old certificate is gone, not kept.
			tr.WaitForChain("a.test", func(c []*x509.Certificate) error {
				if cn := c[0].Subject.CommonName; cn != defaultCertCN {
					return fmt.Errorf("still serving %q (serial %v), want the default certificate", cn, c[0].SerialNumber)
				}
				return nil
			}, reloadTimeout)
			// The valid certificate in the same file is unaffected.
			assertServes(tr, "keep.test", keep)

			// The API shows nothing wrong: routers enabled, no errors anywhere.
			routers, err := tr.Routers()
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range routers {
				if strings.HasSuffix(r.Name, "@file") && (r.Status != "enabled" || len(r.Errors) > 0) {
					t.Errorf("router %s: status %q errors %v; the API is expected to show no problem", r.Name, r.Status, r.Errors)
				}
			}
			// Only the valid certificate is counted; the broken one leaves no trace.
			overview, err := tr.APIGet("/api/overview")
			if err != nil {
				t.Fatal(err)
			}
			var ov struct {
				Certificates struct{ Total, Errors int } `json:"certificates"`
			}
			if err := json.Unmarshal([]byte(overview), &ov); err != nil {
				t.Fatal(err)
			}
			if ov.Certificates.Total != 1 || ov.Certificates.Errors != 0 {
				t.Errorf("/api/overview certificates = %+v, want 1 certificate (keep.test) and no errors", ov.Certificates)
			}
		})
	}
}
