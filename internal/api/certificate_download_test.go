package api

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/testcert"
)

// pemBlocks returns the types of the PEM blocks in s, in order.
func pemBlocks(t *testing.T, s string) []string {
	t.Helper()
	var types []string
	rest := []byte(s)
	for {
		var b *pem.Block
		b, rest = pem.Decode(rest)
		if b == nil {
			break
		}
		types = append(types, b.Type)
	}
	if strings.TrimSpace(string(rest)) != "" {
		t.Fatalf("trailing data after the PEM blocks: %q", rest)
	}
	return types
}

func TestDownloadLocallyIssuedCertificate(t *testing.T) {
	ts, _ := newServerAt(t, filepath.Join(t.TempDir(), "data"))
	c := signedIn(t, ts)

	res := do(t, c, "POST", ts.URL+"/api/certificate-authorities/generate",
		`{"name":"Home","commonName":"Home Lab CA","validityYears":5}`)
	if res.StatusCode != 201 {
		t.Fatalf("generate: %d %s", res.StatusCode, bodyOf(t, res))
	}
	ca := decodeAuthority(t, res)
	caPEM := bodyOf(t, do(t, c, "GET", fmt.Sprintf("%s/api/certificate-authorities/%d/certificate", ts.URL, ca.Id), ""))

	res = do(t, c, "POST", fmt.Sprintf("%s/api/certificate-authorities/%d/issue", ts.URL, ca.Id),
		`{"name":"pve","domains":["pve.home.lan"],"validityDays":90}`)
	if res.StatusCode != 201 {
		t.Fatalf("issue: %d %s", res.StatusCode, bodyOf(t, res))
	}
	var issued CustomCertificate
	json.NewDecoder(res.Body).Decode(&issued)
	base := fmt.Sprintf("%s/api/custom-certificates/%d", ts.URL, issued.Id)

	// The chain is the leaf, then the CA, and nothing secret.
	res = do(t, c, "GET", base+"/certificate", "")
	chain := bodyOf(t, res)
	if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "application/x-pem-file") {
		t.Fatalf("chain: %d %q", res.StatusCode, res.Header.Get("Content-Type"))
	}
	if got := strings.Join(pemBlocks(t, chain), ","); got != "CERTIFICATE,CERTIFICATE" {
		t.Fatalf("chain blocks: %s", got)
	}
	if !strings.HasPrefix(chain, strings.TrimSpace(issued.CertificatePem)) || !strings.HasSuffix(chain, caPEM) {
		t.Fatalf("chain is not the leaf followed by the CA:\n%s", chain)
	}

	// The key matches the leaf, and no cache may keep it.
	res = do(t, c, "GET", base+"/private-key", "")
	key := bodyOf(t, res)
	if res.StatusCode != 200 || res.Header.Get("Cache-Control") != "no-store" ||
		!strings.HasPrefix(res.Header.Get("Content-Type"), "application/x-pem-file") {
		t.Fatalf("key: %d cache=%q type=%q", res.StatusCode, res.Header.Get("Cache-Control"), res.Header.Get("Content-Type"))
	}
	if got := strings.Join(pemBlocks(t, key), ","); got != "PRIVATE KEY" {
		t.Fatalf("key blocks: %s", got)
	}
	pair, err := tls.X509KeyPair([]byte(chain), []byte(key))
	if err != nil {
		t.Fatalf("the downloaded chain and key are not a pair: %v", err)
	}
	// What another system receives verifies against the CA on its own.
	leaf, _ := x509.ParseCertificate(pair.Certificate[0])
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM([]byte(caPEM))
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: "pve.home.lan"}); err != nil {
		t.Fatalf("leaf does not verify: %v", err)
	}

	// A reissue changes the key, and the download follows it.
	if res = do(t, c, "POST", base+"/reissue", `{"validityDays":30}`); res.StatusCode != 200 {
		t.Fatalf("reissue: %d", res.StatusCode)
	}
	if again := bodyOf(t, do(t, c, "GET", base+"/private-key", "")); again == key {
		t.Error("the key did not change after a reissue")
	}

	if res = do(t, c, "GET", ts.URL+"/api/custom-certificates/999/certificate", ""); res.StatusCode != 404 {
		t.Errorf("chain of an unknown certificate: %d", res.StatusCode)
	}
	if res = do(t, c, "GET", ts.URL+"/api/custom-certificates/999/private-key", ""); res.StatusCode != 404 {
		t.Errorf("key of an unknown certificate: %d", res.StatusCode)
	}
}

// An uploaded certificate's chain is served as uploaded, and its key never.
func TestDownloadUploadedCertificate(t *testing.T) {
	ts, _ := newServerAt(t, filepath.Join(t.TempDir(), "data"))
	c := signedIn(t, ts)
	cert := testcert.SelfSigned(t, testcert.Options{}, "x.example.com")
	up := upload(t, c, ts, "uploaded", cert)
	base := fmt.Sprintf("%s/api/custom-certificates/%d", ts.URL, up.Id)

	res := do(t, c, "GET", base+"/certificate", "")
	if body := bodyOf(t, res); res.StatusCode != 200 || body != up.CertificatePem {
		t.Errorf("chain of an upload: %d %q", res.StatusCode, body)
	}
	res = do(t, c, "GET", base+"/private-key", "")
	body := bodyOf(t, res)
	if res.StatusCode != 400 || strings.Contains(body, "PRIVATE KEY") {
		t.Fatalf("key of an upload: %d %s", res.StatusCode, body)
	}
	var e Error
	json.Unmarshal([]byte(body), &e)
	if e.Field == nil || *e.Field != "authorityId" {
		t.Errorf("error field: %+v", e)
	}
}
