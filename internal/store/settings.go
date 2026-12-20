package store

import (
	"context"
	"database/sql"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

// GetSettings returns the single settings row.
func (t *Tx) GetSettings(ctx context.Context) (model.Settings, error) {
	var s model.Settings
	var def sql.NullInt64
	err := t.q.QueryRowContext(ctx,
		`SELECT http_port, https_port, api_port, default_acme_email, default_resolver_id,
		        traefik_log_level, access_log
		   FROM settings WHERE id = 1`).
		Scan(&s.HTTPPort, &s.HTTPSPort, &s.APIPort, &s.DefaultACMEEmail, &def, &s.TraefikLogLevel, &s.AccessLog)
	if def.Valid {
		id := def.Int64
		s.DefaultResolverID = &id
	}
	return s, err
}

// UpdateSettings replaces the settings row. The database rejects ports outside
// 1..65535. A default resolver that does not exist is a *model.ValidationError
// on "defaultResolverId" (the foreign key would also refuse it, but could not
// say which field was wrong).
func (t *Tx) UpdateSettings(ctx context.Context, s model.Settings) error {
	if s.DefaultResolverID != nil {
		if _, err := t.GetResolver(ctx, *s.DefaultResolverID); err == ErrNotFound {
			return &model.ValidationError{Field: "defaultResolverId", Message: "the default resolver does not exist"}
		} else if err != nil {
			return err
		}
	}
	_, err := t.q.ExecContext(ctx,
		`UPDATE settings SET http_port = ?, https_port = ?, api_port = ?,
		        default_acme_email = ?, default_resolver_id = ?,
		        traefik_log_level = ?, access_log = ?,
		        updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = 1`,
		s.HTTPPort, s.HTTPSPort, s.APIPort, s.DefaultACMEEmail, s.DefaultResolverID,
		s.TraefikLogLevel, s.AccessLog)
	return err
}

// GetSettings and UpdateSettings on the Store each run in their own transaction.

func (s *Store) GetSettings(ctx context.Context) (model.Settings, error) {
	return (&Tx{q: s.db, cipher: s.cipher}).GetSettings(ctx)
}

func (s *Store) UpdateSettings(ctx context.Context, v model.Settings) error {
	return s.WithTx(ctx, func(t *Tx) error { return t.UpdateSettings(ctx, v) })
}
