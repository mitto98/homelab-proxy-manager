package api

import (
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/testcert"
)

func decodeAuthority(t *testing.T, res *http.Response) CertificateAuthority {
	t.Helper()
	var a CertificateAuthority
	if err := json.NewDecoder(res.Body).Decode(&a); err != nil {
		t.Fatalf("decode authority: %v", err)
	}
	return a
}

func parsePEMCert(t *testing.T, p string) *x509.Certificate {
	t.Helper()
	b, _ := pem.Decode([]byte(p))
	if b == nil {
		t.Fatalf("no PEM in %q", p)
	}
	c, err := x509.ParseCertificate(b.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCertificateAuthorityGenerateIssueReissueDelete(t *testing.T) {
	ts, _ := newServerAt(t, filepath.Join(t.TempDir(), "data"))
	c := signedIn(t, ts)

	res := do(t, c, "GET", ts.URL+"/api/certificate-authorities", "")
	if res.StatusCode != 200 || strings.TrimSpace(bodyOf(t, res)) != "[]" {
		t.Fatalf("empty list: %d", res.StatusCode)
	}

	res = do(t, c, "POST", ts.URL+"/api/certificate-authorities/generate",
		`{"name":"Home","commonName":"Home Lab CA","validityYears":5}`)
	if res.StatusCode != 201 {
		t.Fatalf("generate: %d %s", res.StatusCode, bodyOf(t, res))
	}
	raw := bodyOf(t, res)
	if strings.Contains(raw, "PRIVATE KEY") || strings.Contains(strings.ToLower(raw), "privatekey") {
		t.Fatalf("generate returned key material: %s", raw)
	}
	var ca CertificateAuthority
	json.Unmarshal([]byte(raw), &ca)
	if ca.Name != "Home" || ca.Subject != "Home Lab CA" {
		t.Fatalf("authority: %+v", ca)
	}
	base := fmt.Sprintf("%s/api/certificate-authorities/%d", ts.URL, ca.Id)

	// Same name again, ignoring case.
	res = do(t, c, "POST", ts.URL+"/api/certificate-authorities/generate",
		`{"name":"HOME","commonName":"x","validityYears":1}`)
	if res.StatusCode != 409 {
		t.Errorf("duplicate name: %d", res.StatusCode)
	}

	// The download is the public certificate only.
	res = do(t, c, "GET", base+"/certificate", "")
	pemText := bodyOf(t, res)
	if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "application/x-pem-file") ||
		!strings.HasPrefix(pemText, "-----BEGIN CERTIFICATE-----") || strings.Contains(pemText, "PRIVATE") {
		t.Fatalf("download: %d %q %q", res.StatusCode, res.Header.Get("Content-Type"), pemText)
	}

	// Issue: stored as a custom certificate linked to the authority.
	res = do(t, c, "POST", base+"/issue", `{"name":"nas","domains":["NAS.home.lan","*.apps.home.lan"],"validityDays":90}`)
	if res.StatusCode != 201 {
		t.Fatalf("issue: %d %s", res.StatusCode, bodyOf(t, res))
	}
	raw = bodyOf(t, res)
	if strings.Contains(raw, "PRIVATE KEY") {
		t.Fatalf("issue returned key material: %s", raw)
	}
	var cert CustomCertificate
	json.Unmarshal([]byte(raw), &cert)
	if cert.AuthorityId == nil || *cert.AuthorityId != ca.Id || strings.Join(cert.Domains, ",") != "nas.home.lan,*.apps.home.lan" {
		t.Fatalf("issued: %+v", cert)
	}
	pool := x509.NewCertPool()
	pool.AddCert(parsePEMCert(t, pemText))
	leaf := parsePEMCert(t, cert.CertificatePem)
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: "nas.home.lan"}); err != nil {
		t.Fatalf("issued certificate does not verify against the CA: %v", err)
	}
	// It also shows in the custom certificates list.
	res = do(t, c, "GET", fmt.Sprintf("%s/api/custom-certificates/%d", ts.URL, cert.Id), "")
	if res.StatusCode != 200 {
		t.Fatalf("get issued: %d", res.StatusCode)
	}
	if res = do(t, c, "POST", base+"/issue", `{"name":"NAS","domains":["a.lan"],"validityDays":30}`); res.StatusCode != 409 {
		t.Errorf("issue with a taken name: %d", res.StatusCode)
	}
	if res = do(t, c, "POST", base+"/issue", `{"name":"long","domains":["a.lan"],"validityDays":825}`); res.StatusCode != 200 && res.StatusCode != 201 {
		t.Errorf("825 days within a 5 year CA: %d", res.StatusCode)
	}
	if res = do(t, c, "POST", base+"/issue", `{"name":"bad","domains":["not a host"],"validityDays":30}`); res.StatusCode != 400 {
		t.Errorf("bad domain: %d", res.StatusCode)
	}

	// Reissue: same id and names, new certificate.
	res = do(t, c, "POST", fmt.Sprintf("%s/api/custom-certificates/%d/reissue", ts.URL, cert.Id), `{"validityDays":30}`)
	if res.StatusCode != 200 {
		t.Fatalf("reissue: %d %s", res.StatusCode, bodyOf(t, res))
	}
	again := decodeCert(t, res)
	if again.Id != cert.Id || again.CertificatePem == cert.CertificatePem || strings.Join(again.Domains, ",") != strings.Join(cert.Domains, ",") {
		t.Errorf("reissued: %+v", again)
	}

	// The authority cannot go while certificates it signed exist.
	res = do(t, c, "DELETE", base, "")
	if res.StatusCode != 409 || !strings.Contains(bodyOf(t, res), "nas") {
		t.Errorf("delete in use: %d", res.StatusCode)
	}
	for _, id := range []int64{cert.Id} {
		do(t, c, "DELETE", fmt.Sprintf("%s/api/custom-certificates/%d", ts.URL, id), "")
	}
	// the "long" certificate remains, so delete it too
	var list []CustomCertificate
	json.NewDecoder(do(t, c, "GET", ts.URL+"/api/custom-certificates", "").Body).Decode(&list)
	for _, l := range list {
		do(t, c, "DELETE", fmt.Sprintf("%s/api/custom-certificates/%d", ts.URL, l.Id), "")
	}
	if res = do(t, c, "DELETE", base, ""); res.StatusCode != 204 {
		t.Errorf("delete: %d", res.StatusCode)
	}
	if res = do(t, c, "GET", base, ""); res.StatusCode != 404 {
		t.Errorf("after delete: %d", res.StatusCode)
	}
}

