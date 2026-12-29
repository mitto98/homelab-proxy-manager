package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

// KeyPurpose is the AAD purpose of a custom certificate's private key
// (docs/architecture.md section 5): a ciphertext copied into another column
// fails to decrypt.
const KeyPurpose = "custom_certificates.private_key"

// CertificateNameTakenError reports that another certificate has the name. It
// matches ErrConflict with errors.Is.
type CertificateNameTakenError struct{ Name string }

func (e *CertificateNameTakenError) Error() string {
	return fmt.Sprintf("a certificate named %q already exists", e.Name)
}

func (e *CertificateNameTakenError) Is(target error) bool { return target == ErrConflict }

// CertificateInUseError reports that hosts still use a certificate, so it
// cannot be deleted. Domains lists the first domain of each such host, in host
// order, so the UI can name them. It matches ErrConflict with errors.Is.
type CertificateInUseError struct{ Domains []string }

func (e *CertificateInUseError) Error() string {
	return "the certificate is used by hosts: " + strings.Join(e.Domains, ", ")
}

func (e *CertificateInUseError) Is(target error) bool { return target == ErrConflict }

// CertificateUncoversError reports that replacing a certificate would leave
// domains of hosts that use it without a covering name. Domains lists them.
// It matches ErrConflict with errors.Is.
type CertificateUncoversError struct{ Domains []string }

func (e *CertificateUncoversError) Error() string {
	return "the new certificate does not cover domains of hosts that use it: " + strings.Join(e.Domains, ", ")
}

func (e *CertificateUncoversError) Is(target error) bool { return target == ErrConflict }

const certificateColumns = `id, name, domains, certificate_pem, not_after, authority_id, created_at, updated_at`

// CreateCertificate stores a parsed certificate, encrypting its key, and
// returns it as stored. It returns a *CertificateNameTakenError if the name is
// taken (ignoring case).
func (t *Tx) CreateCertificate(ctx context.Context, name string, p model.ParsedCertificate) (model.CustomCertificate, error) {
	return t.createCertificate(ctx, name, nil, p)
}

// CreateIssuedCertificate is CreateCertificate for a certificate the CA with
// authorityID signed.
func (t *Tx) CreateIssuedCertificate(ctx context.Context, name string, authorityID int64, p model.ParsedCertificate) (model.CustomCertificate, error) {
	return t.createCertificate(ctx, name, &authorityID, p)
}

