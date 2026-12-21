package apply

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
)

func (e *env) setDNS(t *testing.T, cfg model.DNSConfig) Result {
	t.Helper()
	res, err := e.a.Apply(context.Background(), func(tx *store.Tx) error { return tx.SetDNS(context.Background(), cfg) })
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func (e *env) envFile(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(e.data, EnvFile))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestEnvFileIsWrittenPrivatelyFromDecryptedValues(t *testing.T) {
	e := setupCerts(t)
	if err := e.a.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := e.envFile(t); strings.Contains(got, "=") {
		t.Fatalf("no provider yet, but the file has variables: %q", got)
	}
	e.setDNS(t, model.DNSConfig{Provider: "cloudflare", Env: map[string]string{"CF_DNS_API_TOKEN": "tok-123"}})
	if got := e.envFile(t); !strings.Contains(got, "CF_DNS_API_TOKEN=tok-123\n") {
		t.Fatalf("env file: %q", got)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(filepath.Join(e.data, EnvFile))
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v, %v: the file holds secrets and must be 0600", fi.Mode(), err)
		}
	}
	// No temporary file is left behind.
	entries, _ := os.ReadDir(e.data)
	for _, en := range entries {
		if strings.HasSuffix(en.Name(), ".tmp") {
			t.Errorf("leftover %s", en.Name())
		}
	}
}

func TestEnvChangeRestartsTraefikAndNothingElseDoes(t *testing.T) {
	e := setupCerts(t)
	if err := e.a.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	base := e.ctrl.count()

	res := e.setDNS(t, model.DNSConfig{Provider: "hetzner", Env: map[string]string{"HETZNER_API_KEY": "k1"}})
	if !res.EnvChanged || res.StaticChanged || !res.Restarted || e.ctrl.count() != base+1 {
		t.Fatalf("a new credential must restart Traefik: %+v, restarts %d", res, e.ctrl.count()-base)
	}
	// Saving the same values again re-encrypts them (a new nonce) but the file
	// is byte-identical, so nothing restarts.
	res = e.setDNS(t, model.DNSConfig{Provider: "hetzner", Env: map[string]string{"HETZNER_API_KEY": "k1"}})
	if res.EnvChanged || res.Restarted || e.ctrl.count() != base+1 {
		t.Fatalf("unchanged credentials must not restart: %+v", res)
	}
	res = e.setDNS(t, model.DNSConfig{Provider: "hetzner", Env: map[string]string{"HETZNER_API_KEY": "k2"}})
	if !res.EnvChanged || !res.Restarted || e.ctrl.count() != base+2 {
		t.Fatalf("a changed value must restart: %+v", res)
	}
	// An ordinary host change leaves the env file alone.
	res, err := e.a.Apply(context.Background(), func(tx *store.Tx) error {
		_, err := tx.CreateHost(context.Background(), model.Host{Kind: model.KindProxy, Enabled: true,
			Domains: []string{"a.example.com"}, UpstreamScheme: "http", UpstreamHost: "10.0.0.1", UpstreamPort: 80, EntrypointIDs: []int64{1}})
		return err
	})
	if err != nil || res.EnvChanged || res.Restarted {
		t.Fatalf("host change: %+v, %v", res, err)
	}
}

func TestStartRepairsADeletedEnvFile(t *testing.T) {
	e := setupCerts(t)
	e.setDNS(t, model.DNSConfig{Provider: "hetzner", Env: map[string]string{"HETZNER_API_KEY": "k1"}})
	if err := os.Remove(filepath.Join(e.data, EnvFile)); err != nil {
		t.Fatal(err)
	}
	if err := e.a.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(e.envFile(t), "HETZNER_API_KEY=k1") {
		t.Fatal("Start did not rewrite traefik.env")
	}
}

// A replaced secret.key must not make the Panel unusable: the credentials are
// logged as unreadable and traefik.env is rendered without them.
func TestUnreadableCredentialsDoNotBlockTheApply(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "t.db")
	data := filepath.Join(t.TempDir(), "data")

	s1, err := store.Open(ctx, path, store.WithCipher(cipher(t, 1)))
	if err != nil {
		t.Fatal(err)
	}
	if err := s1.WithTx(ctx, func(tx *store.Tx) error {
		return tx.SetDNS(ctx, model.DNSConfig{Provider: "cloudflare", Env: map[string]string{"CF_DNS_API_TOKEN": "tok"}})
	}); err != nil {
		t.Fatal(err)
	}
	s1.Close()

	s2, err := store.Open(ctx, path, store.WithCipher(cipher(t, 2)))
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	var logs bytes.Buffer
	a, err := New(s2, &recorder{}, data, WithLogger(newTestLogger(&logs)))
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Start(ctx); err != nil {
		t.Fatalf("Start must survive: %v", err)
	}
	b, _ := os.ReadFile(filepath.Join(data, EnvFile))
	if strings.Contains(string(b), "tok") || strings.Contains(string(b), "CF_DNS") {
		t.Errorf("env file: %q", b)
	}
	if !strings.Contains(logs.String(), "cannot be decrypted") || strings.Contains(logs.String(), "tok") {
		t.Errorf("log: %q", logs.String())
	}
}

func TestInvalidStoredDNSConfigFailsTheApplyWithoutWriting(t *testing.T) {
	e := setupCerts(t)
	// A value that validation would refuse, planted behind the store's back.
	err := e.st.WithTx(context.Background(), func(tx *store.Tx) error {
		return tx.SetDNS(context.Background(), model.DNSConfig{Provider: "cloudflare", Env: map[string]string{"A": "ok"}})
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.a.Apply(context.Background(), func(tx *store.Tx) error {
		return tx.SetDNS(context.Background(), model.DNSConfig{Provider: "cloudflare", Env: map[string]string{"A": "bad\nvalue"}})
	}); err == nil {
		t.Fatal("expected a validation error")
	} else {
		var ve *model.ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("got %v", err)
		}
	}
	if _, err := os.Stat(filepath.Join(e.data, EnvFile)); err == nil {
		t.Error("a rejected change wrote the env file")
	}
}
