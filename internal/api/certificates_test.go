package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/store"
	"github.com/mitto98/homelab-proxy-manager/internal/testcert"
)

// certBody builds a request body; extra is spliced in, for fields the client
// must not control.
func certBody(name string, c testcert.Cert, extra string) string {
	b, _ := json.Marshal(map[string]string{"name": name, "certificatePem": c.CertPEM, "privateKey": c.KeyPEM})
	if extra == "" {
		return string(b)
	}
	return string(b)[:len(b)-1] + "," + extra + "}"
}

func certUpdateBody(name, certPEM, keyPEM string) string {
	m := map[string]string{"name": name, "certificatePem": certPEM}
	if keyPEM != "" {
		m["privateKey"] = keyPEM
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func decodeCert(t *testing.T, res *http.Response) CustomCertificate {
	t.Helper()
	var c CustomCertificate
	if err := json.NewDecoder(res.Body).Decode(&c); err != nil {
		t.Fatalf("decode certificate: %v", err)
	}
	return c
}

// keyBody returns a line of the key's base64, which must never appear in a response.
func keyLine(c testcert.Cert) string {
	for _, l := range strings.Split(c.KeyPEM, "\n") {
		if l != "" && !strings.HasPrefix(l, "-----") {
			return l
		}
	}
	return ""
}

// bodyOf reads and returns a response body, failing if it holds key material.
func bodyOf(t *testing.T, res *http.Response, keys ...testcert.Cert) string {
	t.Helper()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if strings.Contains(string(b), keyLine(k)) || strings.Contains(string(b), "PRIVATE KEY") || strings.Contains(strings.ToLower(string(b)), "privatekey") {
			t.Errorf("%s %s returned key material: %s", res.Request.Method, res.Request.URL.Path, b)
		}
	}
	return string(b)
}

func upload(t *testing.T, c *http.Client, ts *httptest.Server, name string, cert testcert.Cert) CustomCertificate {
	t.Helper()
	res := do(t, c, "POST", ts.URL+"/api/custom-certificates", certBody(name, cert, ""))
	if res.StatusCode != 201 {
		t.Fatalf("upload %s: %d %s", name, res.StatusCode, bodyOf(t, res))
	}
	return decodeCert(t, res)
}

func TestCustomCertificateLifecycleNeverReturnsTheKey(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	ts, st := newServerAt(t, data)
	c := signedIn(t, ts)

	// An empty list is [] (not null).
	res := do(t, c, "GET", ts.URL+"/api/custom-certificates", "")
	if res.StatusCode != 200 || strings.TrimSpace(bodyOf(t, res)) != "[]" {
		t.Fatalf("empty list: %d", res.StatusCode)
	}

	notAfter := time.Now().Add(45 * 24 * time.Hour).Truncate(time.Second)
	cert := testcert.SelfSigned(t, testcert.Options{NotAfter: notAfter}, "App.Example.com", "*.example.org")
	// Fields the client must not control are ignored: domains, notAfter, id.
	res = do(t, c, "POST", ts.URL+"/api/custom-certificates", certBody("Wild", cert,
		`"domains":["evil.example"],"notAfter":"2099-01-01T00:00:00Z","id":77`))
	if res.StatusCode != 201 {
		t.Fatalf("upload: %d %s", res.StatusCode, bodyOf(t, res))
	}
	restarted(t, res) // the header is declared (the first write of traefik.yml may report true)
	raw := bodyOf(t, res, cert)
	var created CustomCertificate
	if err := json.Unmarshal([]byte(raw), &created); err != nil {
		t.Fatal(err)
	}
	if created.Id == 77 || created.Name != "Wild" {
		t.Errorf("created: %+v", created)
	}
	if want := []string{"app.example.com", "*.example.org"}; !reflect.DeepEqual(created.Domains, want) {
		t.Errorf("domains %v: the server must derive them from the certificate, want %v", created.Domains, want)
	}
	if !created.NotAfter.Equal(notAfter) {
		t.Errorf("notAfter %v, want the certificate's %v", created.NotAfter, notAfter)
	}
	if created.CertificatePem == "" || strings.Contains(created.CertificatePem, "PRIVATE") {
		t.Errorf("certificatePem: %q", created.CertificatePem)
	}

	url := fmt.Sprintf("%s/api/custom-certificates/%d", ts.URL, created.Id)
	for _, u := range []string{url, ts.URL + "/api/custom-certificates"} {
		res := do(t, c, "GET", u, "")
		if res.StatusCode != 200 {
			t.Fatalf("GET %s: %d", u, res.StatusCode)
		}
		bodyOf(t, res, cert)
	}
	var got CustomCertificate
	json.NewDecoder(do(t, c, "GET", url, "").Body).Decode(&got)
	if !reflect.DeepEqual(got, created) {
		t.Errorf("get differs from create:\n got  %+v\n want %+v", got, created)
	}
	if res := do(t, c, "GET", ts.URL+"/api/custom-certificates/999", ""); res.StatusCode != 404 {
		t.Errorf("unknown id: %d", res.StatusCode)
	}

	// The key is stored encrypted and is not on disk until a host uses the certificate.
	if _, err := os.Stat(filepath.Join(data, "certs")); err == nil {
		t.Error("certs/ exists although no host uses a certificate")
	}
	var stored []byte
	if err := st.WithTx(context.Background(), func(tx *store.Tx) (err error) {
		stored, err = tx.CertificatePrivateKey(context.Background(), created.Id)
		return err
	}); err != nil || string(stored) != cert.KeyPEM {
		t.Errorf("stored key: %v", err)
	}

	// Rename only: the same certificate, no key sent.
	res = do(t, c, "PUT", url, certUpdateBody("Renamed", created.CertificatePem, ""))
	if res.StatusCode != 200 {
		t.Fatalf("rename: %d %s", res.StatusCode, bodyOf(t, res))
	}
	if restarted(t, res) {
		t.Error("a certificate change never restarts Traefik")
	}
	if renamed := decodeCert(t, res); renamed.Id != created.Id || renamed.Name != "Renamed" {
		t.Errorf("renamed: %+v", renamed)
	}

	// Delete.
	res = do(t, c, "DELETE", url, "")
	if res.StatusCode != 204 {
		t.Fatalf("delete: %d", res.StatusCode)
	}
	restarted(t, res) // the header must be there
	if res := do(t, c, "GET", url, ""); res.StatusCode != 404 {
		t.Errorf("after delete: %d", res.StatusCode)
	}
	if res := do(t, c, "DELETE", url, ""); res.StatusCode != 404 {
		t.Errorf("delete twice: %d", res.StatusCode)
	}
}

// Every way an upload can be refused, as the API reports it.
func TestCustomCertificateUploadValidation(t *testing.T) {
	ts := newServer(t)
	c := signedIn(t, ts)
	now := time.Now()
	good := testcert.SelfSigned(t, testcert.Options{}, "a.example.com")
	other := testcert.SelfSigned(t, testcert.Options{}, "a.example.com")
	ca := testcert.NewCA(t, "CA")
	chained := ca.Issue(t, testcert.Options{}, "a.example.com")
	expired := testcert.SelfSigned(t, testcert.Options{NotBefore: now.Add(-48 * time.Hour), NotAfter: now.Add(-time.Hour)}, "a.example.com")
	noSAN := testcert.SelfSigned(t, testcert.Options{NoSAN: true}, "a.example.com")
	upload(t, c, ts, "taken", good)

	post := func(name, cert, key string) *http.Response {
		b, _ := json.Marshal(map[string]string{"name": name, "certificatePem": cert, "privateKey": key})
		return do(t, c, "POST", ts.URL+"/api/custom-certificates", string(b))
	}
	cases := []struct {
		name   string
		res    *http.Response
		status int
		field  string
	}{
		{"empty name", post("", good.CertPEM, good.KeyPEM), 400, "name"},
		{"blank name", post("   ", good.CertPEM, good.KeyPEM), 400, "name"},
		{"long name", post(strings.Repeat("n", 65), good.CertPEM, good.KeyPEM), 400, "name"},
		{"taken name, other case", post("TAKEN", other.CertPEM, other.KeyPEM), 409, "name"},
		{"no certificate", post("n", "", good.KeyPEM), 400, "certificatePem"},
		{"certificate is not PEM", post("n", "hello", good.KeyPEM), 400, "certificatePem"},
		{"private key in the certificate field", post("n", good.KeyPEM, good.KeyPEM), 400, "certificatePem"},
		{"chain in the wrong order", post("n", ca.PEM+chained.CertPEM, chained.KeyPEM), 400, "certificatePem"},
		{"expired", post("n", expired.CertPEM, expired.KeyPEM), 400, "certificatePem"},
		{"no DNS names", post("n", noSAN.CertPEM, noSAN.KeyPEM), 400, "certificatePem"},
		{"no key", post("n", good.CertPEM, ""), 400, "privateKey"},
		{"key is not PEM", post("n", good.CertPEM, "nope"), 400, "privateKey"},
		{"key of another certificate", post("n", other.CertPEM, good.KeyPEM), 400, "privateKey"},
		{"encrypted key", post("n", good.CertPEM, "-----BEGIN ENCRYPTED PRIVATE KEY-----\nAAAA\n-----END ENCRYPTED PRIVATE KEY-----\n"), 400, "privateKey"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.res.StatusCode != tc.status {
				t.Fatalf("status %d, want %d", tc.res.StatusCode, tc.status)
			}
			e := decodeError(t, tc.res)
			if e.Field == nil || *e.Field != tc.field {
				t.Errorf("field %v, want %q (%s)", e.Field, tc.field, e.Error)
			}
		})
	}
	// A body without the privateKey property at all.
	b, _ := json.Marshal(map[string]string{"name": "n", "certificatePem": good.CertPEM})
	res := do(t, c, "POST", ts.URL+"/api/custom-certificates", string(b))
	if e := decodeError(t, res); res.StatusCode != 400 || e.Field == nil || *e.Field != "privateKey" {
		t.Errorf("missing key: %d %+v", res.StatusCode, e)
	}
	if res := do(t, c, "POST", ts.URL+"/api/custom-certificates", `{"name":`); res.StatusCode != 400 {
		t.Errorf("malformed body: %d", res.StatusCode)
	}
	// Nothing was stored by any failure.
	var list []CustomCertificate
	json.NewDecoder(do(t, c, "GET", ts.URL+"/api/custom-certificates", "").Body).Decode(&list)
	if len(list) != 1 {
		t.Errorf("%d certificates stored, want only the first", len(list))
	}
}

