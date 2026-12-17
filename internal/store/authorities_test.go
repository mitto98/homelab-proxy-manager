package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

func TestAuthorityLifecycle(t *testing.T) {
	s := openWithCipher(t)
	ctx := context.Background()
	now := time.Now()
	ca, err := model.GenerateAuthority("Home CA", 5, now)
	if err != nil {
		t.Fatal(err)
	}
	var created model.CertificateAuthority
	var cert model.CustomCertificate
	err = s.WithTx(ctx, func(tx *Tx) (e error) {
		if created, e = tx.CreateAuthority(ctx, "home", ca); e != nil {
			return
		}
		if _, e = tx.CreateAuthority(ctx, "HOME", ca); !errors.Is(e, ErrConflict) {
			t.Errorf("duplicate name: %v", e)
		}
		key, e := tx.AuthorityPrivateKey(ctx, created.ID)
		if e != nil || string(key) != string(ca.KeyPEM) {
			t.Errorf("key round trip: %v", e)
		}
		leaf, e := model.IssueCertificate(created.CertificatePEM, key, []string{"nas.lan"}, 30, now)
		if e != nil {
			return
		}
		cert, e = tx.CreateIssuedCertificate(ctx, "nas", created.ID, leaf)
		return e
	})
	if err != nil {
		t.Fatal(err)
	}
	if cert.AuthorityID == nil || *cert.AuthorityID != created.ID {
		t.Fatalf("authority link: %v", cert.AuthorityID)
	}
	err = s.WithTx(ctx, func(tx *Tx) error { return tx.DeleteAuthority(ctx, created.ID) })
	var inUse *AuthorityInUseError
	if !errors.As(err, &inUse) || len(inUse.Names) != 1 || inUse.Names[0] != "nas" {
		t.Fatalf("delete with certificates: %v", err)
	}
	if err := s.DeleteCertificate(ctx, cert.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.WithTx(ctx, func(tx *Tx) error { return tx.DeleteAuthority(ctx, created.ID) }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetAuthority(ctx, created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
}
