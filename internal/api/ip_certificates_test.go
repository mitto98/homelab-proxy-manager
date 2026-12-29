package api

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/apply"
	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/secrets"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
	"github.com/mitto98/homelab-proxy-manager/internal/testcert"
	"github.com/mitto98/homelab-proxy-manager/internal/traefik"
)

// ipFixture is a signed-in server with a generated certificate authority.
type ipFixture struct {
	ts    *httptest.Server
	st    *store.Store
	c     *http.Client
	ca    CertificateAuthority
	roots *x509.CertPool
}

func newIPFixture(t *testing.T) ipFixture {
	t.Helper()
	ts, st := newServerAt(t, filepath.Join(t.TempDir(), "data"))
	c := signedIn(t, ts)
	res := do(t, c, "POST", ts.URL+"/api/certificate-authorities/generate",
		`{"name":"Home","commonName":"Home Lab CA","validityYears":5}`)
	if res.StatusCode != 201 {
		t.Fatalf("generate: %d %s", res.StatusCode, bodyOf(t, res))
	}
	ca := decodeAuthority(t, res)
	roots := x509.NewCertPool()
	roots.AddCert(parsePEMCert(t, ca.CertificatePem))
	return ipFixture{ts: ts, st: st, c: c, ca: ca, roots: roots}
}

func issueBody(name string, domains []string) string {
	b, _ := json.Marshal(map[string]any{"name": name, "domains": domains, "validityDays": 90})
	return string(b)
}

func (f ipFixture) issueURL() string {
	return fmt.Sprintf("%s/api/certificate-authorities/%d/issue", f.ts.URL, f.ca.Id)
}

func (f ipFixture) certURL(id int64) string {
	return fmt.Sprintf("%s/api/custom-certificates/%d", f.ts.URL, id)
}

func (f ipFixture) issue(t *testing.T, name string, domains ...string) CustomCertificate {
	t.Helper()
	res := do(t, f.c, "POST", f.issueURL(), issueBody(name, domains))
	if res.StatusCode != 201 {
		t.Fatalf("issue %v: %d %s", domains, res.StatusCode, bodyOf(t, res))
	}
	return decodeCert(t, res)
}

func (f ipFixture) get(t *testing.T, id int64) CustomCertificate {
	t.Helper()
	res := do(t, f.c, "GET", f.certURL(id), "")
	if res.StatusCode != 200 {
		t.Fatalf("get: %d %s", res.StatusCode, bodyOf(t, res))
	}
	return decodeCert(t, res)
}

func (f ipFixture) list(t *testing.T) []CustomCertificate {
	t.Helper()
	res := do(t, f.c, "GET", f.ts.URL+"/api/custom-certificates", "")
	var list []CustomCertificate
	if err := json.NewDecoder(res.Body).Decode(&list); err != nil {
		t.Fatalf("list: %d %v", res.StatusCode, err)
	}
	return list
}

// downloads returns the chain and the key downloads, which must both succeed.
func (f ipFixture) downloads(t *testing.T, id int64) (chain, key string) {
	t.Helper()
	res := do(t, f.c, "GET", f.certURL(id)+"/certificate", "")
	chain = bodyOf(t, res)
	if res.StatusCode != 200 {
		t.Fatalf("chain download: %d %s", res.StatusCode, chain)
	}
	res = do(t, f.c, "GET", f.certURL(id)+"/private-key", "")
	key = bodyOf(t, res)
	if res.StatusCode != 200 {
		t.Fatalf("key download: %d %s", res.StatusCode, key)
	}
	return chain, key
}

