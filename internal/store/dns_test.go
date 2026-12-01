package store

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/secrets"
)

func setDNS(t *testing.T, s *Store, cfg model.DNSConfig) error {
	t.Helper()
	return s.WithTx(context.Background(), func(tx *Tx) error { return tx.SetDNS(context.Background(), cfg) })
}

func TestDNSDefaultsToNone(t *testing.T) {
	s := open(t)
	cfg, err := s.GetDNS(context.Background())
	if err != nil || cfg.IsSet() || len(cfg.Env) != 0 {
		t.Fatalf("%+v, %v", cfg, err)
	}
}

func TestDNSValuesAreStoredEncrypted(t *testing.T) {
	s, ctx := openWithCipher(t), context.Background()
	secret := "s3cr3t-token-VALUE-0123456789"
	want := model.DNSConfig{Provider: "cloudflare", Env: map[string]string{"CF_DNS_API_TOKEN": secret, "CF_ZONE_API_TOKEN": "zone-token-abc"}}
	if err := setDNS(t, s, want); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetDNS(ctx)
	if err != nil || got.Provider != "cloudflare" || !reflect.DeepEqual(got.Env, want.Env) {
		t.Fatalf("round trip: %+v, %v", got, err)
	}

	var provider, enc string
	if err := s.db.QueryRowContext(ctx, `SELECT dns_provider, dns_credentials FROM settings WHERE id = 1`).Scan(&provider, &enc); err != nil {
		t.Fatal(err)
	}
	if provider != "cloudflare" || !strings.HasPrefix(enc, "v1:") {
		t.Errorf("provider %q, credentials %.12q", provider, enc)
	}
	// Neither a value nor a variable name is readable in any column of the row,
	// nor in the database files.
	var row string
	if err := s.db.QueryRowContext(ctx, `SELECT dns_provider || dns_credentials FROM settings WHERE id = 1`).Scan(&row); err != nil {
		t.Fatal(err)
	}
	for _, needle := range []string{secret, "zone-token-abc", "CF_DNS_API_TOKEN"} {
		if strings.Contains(row, needle) {
			t.Errorf("%q is in the settings row in the clear", needle)
		}
		assertNotInDatabaseFiles(t, s, needle)
	}
	// Bound to its purpose: moved elsewhere it does not decrypt.
	if _, err := testCipher(t, 7).Decrypt("custom_certificates.private_key", enc); !errors.Is(err, secrets.ErrAuthentication) {
		t.Errorf("wrong purpose must fail, got %v", err)
	}
}

func TestDNSClearAndReplace(t *testing.T) {
	s, ctx := openWithCipher(t), context.Background()
	if err := setDNS(t, s, model.DNSConfig{Provider: "hetzner", Env: map[string]string{"HETZNER_API_KEY": "k1"}}); err != nil {
		t.Fatal(err)
	}
	if err := setDNS(t, s, model.DNSConfig{Provider: "route53"}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetDNS(ctx)
	var enc string
	_ = s.db.QueryRowContext(ctx, `SELECT dns_credentials FROM settings WHERE id = 1`).Scan(&enc)
	if got.Provider != "route53" || len(got.Env) != 0 || enc != "" {
		t.Errorf("a provider without variables stores no ciphertext: %+v %q", got, enc)
	}
	if err := setDNS(t, s, model.DNSConfig{}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetDNS(ctx); got.IsSet() {
		t.Errorf("cleared: %+v", got)
	}
}

func TestDNSValidationRejectsBeforeStoring(t *testing.T) {
	s, ctx := openWithCipher(t), context.Background()
	bad := []model.DNSConfig{
		{Provider: "nonesuch"},
		{Provider: "exec", Env: map[string]string{"EXEC_PATH": "x"}},
		{Provider: "cloudflare", Env: map[string]string{"PATH": "/tmp"}},
		{Provider: "cloudflare", Env: map[string]string{"LD_PRELOAD": "/x.so"}},
		{Provider: "cloudflare", Env: map[string]string{"TRAEFIK_LOG": "x"}},
		{Provider: "cloudflare", Env: map[string]string{"lower": "x"}},
		{Provider: "cloudflare", Env: map[string]string{"A": "line\nbreak"}},
		{Provider: "", Env: map[string]string{"A": "x"}},
	}
	for _, c := range bad {
		err := setDNS(t, s, c)
		var ve *model.ValidationError
		if !errors.As(err, &ve) {
			t.Errorf("%v: want a validation error, got %v", c, err)
		}
	}
	if got, _ := s.GetDNS(ctx); got.IsSet() {
		t.Errorf("a rejected configuration was stored: %+v", got)
	}
}

func TestDNSWithoutCipherNeverStoresAValue(t *testing.T) {
	s := open(t) // no cipher
	err := setDNS(t, s, model.DNSConfig{Provider: "cloudflare", Env: map[string]string{"CF_DNS_API_TOKEN": "tok"}})
	if !errors.Is(err, ErrNoCipher) {
		t.Fatalf("got %v", err)
	}
	if err := setDNS(t, s, model.DNSConfig{Provider: "cloudflare"}); err != nil {
		t.Errorf("a provider with no values needs no cipher: %v", err)
	}
}

func TestDNSUnreadableKeepsTheProvider(t *testing.T) {
	path := t.TempDir() + "/t.db"
	ctx := context.Background()
	s1, err := Open(ctx, path, WithCipher(testCipher(t, 1)))
	if err != nil {
		t.Fatal(err)
	}
	if err := setDNS(t, s1, model.DNSConfig{Provider: "cloudflare", Env: map[string]string{"CF_DNS_API_TOKEN": "tok"}}); err != nil {
		t.Fatal(err)
	}
	s1.Close()

	s2, err := Open(ctx, path, WithCipher(testCipher(t, 2))) // another secret.key
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	cfg, err := s2.GetDNS(ctx)
	if !errors.Is(err, ErrDNSUnreadable) || !errors.Is(err, secrets.ErrAuthentication) {
		t.Fatalf("got %v", err)
	}
	if cfg.Provider != "cloudflare" || len(cfg.Env) != 0 {
		t.Errorf("provider kept, variables empty: %+v", cfg)
	}
}

// The default-email/resolver settings update must leave the DNS columns alone.
func TestUpdateSettingsKeepsDNS(t *testing.T) {
	s, ctx := openWithCipher(t), context.Background()
	want := model.DNSConfig{Provider: "hetzner", Env: map[string]string{"HETZNER_API_KEY": "k1"}}
	if err := setDNS(t, s, want); err != nil {
		t.Fatal(err)
	}
	cur, _ := s.GetSettings(ctx)
	cur.DefaultACMEEmail = "a@example.com"
	if err := s.UpdateSettings(ctx, cur); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetDNS(ctx); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%+v, %v", got, err)
	}
}