func TestCustomCertificateReplacement(t *testing.T) {
	ts := newServer(t)
	c := signedIn(t, ts)
	first := testcert.SelfSigned(t, testcert.Options{Serial: 1}, "a.example.com")
	created := upload(t, c, ts, "c", first)
	url := fmt.Sprintf("%s/api/custom-certificates/%d", ts.URL, created.Id)

	// A new certificate with a new key, under the same id.
	second := testcert.SelfSigned(t, testcert.Options{Serial: 2, NotAfter: time.Now().Add(400 * 24 * time.Hour)}, "a.example.com", "b.example.com")
	res := do(t, c, "PUT", url, certUpdateBody("c", second.CertPEM, second.KeyPEM))
	if res.StatusCode != 200 {
		t.Fatalf("replace: %d %s", res.StatusCode, bodyOf(t, res))
	}
	got := decodeCert(t, res)
	if got.Id != created.Id || !reflect.DeepEqual(got.Domains, []string{"a.example.com", "b.example.com"}) || !got.NotAfter.After(created.NotAfter) {
		t.Errorf("replaced: %+v", got)
	}

	// A new certificate for the stored key (a renewal that reuses the key) is
	// accepted without sending the key, and one for another key is refused.
	renewed := testcert.Cert{CertPEM: reissue(t, second), KeyPEM: second.KeyPEM}
	if res := do(t, c, "PUT", url, certUpdateBody("c", renewed.CertPEM, "")); res.StatusCode != 200 {
		t.Errorf("renewal with the stored key: %d %s", res.StatusCode, bodyOf(t, res))
	}
	stranger := testcert.SelfSigned(t, testcert.Options{}, "a.example.com", "b.example.com")
	res = do(t, c, "PUT", url, certUpdateBody("c", stranger.CertPEM, ""))
	if e := decodeError(t, res); res.StatusCode != 400 || e.Field == nil || *e.Field != "privateKey" {
		t.Errorf("certificate that does not match the stored key: %d %+v", res.StatusCode, e)
	}
	// The same checks as an upload.
	expired := testcert.SelfSigned(t, testcert.Options{NotBefore: time.Now().Add(-48 * time.Hour), NotAfter: time.Now().Add(-time.Hour)}, "a.example.com")
	res = do(t, c, "PUT", url, certUpdateBody("c", expired.CertPEM, expired.KeyPEM))
	if e := decodeError(t, res); res.StatusCode != 400 || e.Field == nil || *e.Field != "certificatePem" {
		t.Errorf("expired: %d %+v", res.StatusCode, e)
	}
	if res := do(t, c, "PUT", url, certUpdateBody("", second.CertPEM, "")); res.StatusCode != 400 {
		t.Errorf("empty name: %d", res.StatusCode)
	}
	if res := do(t, c, "PUT", ts.URL+"/api/custom-certificates/999", certUpdateBody("c", second.CertPEM, second.KeyPEM)); res.StatusCode != 404 {
		t.Errorf("unknown id: %d", res.StatusCode)
	}
	// A name another certificate has.
	other := upload(t, c, ts, "other", testcert.SelfSigned(t, testcert.Options{}, "x.example.com"))
	res = do(t, c, "PUT", fmt.Sprintf("%s/api/custom-certificates/%d", ts.URL, other.Id), certUpdateBody("C", renewed.CertPEM, renewed.KeyPEM))
	var conflict CertificateConflict
	json.NewDecoder(res.Body).Decode(&conflict)
	if res.StatusCode != 409 || conflict.Field == nil || *conflict.Field != "name" {
		t.Errorf("name taken: %d %+v", res.StatusCode, conflict)
	}
}