func (t *Tx) createCertificate(ctx context.Context, name string, authorityID *int64, p model.ParsedCertificate) (model.CustomCertificate, error) {
	enc, err := t.encryptKey(p.KeyPEM)
	if err != nil {
		return model.CustomCertificate{}, err
	}
	domains, err := json.Marshal(p.Domains)
	if err != nil {
		return model.CustomCertificate{}, err
	}
	res, err := t.q.ExecContext(ctx,
		`INSERT INTO custom_certificates (name, domains, certificate_pem, encrypted_private_key, not_after, authority_id)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		name, string(domains), p.CertificatePEM, enc, p.NotAfter.UTC().Format(timeLayout), authorityID)
	if err != nil {
		return model.CustomCertificate{}, certNameTaken(err, name)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return model.CustomCertificate{}, err
	}
	return t.GetCertificate(ctx, id)
}

// UpdateCertificate replaces a certificate under the same id, so hosts keep
// their reference. It returns ErrNotFound if it does not exist, a
// *CertificateNameTakenError if another certificate has the name, and a
// *CertificateUncoversError, changing nothing, if a host that uses it has a
// domain the new names do not cover.
func (t *Tx) UpdateCertificate(ctx context.Context, id int64, name string, p model.ParsedCertificate) (model.CustomCertificate, error) {
	return t.updateCertificate(ctx, id, name, nil, p)
}

// RenameCertificate changes only a certificate's name. It returns ErrNotFound
// if it does not exist and a *CertificateNameTakenError if another certificate
// has the name.
func (t *Tx) RenameCertificate(ctx context.Context, id int64, name string) (model.CustomCertificate, error) {
	if _, err := t.GetCertificate(ctx, id); err != nil {
		return model.CustomCertificate{}, err
	}
	_, err := t.q.ExecContext(ctx,
		`UPDATE custom_certificates SET name = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = ?`,
		name, id)
	if err != nil {
		return model.CustomCertificate{}, certNameTaken(err, name)
	}
	return t.GetCertificate(ctx, id)
}

// ReissueCertificate replaces a certificate with one the CA authorityID
// signed, under the same id and name.
func (t *Tx) ReissueCertificate(ctx context.Context, id, authorityID int64, p model.ParsedCertificate) (model.CustomCertificate, error) {
	old, err := t.GetCertificate(ctx, id)
	if err != nil {
		return model.CustomCertificate{}, err
	}
	return t.updateCertificate(ctx, id, old.Name, &authorityID, p)
}

func (t *Tx) updateCertificate(ctx context.Context, id int64, name string, authorityID *int64, p model.ParsedCertificate) (model.CustomCertificate, error) {
	if _, err := t.GetCertificate(ctx, id); err != nil {
		return model.CustomCertificate{}, err
	}
	uncovered, err := t.uncoveredBy(ctx, id, p.Domains)
	if err != nil {
		return model.CustomCertificate{}, err
	}
	if len(uncovered) > 0 {
		return model.CustomCertificate{}, &CertificateUncoversError{Domains: uncovered}
	}
	enc, err := t.encryptKey(p.KeyPEM)
	if err != nil {
		return model.CustomCertificate{}, err
	}
	domains, err := json.Marshal(p.Domains)
	if err != nil {
		return model.CustomCertificate{}, err
	}
	_, err = t.q.ExecContext(ctx,
		`UPDATE custom_certificates SET name = ?, domains = ?, certificate_pem = ?, encrypted_private_key = ?,
		        not_after = ?, authority_id = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
		  WHERE id = ?`,
		name, string(domains), p.CertificatePEM, enc, p.NotAfter.UTC().Format(timeLayout), authorityID, id)
	if err != nil {
		return model.CustomCertificate{}, certNameTaken(err, name)
	}
	return t.GetCertificate(ctx, id)
}

// DeleteCertificate removes a certificate. It returns ErrNotFound if it does
// not exist and a *CertificateInUseError, deleting nothing, if any host uses
// it. The foreign key on hosts.custom_certificate_id backs the check up.
func (t *Tx) DeleteCertificate(ctx context.Context, id int64) error {
	if _, err := t.GetCertificate(ctx, id); err != nil {
		return err
	}
	domains, err := t.HostsUsingCertificate(ctx, id)
	if err != nil {
		return err
	}
	if len(domains) > 0 {
		return &CertificateInUseError{Domains: domains}
	}
	_, err = t.q.ExecContext(ctx, `DELETE FROM custom_certificates WHERE id = ?`, id)
	return err
}

// HostsUsingCertificate returns the first domain of every host that references
// the certificate, in host order.
func (t *Tx) HostsUsingCertificate(ctx context.Context, id int64) ([]string, error) {
	rows, err := t.q.QueryContext(ctx,
		`SELECT COALESCE((SELECT d.domain FROM host_domains d WHERE d.host_id = h.id ORDER BY d.id LIMIT 1), '')
		   FROM hosts h WHERE h.custom_certificate_id = ? ORDER BY h.id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var domains []string
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		domains = append(domains, d)
	}
	return domains, rows.Err()
}

