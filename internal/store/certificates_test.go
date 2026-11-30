package store

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/secrets"
	"github.com/mitto98/homelab-proxy-manager/internal/testcert"
)

func testCipher(t *testing.T, b byte) *secrets.Service {
	t.Helper()
	c, err := secrets.New(bytes.Repeat([]byte{b}, secrets.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func openWithCipher(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), filepath.Join(t.TempDir(), "t.db"), WithCipher(testCipher(t, 7)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// parsed makes a parsed certificate for names, valid for 90 days.
func parsed(t *testing.T, names ...string) (model.ParsedCertificate, testcert.Cert) {
	t.Helper()
	c := testcert.SelfSigned(t, testcert.Options{}, names...)
	p, err := model.ParseCertificate(c.CertPEM, c.KeyPEM, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return p, c
}

func TestCertificateRoundTripEncryptsTheKey(t *testing.T) {
	s, ctx := openWithCipher(t), context.Background()
	p, c := parsed(t, "a.example.com", "*.example.org")

	got, err := s.CreateCertificate(ctx, "wild", p)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID == 0 || got.Name != "wild" || got.CreatedAt.IsZero() || got.UpdatedAt.IsZero() {
		t.Fatalf("stored: %+v", got)
	}
	if !reflect.DeepEqual(got.Domains, []string{"a.example.com", "*.example.org"}) || got.CertificatePEM != p.CertificatePEM ||
		!got.NotAfter.Equal(p.NotAfter.Truncate(time.Second)) {
		t.Errorf("stored values: %+v", got)
	}
	if again, err := s.GetCertificate(ctx, got.ID); err != nil || !reflect.DeepEqual(again, got) {
		t.Errorf("get: %+v, %v", again, err)
	}

	// The key in the database is ciphertext: no PEM, no base64 of the key's DER,
	// and nothing in any column of the row contains it.
	var enc string
	if err := s.db.QueryRowContext(ctx, `SELECT encrypted_private_key FROM custom_certificates WHERE id = ?`, got.ID).Scan(&enc); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(enc, "v1:") {
		t.Errorf("stored key is not a v1 ciphertext: %.20q", enc)
	}
	body := keyBody(c.KeyPEM)
	var rowText string
	if err := s.db.QueryRowContext(ctx,
		`SELECT name || domains || certificate_pem || encrypted_private_key || not_after FROM custom_certificates WHERE id = ?`, got.ID).Scan(&rowText); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(rowText, body) || strings.Contains(rowText, "PRIVATE KEY") {
		t.Error("the private key is in the database in the clear")
	}
	// And the whole database file, WAL included, never holds it.
	assertNotInDatabaseFiles(t, s, body)

	// It decrypts back to the same key, and only with its purpose.
	key, err := keyOf(s, ctx, got.ID)
	if err != nil {
		t.Fatal(err)
	}
	if string(key) != string(p.KeyPEM) {
		t.Error("the decrypted key differs from the uploaded one")
	}
	if _, err := testCipher(t, 7).Decrypt("custom_certificates.other", enc); !errors.Is(err, secrets.ErrAuthentication) {
		t.Errorf("a ciphertext moved to another purpose must not decrypt, got %v", err)
	}
}

func keyBody(keyPEM string) string {
	var lines []string
	for _, l := range strings.Split(keyPEM, "\n") {
		if l != "" && !strings.HasPrefix(l, "-----") {
			lines = append(lines, l)
		}
	}
	return lines[0]
}

func assertNotInDatabaseFiles(t *testing.T, s *Store, needle string) {
	t.Helper()
	// Make sure everything is in the main file, then look at all of them.
	if _, err := s.db.Exec(`PRAGMA wal_checkpoint(FULL)`); err != nil {
		t.Fatal(err)
	}
	var path string
	var seq int
	var name string
	if err := s.db.QueryRow(`PRAGMA database_list`).Scan(&seq, &name, &path); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{path, path + "-wal"} {
		b, err := readFileIfExists(f)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(b, []byte(needle)) {
			t.Errorf("%s contains the private key in the clear", f)
		}
	}
}

func TestStoreWithoutCipherNeverStoresASecret(t *testing.T) {
	s, ctx := open(t), context.Background() // no cipher
	p, _ := parsed(t, "a.example.com")
	if _, err := s.CreateCertificate(ctx, "x", p); !errors.Is(err, ErrNoCipher) {
		t.Fatalf("got %v, want ErrNoCipher", err)
	}
	if cs, _ := s.ListCertificates(ctx); len(cs) != 0 {
		t.Errorf("a certificate was stored without a cipher: %+v", cs)
	}
}

func TestCertificateNameIsUniqueIgnoringCase(t *testing.T) {
	s, ctx := openWithCipher(t), context.Background()
	p, _ := parsed(t, "a.example.com")
	first, err := s.CreateCertificate(ctx, "Wild", p)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.CreateCertificate(ctx, "wild", p)
	var taken *CertificateNameTakenError
	if !errors.As(err, &taken) || !errors.Is(err, ErrConflict) {
		t.Fatalf("got %v, want a name conflict", err)
	}
	other, _ := s.CreateCertificate(ctx, "other", p)
	if _, err := s.UpdateCertificate(ctx, other.ID, "WILD", p); !errors.As(err, &taken) {
		t.Errorf("renaming onto a taken name: %v", err)
	}
	// Keeping its own name is fine.
	if _, err := s.UpdateCertificate(ctx, first.ID, "WILD", p); err != nil {
		t.Errorf("keeping own name: %v", err)
	}
}

func TestCertificateNameConstraint(t *testing.T) {
	s, ctx := openWithCipher(t), context.Background()
	p, _ := parsed(t, "a.example.com")
	if _, err := s.CreateCertificate(ctx, "", p); err == nil {
		t.Error("the database accepted an empty name")
	}
	if _, err := s.CreateCertificate(ctx, strings.Repeat("a", 65), p); err == nil {
		t.Error("the database accepted a 65 character name")
	}
}

func TestListCertificatesOldestFirstAndNotFound(t *testing.T) {
	s, ctx := openWithCipher(t), context.Background()
	if cs, err := s.ListCertificates(ctx); err != nil || len(cs) != 0 || cs == nil {
		t.Fatalf("empty list: %v %v", cs, err)
	}
	p, _ := parsed(t, "a.example.com")
	a, _ := s.CreateCertificate(ctx, "b", p)
	b, _ := s.CreateCertificate(ctx, "a", p)
	cs, _ := s.ListCertificates(ctx)
	if len(cs) != 2 || cs[0].ID != a.ID || cs[1].ID != b.ID {
		t.Errorf("order: %+v", cs)
	}
	if _, err := s.GetCertificate(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Errorf("get: %v", err)
	}
	if _, err := s.UpdateCertificate(ctx, 999, "x", p); !errors.Is(err, ErrNotFound) {
		t.Errorf("update: %v", err)
	}
	if err := s.DeleteCertificate(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete: %v", err)
	}
}

func TestUpdateCertificateKeepsIDAndReplacesKeyAndExpiry(t *testing.T) {
	s, ctx := openWithCipher(t), context.Background()
	p1, _ := parsed(t, "a.example.com")
	created, _ := s.CreateCertificate(ctx, "c", p1)
	h := host("a.example.com")
	h.CustomCertificateID = &created.ID
	stored, err := s.CreateHost(ctx, h)
	if err != nil {
		t.Fatal(err)
	}

	p2, _ := parsed(t, "a.example.com", "b.example.com")
	updated, err := s.UpdateCertificate(ctx, created.ID, "renamed", p2)
	if err != nil {
		t.Fatal(err)
	}
	if updated.ID != created.ID || updated.Name != "renamed" || !reflect.DeepEqual(updated.Domains, p2.Domains) ||
		updated.CertificatePEM != p2.CertificatePEM || !updated.CreatedAt.Equal(created.CreatedAt) {
		t.Errorf("updated: %+v", updated)
	}
	key, err := keyOf(s, ctx, created.ID)
	if err != nil || string(key) != string(p2.KeyPEM) {
		t.Errorf("the key was not replaced: %v", err)
	}
	// The host keeps its reference.
	got, _ := s.GetHost(ctx, stored.ID)
	if got.CustomCertificateID == nil || *got.CustomCertificateID != created.ID {
		t.Errorf("host lost its certificate: %+v", got)
	}
}

func TestUpdateCertificateMustKeepCoveringItsHosts(t *testing.T) {
	s, ctx := openWithCipher(t), context.Background()
	p1, _ := parsed(t, "*.example.com")
	created, _ := s.CreateCertificate(ctx, "wild", p1)
	for _, d := range []string{"a.example.com", "b.example.com"} {
		h := host(d)
		h.CustomCertificateID = &created.ID
		if _, err := s.CreateHost(ctx, h); err != nil {
			t.Fatal(err)
		}
	}
	// Narrowing to one exact name uncovers b.
	narrow, _ := parsed(t, "a.example.com")
	_, err := s.UpdateCertificate(ctx, created.ID, "wild", narrow)
	var un *CertificateUncoversError
	if !errors.As(err, &un) || !errors.Is(err, ErrConflict) {
		t.Fatalf("got %v, want an uncovered-domains conflict", err)
	}
	if !reflect.DeepEqual(un.Domains, []string{"b.example.com"}) {
		t.Errorf("uncovered %v", un.Domains)
	}
	// Nothing changed.
	if got, _ := s.GetCertificate(ctx, created.ID); !reflect.DeepEqual(got.Domains, []string{"*.example.com"}) {
		t.Errorf("the failed update changed the certificate: %+v", got)
	}
	// A wildcard for another zone uncovers both; a certificate with both names is fine.
	if _, err := s.UpdateCertificate(ctx, created.ID, "wild", mustParsed(t, "*.example.org")); !errors.As(err, &un) || len(un.Domains) != 2 {
		t.Errorf("other zone: %v", err)
	}
	if _, err := s.UpdateCertificate(ctx, created.ID, "wild", mustParsed(t, "a.example.com", "b.example.com")); err != nil {
		t.Errorf("exact names covering both: %v", err)
	}
}

func mustParsed(t *testing.T, names ...string) model.ParsedCertificate {
	p, _ := parsed(t, names...)
	return p
}

func TestDeleteCertificateInUse(t *testing.T) {
	s, ctx := openWithCipher(t), context.Background()
	p, _ := parsed(t, "*.example.com")
	c, _ := s.CreateCertificate(ctx, "wild", p)
	h1, h2 := host("one.example.com", "extra.example.com"), host("two.example.com")
	h1.CustomCertificateID, h2.CustomCertificateID = &c.ID, &c.ID
	stored1, err := s.CreateHost(ctx, h1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateHost(ctx, h2); err != nil {
		t.Fatal(err)
	}

	err = s.DeleteCertificate(ctx, c.ID)
	var inUse *CertificateInUseError
	if !errors.As(err, &inUse) || !errors.Is(err, ErrConflict) {
		t.Fatalf("got %v, want an in-use conflict", err)
	}
	if want := []string{"one.example.com", "two.example.com"}; !reflect.DeepEqual(inUse.Domains, want) {
		t.Errorf("domains %v, want %v", inUse.Domains, want)
	}
	if _, err := s.GetCertificate(ctx, c.ID); err != nil {
		t.Errorf("the certificate was deleted: %v", err)
	}
	// The foreign key backs the check up.
	if _, err := s.db.ExecContext(ctx, `DELETE FROM custom_certificates WHERE id = ?`, c.ID); err == nil {
		t.Error("the database let a certificate go while hosts use it: the foreign key must have no ON DELETE action")
	}
	// Free once the hosts let go.
	hs, _ := s.ListHosts(ctx)
	for _, h := range hs {
		if h.ID == stored1.ID {
			h.CustomCertificateID = nil
			h.ForceHTTPS, h.HSTSEnabled = false, false
			if _, err := s.UpdateHost(ctx, h); err != nil {
				t.Fatal(err)
			}
		} else if err := s.DeleteHost(ctx, h.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.DeleteCertificate(ctx, c.ID); err != nil {
		t.Errorf("delete after hosts let go: %v", err)
	}
}

func TestHostCertificateReferenceIsChecked(t *testing.T) {
	s, ctx := openWithCipher(t), context.Background()
	p, _ := parsed(t, "*.example.com", "exact.example.org")
	c, _ := s.CreateCertificate(ctx, "c", p)

	var ve *model.ValidationError
	h := host("a.example.com")
	missing := int64(999)
	h.CustomCertificateID = &missing
	if _, err := s.CreateHost(ctx, h); !errors.As(err, &ve) || ve.Field != "customCertificateId" {
		t.Errorf("missing certificate: %v", err)
	}

	// Every domain of the host must be covered, the wildcard included.
	for domain, covered := range map[string]bool{
		"a.example.com":     true,
		"exact.example.org": true,
		"example.com":       false, // the wildcard is not for the apex
		"a.b.example.com":   false, // nor for two labels
		"other.org":         false,
	} {
		h := host(domain)
		h.CustomCertificateID = &c.ID
		_, err := s.CreateHost(ctx, h)
		if covered && err != nil {
			t.Errorf("%s should be covered: %v", domain, err)
		}
		if !covered && (!errors.As(err, &ve) || ve.Field != "customCertificateId" || !strings.Contains(ve.Message, domain)) {
			t.Errorf("%s should be refused with a customCertificateId error naming it, got %v", domain, err)
		}
	}
	// One uncovered domain among covered ones refuses the host, on update too.
	two := host("ok.example.com", "nope.org")
	two.CustomCertificateID = &c.ID
	if _, err := s.CreateHost(ctx, two); !errors.As(err, &ve) || !strings.Contains(ve.Message, "nope.org") {
		t.Errorf("mixed domains: %v", err)
	}
	good, _ := s.CreateHost(ctx, func() model.Host { h := host("g.example.com"); h.CustomCertificateID = &c.ID; return h }())
	good.Domains = []string{"g.example.com", "nope.org"}
	if _, err := s.UpdateHost(ctx, good); !errors.As(err, &ve) {
		t.Errorf("update with an uncovered domain: %v", err)
	}
}

func TestHostsCannotReferenceBothCertificateSources(t *testing.T) {
	s, ctx := openWithCipher(t), context.Background()
	p, _ := parsed(t, "a.example.com")
	c, _ := s.CreateCertificate(ctx, "c", p)
	r, _ := s.CreateResolver(ctx, resolver("r"))
	h, err := s.CreateHost(ctx, func() model.Host { h := host("a.example.com"); h.CustomCertificateID = &c.ID; return h }())
	if err != nil {
		t.Fatal(err)
	}
	// The model refuses it; the CHECK constraint is the backstop.
	if _, err := s.db.ExecContext(ctx, `UPDATE hosts SET acme_resolver_id = ? WHERE id = ?`, r.ID, h.ID); err == nil {
		t.Error("the database accepted a host with both a resolver and a custom certificate")
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE hosts SET custom_certificate_id = 999 WHERE id = ?`, h.ID); err == nil {
		t.Error("the database accepted a dangling certificate reference")
	}
	// Switching source in one update is fine.
	h.CustomCertificateID, h.ACMEResolverID = nil, &r.ID
	if _, err := s.UpdateHost(ctx, h); err != nil {
		t.Errorf("switching from a certificate to a resolver: %v", err)
	}
}

// A key ciphertext is bound to the key file: opening the same database with
// another key must fail loudly, not return garbage.
func TestCertificateKeyNeedsTheSameSecretKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	ctx := context.Background()
	s, err := Open(ctx, path, WithCipher(testCipher(t, 1)))
	if err != nil {
		t.Fatal(err)
	}
	p, _ := parsed(t, "a.example.com")
	c, _ := s.CreateCertificate(ctx, "c", p)
	s.Close()

	s, err = Open(ctx, path, WithCipher(testCipher(t, 2)))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := keyOf(s, ctx, c.ID); !errors.Is(err, secrets.ErrAuthentication) {
		t.Errorf("got %v, want ErrAuthentication", err)
	}
}

func TestMigrationAddsCustomCertificateColumn(t *testing.T) {
	s := open(t)
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('hosts') WHERE name = 'custom_certificate_id'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("hosts.custom_certificate_id: %d %v", n, err)
	}
	for _, col := range []string{"id", "name", "domains", "certificate_pem", "encrypted_private_key", "not_after"} {
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('custom_certificates') WHERE name = ?`, col).Scan(&n); err != nil || n != 1 {
			t.Errorf("custom_certificates.%s missing", col)
		}
	}
	// A key that is not a ciphertext is refused by the table itself.
	_, err := s.db.Exec(`INSERT INTO custom_certificates (name, domains, certificate_pem, encrypted_private_key, not_after)
		VALUES ('x', '[]', 'p', '-----BEGIN PRIVATE KEY-----', '2030-01-01T00:00:00Z')`)
	if err == nil {
		t.Error("the table accepted a plaintext key")
	}
}

func keyOf(s *Store, ctx context.Context, id int64) ([]byte, error) {
	return (&Tx{q: s.db, cipher: s.cipher}).CertificatePrivateKey(ctx, id)
}

func readFileIfExists(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return b, err
}
