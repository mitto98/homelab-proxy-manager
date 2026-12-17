package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

// AuthorityKeyPurpose is the AAD purpose of a CA's private key
// (docs/architecture.md section 5).
const AuthorityKeyPurpose = "certificate_authorities.private_key"

// AuthorityNameTakenError reports that another CA has the name. It matches
// ErrConflict with errors.Is.
type AuthorityNameTakenError struct{ Name string }

func (e *AuthorityNameTakenError) Error() string {
	return fmt.Sprintf("a certificate authority named %q already exists", e.Name)
}

func (e *AuthorityNameTakenError) Is(target error) bool { return target == ErrConflict }

// AuthorityInUseError reports that certificates signed by a CA still exist, so
// it cannot be deleted. Names lists them. It matches ErrConflict with
// errors.Is.
type AuthorityInUseError struct{ Names []string }

func (e *AuthorityInUseError) Error() string {
	return "the authority signed certificates that still exist: " + strings.Join(e.Names, ", ")
}

func (e *AuthorityInUseError) Is(target error) bool { return target == ErrConflict }

const authorityColumns = `id, name, subject, certificate_pem, not_after, created_at, updated_at`

// CreateAuthority stores a CA, encrypting its key. It returns an
// *AuthorityNameTakenError if the name is taken (ignoring case).
func (t *Tx) CreateAuthority(ctx context.Context, name string, p model.ParsedAuthority) (model.CertificateAuthority, error) {
	if t.cipher == nil {
		return model.CertificateAuthority{}, ErrNoCipher
	}
	enc, err := t.cipher.Encrypt(AuthorityKeyPurpose, p.KeyPEM)
	if err != nil {
		return model.CertificateAuthority{}, err
	}
	res, err := t.q.ExecContext(ctx,
		`INSERT INTO certificate_authorities (name, subject, certificate_pem, encrypted_private_key, not_after)
		 VALUES (?, ?, ?, ?, ?)`,
		name, p.Subject, p.CertificatePEM, enc, p.NotAfter.UTC().Format(timeLayout))
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return model.CertificateAuthority{}, &AuthorityNameTakenError{Name: name}
		}
		return model.CertificateAuthority{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return model.CertificateAuthority{}, err
	}
	return t.GetAuthority(ctx, id)
}

// DeleteAuthority removes a CA. It returns ErrNotFound if it does not exist and
// an *AuthorityInUseError, deleting nothing, while certificates it signed exist.
func (t *Tx) DeleteAuthority(ctx context.Context, id int64) error {
	if _, err := t.GetAuthority(ctx, id); err != nil {
		return err
	}
	rows, err := t.q.QueryContext(ctx, `SELECT name FROM custom_certificates WHERE authority_id = ? ORDER BY id`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	var names []string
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
		return &AuthorityInUseError{Names: names}
	}
	_, err = t.q.ExecContext(ctx, `DELETE FROM certificate_authorities WHERE id = ?`, id)
	return err
}

// AuthorityPrivateKey returns the decrypted private key PEM of a CA. Only the
// issuing code calls it; nothing in the API returns it.
func (t *Tx) AuthorityPrivateKey(ctx context.Context, id int64) ([]byte, error) {
	if t.cipher == nil {
		return nil, ErrNoCipher
	}
	var enc string
	err := t.q.QueryRowContext(ctx, `SELECT encrypted_private_key FROM certificate_authorities WHERE id = ?`, id).Scan(&enc)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return t.cipher.Decrypt(AuthorityKeyPurpose, enc)
}

// GetAuthority returns one CA, or ErrNotFound.
func (t *Tx) GetAuthority(ctx context.Context, id int64) (model.CertificateAuthority, error) {
	as, err := t.listAuthorities(ctx, `WHERE id = ?`, id)
	if err != nil {
		return model.CertificateAuthority{}, err
	}
	if len(as) == 0 {
		return model.CertificateAuthority{}, ErrNotFound
	}
	return as[0], nil
}

// ListAuthorities returns every CA, oldest first.
func (t *Tx) ListAuthorities(ctx context.Context) ([]model.CertificateAuthority, error) {
	return t.listAuthorities(ctx, ``)
}

func (t *Tx) listAuthorities(ctx context.Context, where string, args ...any) ([]model.CertificateAuthority, error) {
	rows, err := t.q.QueryContext(ctx,
		`SELECT `+authorityColumns+` FROM certificate_authorities `+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.CertificateAuthority{}
	for rows.Next() {
		var a model.CertificateAuthority
		var notAfter, created, updated string
		if err := rows.Scan(&a.ID, &a.Name, &a.Subject, &a.CertificatePEM, &notAfter, &created, &updated); err != nil {
			return nil, err
		}
		if a.NotAfter, err = time.Parse(timeLayout, notAfter); err != nil {
			return nil, err
		}
		if a.CreatedAt, err = time.Parse(timeLayout, created); err != nil {
			return nil, err
		}
		if a.UpdatedAt, err = time.Parse(timeLayout, updated); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// The Store methods run in their own transaction.

func (s *Store) GetAuthority(ctx context.Context, id int64) (model.CertificateAuthority, error) {
	return (&Tx{q: s.db, cipher: s.cipher}).GetAuthority(ctx, id)
}

func (s *Store) ListAuthorities(ctx context.Context) ([]model.CertificateAuthority, error) {
	return (&Tx{q: s.db, cipher: s.cipher}).ListAuthorities(ctx)
}