// reissue returns a certificate for the same key and names as c with another serial.
func reissue(t *testing.T, c testcert.Cert) string {
	t.Helper()
	return testcert.Reissue(t, c, 3)
}

func hostBodyWithCert(domain string, certID int64, extra string) string {
	return fmt.Sprintf(`{"entrypointIds":[1],"domains":[%q],"upstreamScheme":"http","upstreamHost":"192.168.1.20","upstreamPort":8080,"customCertificateId":%d%s}`,
		domain, certID, extra)
}

func TestHostsUseCustomCertificates(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	ts, _ := newServerAt(t, data)
	c := signedIn(t, ts)
	wild := upload(t, c, ts, "wild", testcert.SelfSigned(t, testcert.Options{}, "*.example.com", "exact.example.org"))
	resolver := decodeResolver(t, do(t, c, "POST", ts.URL+"/api/acme-resolvers", goodResolver))

	// A covered host works, and force HTTPS and HSTS need no resolver now.
	res := do(t, c, "POST", ts.URL+"/api/hosts", hostBodyWithCert("app.example.com", wild.Id, `,"forceHttps":true,"hstsEnabled":true`))
	if res.StatusCode != 201 {
		t.Fatalf("create: %d %s", res.StatusCode, bodyOf(t, res))
	}
	if restarted(t, res) {
		t.Error("choosing a certificate must not restart Traefik")
	}
	h := decodeHost(t, res)
	if h.CustomCertificateId == nil || *h.CustomCertificateId != wild.Id || h.AcmeResolverId != nil || !h.ForceHttps {
		t.Fatalf("host: %+v", h)
	}
	hostURL := fmt.Sprintf("%s/api/hosts/%d", ts.URL, h.Id)
	var got Host
	json.NewDecoder(do(t, c, "GET", hostURL, "").Body).Decode(&got)
	if !reflect.DeepEqual(got, h) {
		t.Errorf("get differs: %+v vs %+v", got, h)
	}

	// The rendered files: a tls router and a certificate under certs/, not in dynamic/.
	dyn, _ := os.ReadFile(filepath.Join(data, "dynamic", "panel.yml"))
	files, _ := os.ReadDir(filepath.Join(data, "certs"))
	if len(files) != 1 || !strings.Contains(string(dyn), "tls: {}") || !strings.Contains(string(dyn), filepath.Join(data, "certs", files[0].Name())) {
		t.Errorf("panel.yml / certs: %v\n%s", files, dyn)
	}

	// Uncovered domains are refused, on create and on update, with the field to show it on.
	for domain, ok := range map[string]bool{
		"b.example.com":     true,
		"exact.example.org": true,
		"example.com":       false,
		"a.b.example.com":   false,
		"other.org":         false,
	} {
		res := do(t, c, "POST", ts.URL+"/api/hosts", hostBodyWithCert(domain, wild.Id, ""))
		if ok && res.StatusCode != 201 {
			t.Errorf("%s: %d, want it served by the certificate", domain, res.StatusCode)
		}
		if !ok {
			e := decodeError(t, res)
			if res.StatusCode != 400 || e.Field == nil || *e.Field != "customCertificateId" || !strings.Contains(e.Error, domain) {
				t.Errorf("%s: %d %+v, want a customCertificateId error naming it", domain, res.StatusCode, e)
			}
		}
	}
	res = do(t, c, "PUT", hostURL, fmt.Sprintf(`{"entrypointIds":[1],"domains":["app.example.com","uncovered.org"],"upstreamScheme":"http","upstreamHost":"h","upstreamPort":80,"customCertificateId":%d}`, wild.Id))
	if e := decodeError(t, res); res.StatusCode != 400 || e.Field == nil || *e.Field != "customCertificateId" {
		t.Errorf("update with an uncovered domain: %d %+v", res.StatusCode, e)
	}

	// Unknown certificate, both sources, a non-positive id.
	for name, body := range map[string]string{
		"unknown": hostBodyWithCert("z.example.com", 999, ""),
		"both":    hostBodyWithCert("z.example.com", wild.Id, fmt.Sprintf(`,"acmeResolverId":%d`, resolver.Id)),
		"zero":    hostBodyWithCert("z.example.com", 0, ""),
		"no cert": goodHost[:len(goodHost)-1] + `,"forceHttps":true}`,
	} {
		res := do(t, c, "POST", ts.URL+"/api/hosts", body)
		e := decodeError(t, res)
		wantField := "customCertificateId"
		if name == "no cert" {
			wantField = "forceHttps"
		}
		if res.StatusCode != 400 || e.Field == nil || *e.Field != wantField {
			t.Errorf("%s: %d %+v, want 400 on %s", name, res.StatusCode, e, wantField)
		}
	}
	// null clears it.
	res = do(t, c, "PUT", hostURL, `{"entrypointIds":[1],"domains":["app.example.com"],"upstreamScheme":"http","upstreamHost":"h","upstreamPort":80,"customCertificateId":null}`)
	if res.StatusCode != 200 || decodeHost(t, res).CustomCertificateId != nil {
		t.Errorf("clear: %d", res.StatusCode)
	}
}

