package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

// ResolverNameTakenError reports that another resolver has the name. It matches
// ErrConflict with errors.Is.
type ResolverNameTakenError struct{ Name string }

func (e *ResolverNameTakenError) Error() string {
	return fmt.Sprintf("a resolver named %q already exists", e.Name)
}

func (e *ResolverNameTakenError) Is(target error) bool { return target == ErrConflict }

// ResolverInUseError reports that hosts still use a resolver, so it cannot be
// deleted. Domains lists the domains of those hosts (first domain of each, in
// host order) so the UI can name them. It matches ErrConflict with errors.Is.
type ResolverInUseError struct{ Domains []string }

func (e *ResolverInUseError) Error() string {
	return "the resolver is used by hosts: " + strings.Join(e.Domains, ", ")
}

func (e *ResolverInUseError) Is(target error) bool { return target == ErrConflict }

// ResolverChallengeLockedError reports that a resolver's challenge cannot change
// because hosts with wildcard domains use it, and only the DNS challenge can
// prove a wildcard. Domains lists the wildcard domains. It matches ErrConflict.
type ResolverChallengeLockedError struct{ Domains []string }

func (e *ResolverChallengeLockedError) Error() string {
	return "the challenge cannot change: hosts with wildcard domains use this resolver (" + strings.Join(e.Domains, ", ") + ")"
}

func (e *ResolverChallengeLockedError) Is(target error) bool { return target == ErrConflict }

// checkDNSChallenge refuses the dns challenge while no DNS provider is set in
// settings: the static config could not name one, and Traefik would not start
// (docs/architecture.md 7.4). The error is a *model.ValidationError on challenge.
func (t *Tx) checkDNSChallenge(ctx context.Context, r model.Resolver) error {
	if r.Challenge != model.ChallengeDNS {
		return nil
	}
	provider, err := t.DNSProvider(ctx)
	if err != nil {
		return err
	}
	if provider == "" {
		return &model.ValidationError{Field: "challenge", Message: "the DNS challenge needs a DNS provider: set one up in the DNS settings first"}
	}
	return nil
}

// checkHTTPChallenge refuses the http challenge while no entrypoint listens on
// plain HTTP: Traefik answers HTTP-01 on one (see
// [model.HTTPChallengeEntrypoint]), and naming none would stop it starting. The
// error is a *model.ValidationError on challenge.
func (t *Tx) checkHTTPChallenge(ctx context.Context, r model.Resolver) error {
	if r.Challenge != model.ChallengeHTTP {
		return nil
	}
	ok, err := t.hasHTTPListener(ctx)
	if err != nil || ok {
		return err
	}
	return &model.ValidationError{Field: "challenge", Message: "the HTTP challenge needs an entrypoint with an HTTP port: add one first"}
}

// hasHTTPListener reports whether any entrypoint has a plain-HTTP port.
func (t *Tx) hasHTTPListener(ctx context.Context) (bool, error) {
	var ok bool
	err := t.q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM entrypoints WHERE http_port IS NOT NULL)`).Scan(&ok)
	return ok, err
}

// wildcardHostsUsingResolver returns the wildcard domains of the hosts that
// reference the resolver, in host order.
func (t *Tx) wildcardHostsUsingResolver(ctx context.Context, id int64) ([]string, error) {
	rows, err := t.q.QueryContext(ctx,
		`SELECT d.domain FROM host_domains d JOIN hosts h ON h.id = d.host_id
		  WHERE h.acme_resolver_id = ? AND d.domain LIKE '*.%' ORDER BY d.id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

const resolverColumns = `id, name, email, challenge, use_staging, created_at, updated_at`

// CreateResolver stores a new resolver and returns it as stored. It returns a
// *ResolverNameTakenError if the name is taken (ignoring case).
func (t *Tx) CreateResolver(ctx context.Context, r model.Resolver) (model.Resolver, error) {
	if err := t.checkDNSChallenge(ctx, r); err != nil {
		return model.Resolver{}, err
	}
	if err := t.checkHTTPChallenge(ctx, r); err != nil {
		return model.Resolver{}, err
	}
	res, err := t.q.ExecContext(ctx,
		`INSERT INTO acme_resolvers (name, email, challenge, use_staging) VALUES (?, ?, ?, ?)`,
		r.Name, r.Email, r.Challenge, r.UseStaging)
	if err != nil {
		return model.Resolver{}, nameTaken(err, r.Name)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return model.Resolver{}, err
	}
	return t.GetResolver(ctx, id)
}