// checkServes verifies that the downloads are a pair which the authority vouches
// for, for every name and address in want, and that the addresses are IP SANs.
func (f ipFixture) checkServes(t *testing.T, id int64, want []string) {
	t.Helper()
	chain, key := f.downloads(t, id)
	pair, err := tls.X509KeyPair([]byte(chain), []byte(key))
	if err != nil {
		t.Fatalf("the downloaded chain and key are not a pair: %v", err)
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: f.roots}); err != nil {
		t.Fatalf("verify: %v", err)
	}
	var names, ips []string
	for _, d := range want {
		if net.ParseIP(d) != nil {
			ips = append(ips, d)
		} else {
			names = append(names, d)
		}
		if err := leaf.VerifyHostname(d); err != nil {
			t.Errorf("not valid for %s: %v", d, err)
		}
	}
	var gotIPs []string
	for _, ip := range leaf.IPAddresses {
		gotIPs = append(gotIPs, ip.String())
	}
	if !reflect.DeepEqual(leaf.DNSNames, names) || !reflect.DeepEqual(gotIPs, ips) {
		t.Errorf("SANs: DNS %v IP %v, want DNS %v IP %v", leaf.DNSNames, gotIPs, names, ips)
	}
}

var ipIssueCases = []struct {
	kind       string
	send, want []string
}{
	{"names only", []string{"NAS.home.lan", "*.apps.home.lan"}, []string{"nas.home.lan", "*.apps.home.lan"}},
	{"mixed", []string{"2001:DB8:0::1", "nas.home.lan", "::ffff:10.0.0.12", "*.apps.home.lan", "192.168.1.10"},
		[]string{"2001:db8::1", "nas.home.lan", "10.0.0.12", "*.apps.home.lan", "192.168.1.10"}},
	{"IP only", []string{"10.0.0.12", "FD00:0:0::12"}, []string{"10.0.0.12", "fd00::12"}},
}

func TestIPCertificateIssueRenameReissueDownload(t *testing.T) {
	for _, tc := range ipIssueCases {
		t.Run(tc.kind, func(t *testing.T) {
			f := newIPFixture(t)
			cert := f.issue(t, "nas", tc.send...)
			if !reflect.DeepEqual(cert.Domains, tc.want) || cert.AuthorityId == nil || *cert.AuthorityId != f.ca.Id {
				t.Fatalf("issued: %v authority %v", cert.Domains, cert.AuthorityId)
			}
			if got := f.get(t, cert.Id); !reflect.DeepEqual(got, cert) {
				t.Errorf("get differs: %+v", got)
			}
			if list := f.list(t); len(list) != 1 || !reflect.DeepEqual(list[0], cert) {
				t.Errorf("list: %+v", list)
			}
			f.checkServes(t, cert.Id, tc.want)

			res := do(t, f.c, "POST", f.certURL(cert.Id)+"/reissue", `{"validityDays":30}`)
			if res.StatusCode != 200 {
				t.Fatalf("reissue: %d %s", res.StatusCode, bodyOf(t, res))
			}
			again := decodeCert(t, res)
			if again.Id != cert.Id || again.CertificatePem == cert.CertificatePem || !reflect.DeepEqual(again.Domains, tc.want) {
				t.Errorf("reissued: %+v", again)
			}
			f.checkServes(t, cert.Id, tc.want)

			// What the edit form saves: the stored PEM and no key.
			_, keyBefore := f.downloads(t, cert.Id)
			res = do(t, f.c, "PUT", f.certURL(cert.Id), certUpdateBody("renamed", again.CertificatePem, ""))
			if res.StatusCode != 200 {
				t.Fatalf("rename: %d %s", res.StatusCode, bodyOf(t, res))
			}
			checkRenamed(t, again, decodeCert(t, res), "renamed")
			checkRenamed(t, again, f.get(t, cert.Id), "renamed")
			if _, key := f.downloads(t, cert.Id); key != keyBefore {
				t.Error("the key changed with a rename")
			}
			f.checkServes(t, cert.Id, tc.want)

			res = do(t, f.c, "POST", f.certURL(cert.Id)+"/reissue", `{"validityDays":30}`)
			if res.StatusCode != 200 {
				t.Fatalf("reissue after rename: %d %s", res.StatusCode, bodyOf(t, res))
			}
			last := decodeCert(t, res)
			if last.Name != "renamed" || !reflect.DeepEqual(last.Domains, tc.want) {
				t.Errorf("reissued after rename: %+v", last)
			}
			f.checkServes(t, cert.Id, tc.want)
		})
	}
}

