package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

// DNSPurpose binds the stored ciphertext to the settings row's DNS credentials
// (docs/architecture.md section 5): copied into another column it fails to decrypt.
const DNSPurpose = "settings.dns_credentials"

// ErrDNSUnreadable wraps the cipher's error when the stored credentials cannot
// be decrypted (secret.key was replaced or the value is damaged). The provider
// name is still returned by GetDNS next to it; the variables must be entered again.
var ErrDNSUnreadable = errors.New("the stored DNS credentials cannot be decrypted")

// GetDNS returns the DNS provider and its decrypted variables. If the
// credentials cannot be decrypted it returns the provider name with no
// variables and an error wrapping [ErrDNSUnreadable], so callers can degrade
// instead of failing every change (the apply pipeline logs it and writes an
// empty traefik.env: the user can only fix this through the Panel).
func (t *Tx) GetDNS(ctx context.Context) (model.DNSConfig, error) {
	var provider, enc string
	err := t.q.QueryRowContext(ctx, `SELECT dns_provider, dns_credentials FROM settings WHERE id = 1`).Scan(&provider, &enc)
	if err != nil {
		return model.DNSConfig{}, err
	}
	cfg := model.DNSConfig{Provider: provider, Env: map[string]string{}}
	if enc == "" {
		return cfg, nil
	}
	if t.cipher == nil {
		return cfg, ErrNoCipher
	}
	plain, err := t.cipher.Decrypt(DNSPurpose, enc)
	if err != nil {
		return cfg, fmt.Errorf("%w: %w", ErrDNSUnreadable, err)
	}
	if err := json.Unmarshal(plain, &cfg.Env); err != nil {
		return cfg, fmt.Errorf("%w: %w", ErrDNSUnreadable, err)
	}
	return cfg, nil
}

// SetDNS validates and stores the DNS configuration, encrypting the variables
// as one JSON object. A configuration without variables stores an empty column,
// not the ciphertext of "{}". The values are never logged or returned in errors.
func (t *Tx) SetDNS(ctx context.Context, cfg model.DNSConfig) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	if cfg.Provider == "" {
		// A resolver on the dns challenge needs a provider in traefik.yml.
		var names []string
		rows, err := t.q.QueryContext(ctx, `SELECT name FROM acme_resolvers WHERE challenge = 'dns' ORDER BY id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				return err
			}
			names = append(names, n)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if len(names) > 0 {
			return &model.ValidationError{Field: "provider", Message: "the DNS provider cannot be removed while resolvers use the DNS challenge: " + strings.Join(names, ", ")}
		}
	}
	enc := ""
	if len(cfg.Env) > 0 {
		if t.cipher == nil {
			return ErrNoCipher
		}
		plain, err := json.Marshal(cfg.Env)
		if err != nil {
			return err
		}
		if enc, err = t.cipher.Encrypt(DNSPurpose, plain); err != nil {
			return err
		}
	}
	_, err := t.q.ExecContext(ctx,
		`UPDATE settings SET dns_provider = ?, dns_credentials = ?,
		        updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = 1`,
		cfg.Provider, enc)
	return err
}

// DNSProvider returns the provider name only, "" when none is set. Unlike GetDNS
// it never touches the credentials, so it cannot fail on a replaced secret.key.
func (t *Tx) DNSProvider(ctx context.Context) (string, error) {
	var p string
	err := t.q.QueryRowContext(ctx, `SELECT dns_provider FROM settings WHERE id = 1`).Scan(&p)
	return p, err
}

// GetDNS runs in its own transaction.
func (s *Store) GetDNS(ctx context.Context) (model.DNSConfig, error) {
	return (&Tx{q: s.db, cipher: s.cipher}).GetDNS(ctx)
}