// UpdateResolver replaces a resolver's fields. It returns ErrNotFound if it
// does not exist and a *ResolverNameTakenError if another one has the name.
func (t *Tx) UpdateResolver(ctx context.Context, r model.Resolver) (model.Resolver, error) {
	if err := t.checkDNSChallenge(ctx, r); err != nil {
		return model.Resolver{}, err
	}
	if err := t.checkHTTPChallenge(ctx, r); err != nil {
		return model.Resolver{}, err
	}
	if r.Challenge != model.ChallengeDNS {
		// Wildcard hosts exist only on a DNS resolver; moving it to another
		// challenge would leave them unable to get a certificate.
		domains, err := t.wildcardHostsUsingResolver(ctx, r.ID)
		if err != nil {
			return model.Resolver{}, err
		}
		if len(domains) > 0 {
			return model.Resolver{}, &ResolverChallengeLockedError{Domains: domains}
		}
	}
	res, err := t.q.ExecContext(ctx,
		`UPDATE acme_resolvers SET name = ?, email = ?, challenge = ?, use_staging = ?,
		        updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
		  WHERE id = ?`,
		r.Name, r.Email, r.Challenge, r.UseStaging, r.ID)
	if err != nil {
		return model.Resolver{}, nameTaken(err, r.Name)
	}
	if n, err := res.RowsAffected(); err != nil {
		return model.Resolver{}, err
	} else if n == 0 {
		return model.Resolver{}, ErrNotFound
	}
	return t.GetResolver(ctx, r.ID)
}

// DeleteResolver removes a resolver. It returns ErrNotFound if it does not
// exist and a *ResolverInUseError, deleting nothing, if any host uses it. The
// default-resolver setting that points at it is cleared by the database.
func (t *Tx) DeleteResolver(ctx context.Context, id int64) error {
	if _, err := t.GetResolver(ctx, id); err != nil {
		return err
	}
	domains, err := t.HostsUsingResolver(ctx, id)
	if err != nil {
		return err
	}
	if len(domains) > 0 {
		return &ResolverInUseError{Domains: domains}
	}
	_, err = t.q.ExecContext(ctx, `DELETE FROM acme_resolvers WHERE id = ?`, id)
	return err
}

// HostsUsingResolver returns the first domain of every host that references
// the resolver, in host order. The foreign key hosts.acme_resolver_id has no
// ON DELETE action, so it backs this check up: deleting a used resolver fails
// in the database even if a caller forgets to ask.
func (t *Tx) HostsUsingResolver(ctx context.Context, id int64) ([]string, error) {
	rows, err := t.q.QueryContext(ctx,
		`SELECT COALESCE((SELECT d.domain FROM host_domains d WHERE d.host_id = h.id ORDER BY d.id LIMIT 1), '')
		   FROM hosts h WHERE h.acme_resolver_id = ? ORDER BY h.id`, id)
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

// GetResolver returns one resolver, or ErrNotFound.
func (t *Tx) GetResolver(ctx context.Context, id int64) (model.Resolver, error) {
	rs, err := t.listResolvers(ctx, `WHERE id = ?`, id)
	if err != nil {
		return model.Resolver{}, err
	}
	if len(rs) == 0 {
		return model.Resolver{}, ErrNotFound
	}
	return rs[0], nil
}

// ListResolvers returns every resolver, oldest first.
func (t *Tx) ListResolvers(ctx context.Context) ([]model.Resolver, error) {
	return t.listResolvers(ctx, ``)
}

func (t *Tx) listResolvers(ctx context.Context, where string, args ...any) ([]model.Resolver, error) {
	rows, err := t.q.QueryContext(ctx,
		`SELECT `+resolverColumns+` FROM acme_resolvers `+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Resolver{}
	for rows.Next() {
		var r model.Resolver
		var created, updated string
		if err := rows.Scan(&r.ID, &r.Name, &r.Email, &r.Challenge, &r.UseStaging, &created, &updated); err != nil {
			return nil, err
		}
		if r.CreatedAt, err = time.Parse(timeLayout, created); err != nil {
			return nil, err
		}
		if r.UpdatedAt, err = time.Parse(timeLayout, updated); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// nameTaken turns the unique-name violation into a *ResolverNameTakenError.
func nameTaken(err error, name string) error {
	if strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return &ResolverNameTakenError{Name: name}
	}
	return err
}

// The Store methods run in their own transaction.

func (s *Store) CreateResolver(ctx context.Context, r model.Resolver) (out model.Resolver, err error) {
	err = s.WithTx(ctx, func(t *Tx) (e error) { out, e = t.CreateResolver(ctx, r); return })
	return
}

func (s *Store) UpdateResolver(ctx context.Context, r model.Resolver) (out model.Resolver, err error) {
	err = s.WithTx(ctx, func(t *Tx) (e error) { out, e = t.UpdateResolver(ctx, r); return })
	return
}

func (s *Store) DeleteResolver(ctx context.Context, id int64) error {
	return s.WithTx(ctx, func(t *Tx) error { return t.DeleteResolver(ctx, id) })
}

func (s *Store) GetResolver(ctx context.Context, id int64) (model.Resolver, error) {
	return (&Tx{q: s.db, cipher: s.cipher}).GetResolver(ctx, id)
}

func (s *Store) ListResolvers(ctx context.Context) ([]model.Resolver, error) {
	return (&Tx{q: s.db, cipher: s.cipher}).ListResolvers(ctx)
}