// checkRenamed checks that got is old with only the name (and updatedAt) changed.
func checkRenamed(t *testing.T, old, got CustomCertificate, name string) {
	t.Helper()
	want := old
	want.Name, want.UpdatedAt = name, got.UpdatedAt
	if !reflect.DeepEqual(got, want) {
		authority := "none"
		if got.AuthorityId != nil {
			authority = fmt.Sprint(*got.AuthorityId)
		}
		t.Errorf("want only the name changed to %q: got name %q, domains %v, authority %s, same PEM %v",
			name, got.Name, got.Domains, authority, got.CertificatePem == old.CertificatePem)
	}
}

// seed stores a certificate linked to the fixture's authority, signed here
// rather than by the model, so it may carry addresses or be expired.
func (f ipFixture) seed(t *testing.T, name string, notAfter time.Time, domains ...string) CustomCertificate {
	t.Helper()
	ctx := context.Background()
	var caKey []byte
	if err := f.st.WithTx(ctx, func(tx *store.Tx) (e error) {
		caKey, e = tx.AuthorityPrivateKey(ctx, f.ca.Id)
		return e
	}); err != nil {
		t.Fatal(err)
	}
	pair, err := tls.X509KeyPair([]byte(f.ca.CertificatePem), caKey)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: domains[0]},
		NotBefore:    notAfter.Add(-48 * time.Hour),
		NotAfter:     notAfter,
	}
	for _, d := range domains {
		if ip := net.ParseIP(d); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else {
			tmpl.DNSNames = append(tmpl.DNSNames, d)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parsePEMCert(t, f.ca.CertificatePem), key.Public(), pair.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := f.st.CreateIssuedCertificate(ctx, name, f.ca.Id, model.ParsedCertificate{
		CertificatePEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		KeyPEM:         []byte(testcert.EncodeKeyPKCS8(t, key)),
		Domains:        domains,
		NotAfter:       notAfter.UTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return f.get(t, cert.ID)
}

var seededDomains = map[string][]string{
	"names only": {"nas.home.lan", "*.apps.home.lan"},
	"mixed":      {"10.0.0.12", "nas.home.lan", "2001:db8::1"},
	"IP only":    {"10.0.0.12", "2001:db8::1"},
}

func TestRenameIssuedCertificate(t *testing.T) {
	for kind, domains := range seededDomains {
		for variant, send := range map[string]func(pemText string) string{
			"stored PEM": func(p string) string { return certUpdateBody("renamed", p, "") },
			"surrounding white space, name and blank key": func(p string) string {
				return certUpdateBody("  renamed \t", "\n\n  "+strings.TrimSpace(p)+"  \n\n", " \n ")
			},
			"CRLF line endings": func(p string) string {
				return certUpdateBody("renamed", strings.ReplaceAll(p, "\n", "\r\n"), "")
			},
		} {
			t.Run(kind+"/"+variant, func(t *testing.T) {
				f := newIPFixture(t)
				cert := f.seed(t, "nas", time.Now().Add(30*24*time.Hour), domains...)
				chain, key := f.downloads(t, cert.Id)

				res := do(t, f.c, "PUT", f.certURL(cert.Id), send(cert.CertificatePem))
				if res.StatusCode != 200 {
					t.Fatalf("rename: %d %s", res.StatusCode, bodyOf(t, res))
				}
				checkRenamed(t, cert, decodeCert(t, res), "renamed")
				checkRenamed(t, cert, f.get(t, cert.Id), "renamed")
				res = do(t, f.c, "GET", f.certURL(cert.Id)+"/private-key", "")
				if got := bodyOf(t, res); res.StatusCode != 200 || got != key {
					t.Errorf("key after rename: %d, unchanged %v", res.StatusCode, got == key)
				}
				res = do(t, f.c, "GET", f.certURL(cert.Id)+"/certificate", "")
				if got := bodyOf(t, res); res.StatusCode != 200 || got != chain {
					t.Errorf("chain after rename: %d, unchanged %v", res.StatusCode, got == chain)
				}
			})
		}
	}
}

// A rename does not read the certificate again, so an expired one can be renamed.
func TestRenameExpiredIssuedCertificate(t *testing.T) {
	f := newIPFixture(t)
	cert := f.seed(t, "old", time.Now().Add(-time.Hour), "nas.home.lan")
	res := do(t, f.c, "PUT", f.certURL(cert.Id), certUpdateBody("renamed", cert.CertificatePem, ""))
	if res.StatusCode != 200 {
		t.Fatalf("rename: %d %s", res.StatusCode, bodyOf(t, res))
	}
	checkRenamed(t, cert, decodeCert(t, res), "renamed")
}

func TestRenameIssuedCertificateRefused(t *testing.T) {
	for kind, domains := range seededDomains {
		t.Run(kind, func(t *testing.T) {
			f := newIPFixture(t)
			later := time.Now().Add(30 * 24 * time.Hour)
			f.seed(t, "router", later, "router.home.lan")
			cert := f.seed(t, "nas", later, domains...)
			before := f.list(t)

			res := do(t, f.c, "PUT", f.certURL(cert.Id), certUpdateBody("ROUTER", cert.CertificatePem, ""))
			var conflict CertificateConflict
			json.NewDecoder(res.Body).Decode(&conflict)
			if res.StatusCode != 409 || conflict.Field == nil || *conflict.Field != "name" {
				t.Errorf("taken name: %d %+v, want 409 on name", res.StatusCode, conflict)
			}
			for what, name := range map[string]string{"empty": "", "blank": "   ", "too long": strings.Repeat("a", 65)} {
				res := do(t, f.c, "PUT", f.certURL(cert.Id), certUpdateBody(name, cert.CertificatePem, ""))
				e := decodeError(t, res)
				if res.StatusCode != 400 || e.Field == nil || *e.Field != "name" {
					t.Errorf("%s name: %d %+v, want 400 on name", what, res.StatusCode, e)
				}
			}
			if after := f.list(t); !reflect.DeepEqual(after, before) {
				t.Errorf("a refused rename changed something: %+v, was %+v", after, before)
			}
		})
	}
}

// Anything but the stored PEM without a key is an upload, for issued
// certificates too: the authority is forgotten and the key is never served.
func TestUpdateIssuedCertificateAsUpload(t *testing.T) {
	later := time.Now().Add(30 * 24 * time.Hour)
	checkUpload := func(t *testing.T, f ipFixture, res *http.Response, id int64, domains []string) {
		t.Helper()
		if res.StatusCode != 200 {
			t.Fatalf("update: %d %s", res.StatusCode, bodyOf(t, res))
		}
		got := decodeCert(t, res)
		if got.AuthorityId != nil || !reflect.DeepEqual(got.Domains, domains) {
			t.Errorf("updated: domains %v authority %v, want %v and none", got.Domains, got.AuthorityId, domains)
		}
		if stored := f.get(t, id); !reflect.DeepEqual(stored, got) {
			t.Errorf("stored: %+v", stored)
		}
		if res := do(t, f.c, "GET", f.certURL(id)+"/private-key", ""); res.StatusCode != 400 {
			t.Errorf("key of an upload: %d", res.StatusCode)
		}
	}

	t.Run("different PEM and key", func(t *testing.T) {
		f := newIPFixture(t)
		cert := f.seed(t, "nas", later, "10.0.0.12", "nas.home.lan")
		up := testcert.SelfSigned(t, testcert.Options{}, "other.example.com")
		res := do(t, f.c, "PUT", f.certURL(cert.Id), certUpdateBody("nas", up.CertPEM, up.KeyPEM))
		checkUpload(t, f, res, cert.Id, []string{"other.example.com"})
		if got := f.get(t, cert.Id); strings.TrimSpace(got.CertificatePem) != strings.TrimSpace(up.CertPEM) {
			t.Error("the new PEM was not stored")
		}
	})

	t.Run("stored PEM with the key", func(t *testing.T) {
		f := newIPFixture(t)
		cert := f.seed(t, "nas", later, "10.0.0.12", "nas.home.lan")
		_, key := f.downloads(t, cert.Id)
		res := do(t, f.c, "PUT", f.certURL(cert.Id), certUpdateBody("nas", cert.CertificatePem, key))
		checkUpload(t, f, res, cert.Id, []string{"nas.home.lan"})
	})

	for kind, tc := range map[string]struct {
		domains []string
		body    func(cert CustomCertificate, key string) string
		field   string
	}{
		"IP only, stored PEM with the key": {[]string{"10.0.0.12"},
			func(c CustomCertificate, key string) string { return certUpdateBody("x", c.CertificatePem, key) }, "certificatePem"},
		"different PEM without a key": {[]string{"nas.home.lan"},
			func(CustomCertificate, string) string {
				return certUpdateBody("x", testcert.SelfSigned(t, testcert.Options{}, "nas.home.lan").CertPEM, "")
			}, "privateKey"},
	} {
		t.Run("refused: "+kind, func(t *testing.T) {
			f := newIPFixture(t)
			cert := f.seed(t, "nas", later, tc.domains...)
			_, key := f.downloads(t, cert.Id)
			res := do(t, f.c, "PUT", f.certURL(cert.Id), tc.body(cert, key))
			e := decodeError(t, res)
			if res.StatusCode != 400 || e.Field == nil || *e.Field != tc.field {
				t.Errorf("%d %+v, want 400 on %s", res.StatusCode, e, tc.field)
			}
			if got := f.get(t, cert.Id); !reflect.DeepEqual(got, cert) {
				t.Errorf("a refused update changed the certificate: %+v", got)
			}
		})
	}
}

func TestIssueIPRefusals(t *testing.T) {
	f := newIPFixture(t)
	refused := func(t *testing.T, domains []string, message string, exact bool) {
		t.Helper()
		res := do(t, f.c, "POST", f.issueURL(), issueBody("bad", domains))
		if res.StatusCode != 400 {
			t.Errorf("%q: %d %s, want 400", domains, res.StatusCode, bodyOf(t, res))
			// Do not let a wrongly stored certificate fail the later cases.
			for _, c := range f.list(t) {
				do(t, f.c, "DELETE", f.certURL(c.Id), "")
			}
			return
		}
		e := decodeError(t, res)
		if e.Field == nil || *e.Field != "domains" || (exact && e.Error != message) || !strings.HasSuffix(e.Error, message) {
			field := ""
			if e.Field != nil {
				field = *e.Field
			}
			t.Errorf("%q: %q on %q, want %q on domains", domains, e.Error, field, message)
		}
		if list := f.list(t); len(list) != 0 {
			t.Errorf("%q: something was stored: %+v", domains, list)
		}
	}

	t.Run("not valid", func(t *testing.T) {
		for _, v := range []string{"10.0.0.0/24", "fd00::/64", "10.0.0.12:443", "[2001:db8::1]", "[2001:db8::1]:443",
			"*.0.0.12", "*.2001:db8::1", "fe80::1%eth0", "10.0.0.256", "010.0.0.1", "10.0.0"} {
			refused(t, []string{"nas.lan", "10.0.0.12", v},
				fmt.Sprintf("%q is not valid: use a host name, a wildcard such as *.example.com, or an IP address such as 192.168.1.10", v), true)
		}
	})
	t.Run("not the address of a device", func(t *testing.T) {
		for _, v := range []string{"0.0.0.0", "::"} {
			refused(t, []string{"nas.lan", v}, fmt.Sprintf("%q is not the address of a device", v), true)
		}
		// The spec does not say which spelling this message quotes.
		refused(t, []string{"nas.lan", "::ffff:0.0.0.0"}, "is not the address of a device", false)
	})
	t.Run("listed twice", func(t *testing.T) {
		for _, tc := range []struct {
			domains   []string
			canonical string
		}{
			{[]string{"10.0.0.12", "nas.lan", "10.0.0.12"}, "10.0.0.12"},
			{[]string{"10.0.0.12", "::ffff:10.0.0.12"}, "10.0.0.12"},
			{[]string{"2001:db8::1", "2001:DB8:0::1"}, "2001:db8::1"},
			{[]string{"nas.lan", "NAS.lan"}, "nas.lan"},
		} {
			refused(t, tc.domains, fmt.Sprintf("%q is listed twice", tc.canonical), true)
		}
	})
	t.Run("count", func(t *testing.T) {
		refused(t, []string{}, "at least one domain or IP address is required", true)
		var many []string
		for i := 1; i <= 26; i++ {
			many = append(many, fmt.Sprintf("10.0.0.%d", i), fmt.Sprintf("h%d.lan", i))
		}
		refused(t, many[:51], "at most 50 domains and IP addresses", true)
		if got := f.issue(t, "fifty", many[:50]...); !reflect.DeepEqual(got.Domains, many[:50]) {
			t.Errorf("fifty: %v", got.Domains)
		}
	})
}

func TestHostRefusesIPOnlyCertificate(t *testing.T) {
	refuse := func(t *testing.T, f ipFixture, cert CustomCertificate) {
		t.Helper()
		res := do(t, f.c, "POST", f.ts.URL+"/api/hosts", hostBodyWithCert("nas.home.lan", cert.Id, ""))
		e := decodeError(t, res)
		if res.StatusCode != 400 || e.Field == nil || *e.Field != "customCertificateId" || !strings.Contains(e.Error, "nas.home.lan") {
			t.Errorf("host: %d %+v, want 400 on customCertificateId naming the domain", res.StatusCode, e)
		}
		if hosts := listHosts(t, f.c, f.ts); len(hosts) != 0 {
			t.Errorf("a refused host was stored: %+v", hosts)
		}
	}
	t.Run("issued", func(t *testing.T) {
		f := newIPFixture(t)
		refuse(t, f, f.issue(t, "ip", "10.0.0.12"))
	})
	t.Run("stored", func(t *testing.T) {
		f := newIPFixture(t)
		refuse(t, f, f.seed(t, "ip", time.Now().Add(30*24*time.Hour), "10.0.0.12"))
	})
}

// A rename does not read the key, so it works after secret.key was replaced.
func TestRenameIssuedCertificateWithUnreadableKey(t *testing.T) {
	ctx, dbPath := context.Background(), filepath.Join(t.TempDir(), "t.db")
	oldKey, err := secrets.New(bytes.Repeat([]byte{1}, secrets.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	s1, err := store.Open(ctx, dbPath, store.WithCipher(oldKey))
	if err != nil {
		t.Fatal(err)
	}
	ca, err := model.GenerateAuthority("Home CA", 5, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := model.IssueCertificate(ca.CertificatePEM, ca.KeyPEM, []string{"10.0.0.12"}, 30, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := s1.WithTx(ctx, func(tx *store.Tx) error {
		a, err := tx.CreateAuthority(ctx, "Home", ca)
		if err != nil {
			return err
		}
		c, err := tx.CreateIssuedCertificate(ctx, "nas", a.ID, leaf)
		id = c.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	s1.Close()

	st, err := store.Open(ctx, dbPath, store.WithCipher(testCipher(t)))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ap, err := apply.New(st, traefik.None{}, filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	h, err := New(st, ap, fstest.MapFS{"index.html": {Data: []byte("<html>spa</html>")}})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(h)
	defer ts.Close()
	f := ipFixture{ts: ts, st: st, c: signedIn(t, ts)}

	cert := f.get(t, id)
	res := do(t, f.c, "PUT", f.certURL(id), certUpdateBody("renamed", cert.CertificatePem, ""))
	if res.StatusCode != 200 {
		t.Fatalf("rename: %d %s", res.StatusCode, bodyOf(t, res))
	}
	checkRenamed(t, cert, decodeCert(t, res), "renamed")
	if res = do(t, f.c, "GET", f.certURL(id)+"/private-key", ""); res.StatusCode != 400 {
		t.Errorf("the key should be unreadable: %d", res.StatusCode)
	}
}