func TestReissueNeedsAnAuthorityCertificate(t *testing.T) {
	ts, _ := newServerAt(t, filepath.Join(t.TempDir(), "data"))
	c := signedIn(t, ts)
	up := upload(t, c, ts, "uploaded", testcert.SelfSigned(t, testcert.Options{}, "x.example.com"))
	res := do(t, c, "POST", fmt.Sprintf("%s/api/custom-certificates/%d/reissue", ts.URL, up.Id), `{"validityDays":30}`)
	if res.StatusCode != 400 || !strings.Contains(bodyOf(t, res), "authorityId") {
		t.Errorf("reissue of an upload: %d", res.StatusCode)
	}
	if res = do(t, c, "POST", ts.URL+"/api/certificate-authorities/999/issue", `{"name":"a","domains":["a.lan"],"validityDays":30}`); res.StatusCode != 404 {
		t.Errorf("issue from an unknown authority: %d", res.StatusCode)
	}
}

func TestUploadCertificateAuthority(t *testing.T) {
	ts, _ := newServerAt(t, filepath.Join(t.TempDir(), "data"))
	c := signedIn(t, ts)
	ca := testcert.NewCA(t, "Corp Root")
	key := testcert.EncodeKeyPKCS8(t, ca.Key)
	body := func(name, certPEM, keyPEM string) string {
		b, _ := json.Marshal(map[string]string{"name": name, "certificatePem": certPEM, "privateKey": keyPEM})
		return string(b)
	}

	res := do(t, c, "POST", ts.URL+"/api/certificate-authorities", body("corp", ca.PEM, key))
	if res.StatusCode != 201 {
		t.Fatalf("upload: %d %s", res.StatusCode, bodyOf(t, res))
	}
	a := decodeAuthority(t, res)
	if a.Subject != "Corp Root" {
		t.Errorf("subject %q", a.Subject)
	}
	// An uploaded CA signs certificates like a generated one.
	res = do(t, c, "POST", fmt.Sprintf("%s/api/certificate-authorities/%d/issue", ts.URL, a.Id),
		`{"name":"svc","domains":["svc.corp.lan"],"validityDays":30}`)
	if res.StatusCode != 201 {
		t.Fatalf("issue from uploaded CA: %d %s", res.StatusCode, bodyOf(t, res))
	}

	leaf := testcert.SelfSigned(t, testcert.Options{}, "x.example.com")
	other := testcert.NewCA(t, "Other")
	for name, b := range map[string]string{
		"not a CA":    body("a", leaf.CertPEM, leaf.KeyPEM),
		"wrong key":   body("b", ca.PEM, testcert.EncodeKeyPKCS8(t, other.Key)),
		"missing key": `{"name":"c","certificatePem":` + fmt.Sprintf("%q", ca.PEM) + `}`,
		"no name":     body("", ca.PEM, key),
		"not PEM":     body("d", "hello", key),
	} {
		if res := do(t, c, "POST", ts.URL+"/api/certificate-authorities", b); res.StatusCode != 400 {
			t.Errorf("%s: %d, want 400", name, res.StatusCode)
		}
	}
	if res := do(t, c, "POST", ts.URL+"/api/certificate-authorities", body("CORP", ca.PEM, key)); res.StatusCode != 409 {
		t.Errorf("duplicate name: %d", res.StatusCode)
	}
}