// uncoveredBy returns the domains of hosts using certificate id that none of
// names covers, in host order.
func (t *Tx) uncoveredBy(ctx context.Context, id int64, names []string) ([]string, error) {
	rows, err := t.q.QueryContext(ctx,
		`SELECT d.domain FROM host_domains d JOIN hosts h ON h.id = d.host_id
		  WHERE h.custom_certificate_id = ? ORDER BY d.id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []string
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		all = append(all, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return model.UncoveredDomains(names, all), nil
}

// CertificatePrivateKey returns the decrypted private key PEM of a
// certificate. The apply pipeline (to write the file Traefik reads), the
// certificate update (to check a new certificate against the kept key) and the
// key download of a certificate an authority signed call it. No API response
// ever carries the key of an uploaded certificate.
func (t *Tx) CertificatePrivateKey(ctx context.Context, id int64) ([]byte, error) {
	if t.cipher == nil {
		return nil, ErrNoCipher
	}
	var enc string
	err := t.q.QueryRowContext(ctx, `SELECT encrypted_private_key FROM custom_certificates WHERE id = ?`, id).Scan(&enc)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return t.cipher.Decrypt(KeyPurpose, enc)
}

func (t *Tx) encryptKey(key []byte) (string, error) {
	if t.cipher == nil {
		return "", ErrNoCipher
	}
	return t.cipher.Encrypt(KeyPurpose, key)
}

// GetCertificate returns one certificate, or ErrNotFound.
func (t *Tx) GetCertificate(ctx context.Context, id int64) (model.CustomCertificate, error) {
	cs, err := t.listCertificates(ctx, `WHERE id = ?`, id)
	if err != nil {
		return model.CustomCertificate{}, err
	}
	if len(cs) == 0 {
		return model.CustomCertificate{}, ErrNotFound
	}
	return cs[0], nil
}

// ListCertificates returns every certificate, oldest first.
func (t *Tx) ListCertificates(ctx context.Context) ([]model.CustomCertificate, error) {
	return t.listCertificates(ctx, ``)
}

func (t *Tx) listCertificates(ctx context.Context, where string, args ...any) ([]model.CustomCertificate, error) {
	rows, err := t.q.QueryContext(ctx,
		`SELECT `+certificateColumns+` FROM custom_certificates `+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.CustomCertificate{}
	for rows.Next() {
		var c model.CustomCertificate
		var domains, notAfter, created, updated string
		var authority sql.NullInt64
		if err := rows.Scan(&c.ID, &c.Name, &domains, &c.CertificatePEM, &notAfter, &authority, &created, &updated); err != nil {
			return nil, err
		}
		if authority.Valid {
			c.AuthorityID = &authority.Int64
		}
		if err := json.Unmarshal([]byte(domains), &c.Domains); err != nil {
			return nil, fmt.Errorf("certificate %d: bad domains: %w", c.ID, err)
		}
		if c.NotAfter, err = time.Parse(timeLayout, notAfter); err != nil {
			return nil, err
		}
		if c.CreatedAt, err = time.Parse(timeLayout, created); err != nil {
			return nil, err
		}
		if c.UpdatedAt, err = time.Parse(timeLayout, updated); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func certNameTaken(err error, name string) error {
	if strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return &CertificateNameTakenError{Name: name}
	}
	return err
}

// The Store methods run in their own transaction.

func (s *Store) CreateCertificate(ctx context.Context, name string, p model.ParsedCertificate) (out model.CustomCertificate, err error) {
	err = s.WithTx(ctx, func(t *Tx) (e error) { out, e = t.CreateCertificate(ctx, name, p); return })
	return
}

func (s *Store) UpdateCertificate(ctx context.Context, id int64, name string, p model.ParsedCertificate) (out model.CustomCertificate, err error) {
	err = s.WithTx(ctx, func(t *Tx) (e error) { out, e = t.UpdateCertificate(ctx, id, name, p); return })
	return
}

func (s *Store) DeleteCertificate(ctx context.Context, id int64) error {
	return s.WithTx(ctx, func(t *Tx) error { return t.DeleteCertificate(ctx, id) })
}

func (s *Store) GetCertificate(ctx context.Context, id int64) (model.CustomCertificate, error) {
	return (&Tx{q: s.db, cipher: s.cipher}).GetCertificate(ctx, id)
}

func (s *Store) CertificatePrivateKey(ctx context.Context, id int64) ([]byte, error) {
	return (&Tx{q: s.db, cipher: s.cipher}).CertificatePrivateKey(ctx, id)
}

func (s *Store) ListCertificates(ctx context.Context) ([]model.CustomCertificate, error) {
	return (&Tx{q: s.db, cipher: s.cipher}).ListCertificates(ctx)
}

func (s *Store) CreateIssuedCertificate(ctx context.Context, name string, authorityID int64, p model.ParsedCertificate) (out model.CustomCertificate, err error) {
	err = s.WithTx(ctx, func(t *Tx) (e error) { out, e = t.CreateIssuedCertificate(ctx, name, authorityID, p); return })
	return
}