func TestCustomCertificateInUseAndNarrowing(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	ts, _ := newServerAt(t, data)
	c := signedIn(t, ts)
	wild := testcert.SelfSigned(t, testcert.Options{}, "*.example.com")
	created := upload(t, c, ts, "wild", wild)
	url := fmt.Sprintf("%s/api/custom-certificates/%d", ts.URL, created.Id)
	h1 := decodeHost(t, do(t, c, "POST", ts.URL+"/api/hosts", hostBodyWithCert("one.example.com", created.Id, "")))
	do(t, c, "POST", ts.URL+"/api/hosts", hostBodyWithCert("two.example.com", created.Id, ""))
	filesBefore, _ := os.ReadDir(filepath.Join(data, "certs"))
	dynBefore, _ := os.ReadFile(filepath.Join(data, "dynamic", "panel.yml"))

	// Delete: 409 listing the hosts' domains; nothing changes.
	res := do(t, c, "DELETE", url, "")
	var conflict CertificateConflict
	json.NewDecoder(res.Body).Decode(&conflict)
	if res.StatusCode != 409 || conflict.Domains == nil || !reflect.DeepEqual(*conflict.Domains, []string{"one.example.com", "two.example.com"}) {
		t.Fatalf("delete in use: %d %+v", res.StatusCode, conflict)
	}

	// Narrowing the SANs under hosts that use them: 409 with the uncovered domains.
	narrow := testcert.SelfSigned(t, testcert.Options{}, "one.example.com")
	res = do(t, c, "PUT", url, certUpdateBody("wild", narrow.CertPEM, narrow.KeyPEM))
	conflict = CertificateConflict{}
	json.NewDecoder(res.Body).Decode(&conflict)
	if res.StatusCode != 409 || conflict.Domains == nil || !reflect.DeepEqual(*conflict.Domains, []string{"two.example.com"}) ||
		conflict.Field == nil || *conflict.Field != "certificatePem" {
		t.Fatalf("narrowing: %d %+v", res.StatusCode, conflict)
	}
	// Both left every file and the stored certificate alone.
	filesAfter, _ := os.ReadDir(filepath.Join(data, "certs"))
	dynAfter, _ := os.ReadFile(filepath.Join(data, "dynamic", "panel.yml"))
	if len(filesAfter) != len(filesBefore) || filesAfter[0].Name() != filesBefore[0].Name() || string(dynAfter) != string(dynBefore) {
		t.Error("a refused change altered the generated files")
	}
	var still CustomCertificate
	json.NewDecoder(do(t, c, "GET", url, "").Body).Decode(&still)
	if !reflect.DeepEqual(still.Domains, []string{"*.example.com"}) {
		t.Errorf("a refused update changed the certificate: %+v", still)
	}

	// Widening is fine, and the file Traefik reads follows under a new name.
	wider := testcert.SelfSigned(t, testcert.Options{Serial: 5}, "*.example.com", "extra.example.org")
	if res := do(t, c, "PUT", url, certUpdateBody("wild", wider.CertPEM, wider.KeyPEM)); res.StatusCode != 200 {
		t.Fatalf("widen: %d %s", res.StatusCode, bodyOf(t, res))
	}
	filesNow, _ := os.ReadDir(filepath.Join(data, "certs"))
	if len(filesNow) != 1 || filesNow[0].Name() == filesBefore[0].Name() {
		t.Errorf("certs/ after replacement: %v (was %v)", filesNow, filesBefore)
	}
	if got, _ := os.ReadFile(filepath.Join(data, "certs", filesNow[0].Name())); !strings.Contains(string(got), strings.TrimSpace(wider.KeyPEM)) {
		t.Error("the file Traefik reads does not hold the replacement key")
	}
	// The hosts kept their reference.
	var kept Host
	json.NewDecoder(do(t, c, "GET", fmt.Sprintf("%s/api/hosts/%d", ts.URL, h1.Id), "").Body).Decode(&kept)
	if kept.CustomCertificateId == nil || *kept.CustomCertificateId != created.Id {
		t.Errorf("host lost its certificate: %+v", kept)
	}
}

