package store

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

// issuedCert stores an authority and a certificate linked to it that lists
// domains. The certificate is built by hand, so that domains may hold IP
// addresses without depending on how the model issues them.
func issuedCert(t *testing.T, s *Store, name string, domains ...string) model.CustomCertificate {
	t.Helper()
	ctx := context.Background()
	ca, err := model.GenerateAuthority("Home CA", 5, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	p, _ := parsed(t, "seed.lan")
	p.Domains = domains
	var cert model.CustomCertificate
	err = s.WithTx(ctx, func(tx *Tx) error {
		a, e := tx.CreateAuthority(ctx, "ca for "+name, ca)
		if e != nil {
			return e
		}
		cert, e = tx.CreateIssuedCertificate(ctx, name, a.ID, p)
		return e
	})
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func rename(s *Store, id int64, name string) (out model.CustomCertificate, err error) {
	ctx := context.Background()
	err = s.WithTx(ctx, func(tx *Tx) (e error) { out, e = tx.RenameCertificate(ctx, id, name); return })
	return
}

func encryptedKey(t *testing.T, s *Store, id int64) string {
	t.Helper()
	var enc string
	if err := s.db.QueryRow(`SELECT encrypted_private_key FROM custom_certificates WHERE id = ?`, id).Scan(&enc); err != nil {
		t.Fatal(err)
	}
	return enc
}

func TestRenameCertificateChangesOnlyNameAndUpdatedAt(t *testing.T) {
	for kind, domains := range map[string][]string{
		"names only": {"nas.lan", "*.apps.lan"},
		"mixed":      {"10.0.0.12", "nas.lan", "2001:db8::1"},
		"IP only":    {"10.0.0.12", "2001:db8::1"},
	} {
		t.Run(kind, func(t *testing.T) {
			s, ctx := openWithCipher(t), context.Background()
			c := issuedCert(t, s, "old", domains...)
			// Timestamps have a resolution of a second: age the row.
			if _, err := s.db.Exec(`UPDATE custom_certificates SET created_at = '2020-01-01T00:00:00Z', updated_at = '2020-01-01T00:00:00Z' WHERE id = ?`, c.ID); err != nil {
				t.Fatal(err)
			}
			before, err := s.GetCertificate(ctx, c.ID)
			if err != nil {
				t.Fatal(err)
			}
			enc := encryptedKey(t, s, c.ID)

			got, err := rename(s, c.ID, "new")
			if err != nil {
				t.Fatalf("rename: %v", err)
			}
			if !got.UpdatedAt.After(before.UpdatedAt) {
				t.Errorf("updated_at did not move: %v", got.UpdatedAt)
			}
			want := before
			want.Name, want.UpdatedAt = "new", got.UpdatedAt
			if !reflect.DeepEqual(got, want) {
				t.Errorf("renamed:\n got %+v\nwant %+v", got, want)
			}
			if stored, err := s.GetCertificate(ctx, c.ID); err != nil || !reflect.DeepEqual(stored, got) {
				t.Errorf("stored: %+v, %v", stored, err)
			}
			if encryptedKey(t, s, c.ID) != enc {
				t.Error("the stored key was rewritten")
			}
		})
	}
}

func TestRenameCertificateToItsOwnNameInAnotherCase(t *testing.T) {
	s := openWithCipher(t)
	c := issuedCert(t, s, "nas", "10.0.0.12")
	got, err := rename(s, c.ID, "NAS")
	if err != nil || got.Name != "NAS" {
		t.Fatalf("rename: %+v, %v", got, err)
	}
}

func TestRenameCertificateErrors(t *testing.T) {
	s, ctx := openWithCipher(t), context.Background()
	c := issuedCert(t, s, "nas", "10.0.0.12")
	other := issuedCert(t, s, "router", "10.0.0.1")

	if _, err := rename(s, 999, "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown id: %v, want ErrNotFound", err)
	}

	_, err := rename(s, c.ID, "ROUTER")
	var taken *CertificateNameTakenError
	if !errors.As(err, &taken) || !errors.Is(err, ErrConflict) {
		t.Errorf("taken name: %v, want *CertificateNameTakenError", err)
	}
	for _, want := range []model.CustomCertificate{c, other} {
		if got, err := s.GetCertificate(ctx, want.ID); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("a refused rename changed %q: %+v, %v", want.Name, got, err)
		}
	}
}