func TestViewerReadsCertificatesButCannotChangeThem(t *testing.T) {
	ts, st := newServerAt(t, filepath.Join(t.TempDir(), "data"))
	admin := signedIn(t, ts)
	cert := testcert.SelfSigned(t, testcert.Options{}, "a.example.com")
	created := upload(t, admin, ts, "c", cert)
	viewer := &http.Client{Jar: viewerJar(t, ts, sessionFor(t, st, "viewer"))}

	for _, u := range []string{"/api/custom-certificates", fmt.Sprintf("/api/custom-certificates/%d", created.Id)} {
		res := do(t, viewer, "GET", ts.URL+u, "")
		if res.StatusCode != 200 {
			t.Errorf("viewer GET %s: %d", u, res.StatusCode)
		}
		bodyOf(t, res, cert)
	}
	if res := do(t, viewer, "POST", ts.URL+"/api/custom-certificates", certBody("n", cert, "")); res.StatusCode != 403 {
		t.Errorf("viewer POST: %d", res.StatusCode)
	}
	url := fmt.Sprintf("%s/api/custom-certificates/%d", ts.URL, created.Id)
	if res := do(t, viewer, "PUT", url, certUpdateBody("x", created.CertificatePem, "")); res.StatusCode != 403 {
		t.Errorf("viewer PUT: %d", res.StatusCode)
	}
	if res := do(t, viewer, "DELETE", url, ""); res.StatusCode != 403 {
		t.Errorf("viewer DELETE: %d", res.StatusCode)
	}
}

// viewerJar is a cookie jar holding the given session for the test server.
func viewerJar(t *testing.T, ts *httptest.Server, cookie *http.Cookie) http.CookieJar {
	t.Helper()
	jar, _ := newJar()
	u, _ := url.Parse(ts.URL)
	jar.SetCookies(u, []*http.Cookie{cookie})
	return jar
}
