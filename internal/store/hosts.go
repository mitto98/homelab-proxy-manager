package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/secrets"
)

// DomainTakenError reports that a domain already belongs to another host. It
// matches ErrConflict with errors.Is.
type DomainTakenError struct{ Domain string }

func (e *DomainTakenError) Error() string {
	return fmt.Sprintf("domain %q is already used by another host", e.Domain)
}

func (e *DomainTakenError) Is(target error) bool { return target == ErrConflict }

// dbtx is what both *sql.DB and *sql.Tx provide.
type dbtx interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Tx is a database transaction. Host changes made through it are atomic: they
// are all stored, or none are. The apply pipeline ([2.5]) renders Traefik config
// from the same transaction and returns an error from the WithTx callback to
// roll everything back when validation fails.
type Tx struct {
	q      dbtx
	cipher secrets.Cipher
}

// WithTx runs fn in a transaction, committing if it returns nil and rolling
// back otherwise. The store has one database connection, so fn must use only
// the Tx it is given: calling Store methods inside fn would block forever.
func (s *Store) WithTx(ctx context.Context, fn func(*Tx) error) error {
	sqlTx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(&Tx{q: sqlTx, cipher: s.cipher}); err != nil {
		sqlTx.Rollback()
		return err
	}
	return sqlTx.Commit()
}

// CreateHost stores a new host with its domains and returns it as stored.
func (t *Tx) CreateHost(ctx context.Context, h model.Host) (model.Host, error) {
	if err := t.checkDomains(ctx, 0, h.Domains); err != nil {
		return model.Host{}, err
	}
	if err := t.checkResolver(ctx, h.ACMEResolverID, h.Domains); err != nil {
		return model.Host{}, err
	}
	if err := t.checkCertificate(ctx, h.CustomCertificateID, h.Domains); err != nil {
		return model.Host{}, err
	}
	if err := t.checkAccessList(ctx, h.AccessListID); err != nil {
		return model.Host{}, err
	}
	if err := t.checkEntrypoints(ctx, h.EntrypointIDs); err != nil {
		return model.Host{}, err
	}
	if err := t.checkRedirectCycle(ctx, h); err != nil {
		return model.Host{}, err
	}
	target, code, preserve := redirectColumns(h)
	res, err := t.q.ExecContext(ctx,
		`INSERT INTO hosts (kind, enabled, upstream_scheme, upstream_host, upstream_port, upstream_skip_tls_verify,
		                    redirect_target, redirect_status_code, redirect_preserve_path,
		                    acme_resolver_id, custom_certificate_id, access_list_id, force_https, hsts_enabled, hsts_include_subdomains,
		                    default_entrypoint)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		h.Kind, h.Enabled, nullString(h.UpstreamScheme), nullString(h.UpstreamHost), nullPort(h.UpstreamPort), h.UpstreamSkipTLSVerify,
		target, code, preserve,
		h.ACMEResolverID, h.CustomCertificateID, h.AccessListID, h.ForceHTTPS, h.HSTSEnabled, h.HSTSIncludeSubdomains,
		h.DefaultEntrypoint)
	if err != nil {
		return model.Host{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return model.Host{}, err
	}
	if err := t.insertDomains(ctx, id, h.Domains); err != nil {
		return model.Host{}, err
	}
	if err := t.insertEntrypoints(ctx, id, h.EntrypointIDs); err != nil {
		return model.Host{}, err
	}
	return t.GetHost(ctx, id)
}

// UpdateHost replaces a host's fields and domains. It returns ErrNotFound if
// the host does not exist.
func (t *Tx) UpdateHost(ctx context.Context, h model.Host) (model.Host, error) {
	// An id of the other kind is unknown, before any other check can answer
	// something about it (a domain conflict, say).
	// A host that does not exist at all keeps the order of the other checks
	// (validation first, then ErrNotFound from the UPDATE below).
	if cur, err := t.GetHost(ctx, h.ID); err == nil && cur.Kind != h.Kind {
		return model.Host{}, ErrNotFound
	} else if err != nil && !errors.Is(err, ErrNotFound) {
		return model.Host{}, err
	}
	if err := t.checkDomains(ctx, h.ID, h.Domains); err != nil {
		return model.Host{}, err
	}
	if err := t.checkResolver(ctx, h.ACMEResolverID, h.Domains); err != nil {
		return model.Host{}, err
	}
	if err := t.checkCertificate(ctx, h.CustomCertificateID, h.Domains); err != nil {
		return model.Host{}, err
	}
	if err := t.checkAccessList(ctx, h.AccessListID); err != nil {
		return model.Host{}, err
	}
	if err := t.checkEntrypoints(ctx, h.EntrypointIDs); err != nil {
		return model.Host{}, err
	}
	if err := t.checkRedirectCycle(ctx, h); err != nil {
		return model.Host{}, err
	}
	target, code, preserve := redirectColumns(h)
	// A host never changes kind: the kind in the WHERE clause makes a Proxy
	// Host's id unknown to the Redirection Hosts routes and the other way round.
	res, err := t.q.ExecContext(ctx,
		`UPDATE hosts SET enabled = ?, upstream_scheme = ?, upstream_host = ?, upstream_port = ?,
		        upstream_skip_tls_verify = ?, redirect_target = ?, redirect_status_code = ?, redirect_preserve_path = ?,
		        acme_resolver_id = ?, custom_certificate_id = ?, access_list_id = ?, force_https = ?, hsts_enabled = ?,
		        hsts_include_subdomains = ?, default_entrypoint = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
		  WHERE id = ? AND kind = ?`,
		h.Enabled, nullString(h.UpstreamScheme), nullString(h.UpstreamHost), nullPort(h.UpstreamPort), h.UpstreamSkipTLSVerify,
		target, code, preserve,
		h.ACMEResolverID, h.CustomCertificateID, h.AccessListID, h.ForceHTTPS, h.HSTSEnabled, h.HSTSIncludeSubdomains,
		h.DefaultEntrypoint, h.ID, h.Kind)
	if err != nil {
		return model.Host{}, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return model.Host{}, err
	} else if n == 0 {
		return model.Host{}, ErrNotFound
	}
	if _, err := t.q.ExecContext(ctx, `DELETE FROM host_domains WHERE host_id = ?`, h.ID); err != nil {
		return model.Host{}, err
	}
	if err := t.insertDomains(ctx, h.ID, h.Domains); err != nil {
		return model.Host{}, err
	}
	if _, err := t.q.ExecContext(ctx, `DELETE FROM host_entrypoints WHERE host_id = ?`, h.ID); err != nil {
		return model.Host{}, err
	}
	if err := t.insertEntrypoints(ctx, h.ID, h.EntrypointIDs); err != nil {
		return model.Host{}, err
	}
	return t.GetHost(ctx, h.ID)
}

// DeleteHost removes a host and, by cascade, its domains.
func (t *Tx) DeleteHost(ctx context.Context, id int64) error {
	res, err := t.q.ExecContext(ctx, `DELETE FROM hosts WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrNotFound
	}
	return nil
}

// GetHost returns one host, or ErrNotFound.
func (t *Tx) GetHost(ctx context.Context, id int64) (model.Host, error) {
	hosts, err := t.listHosts(ctx, `WHERE h.id = ?`, id)
	if err != nil {
		return model.Host{}, err
	}
	if len(hosts) == 0 {
		return model.Host{}, ErrNotFound
	}
	return hosts[0], nil
}

// ListHosts returns every host, oldest first.
func (t *Tx) ListHosts(ctx context.Context) ([]model.Host, error) {
	return t.listHosts(ctx, ``)
}

// CreateHost, UpdateHost, DeleteHost, GetHost and ListHosts on the Store each
// run in their own transaction.

func (s *Store) CreateHost(ctx context.Context, h model.Host) (out model.Host, err error) {
	err = s.WithTx(ctx, func(t *Tx) (e error) { out, e = t.CreateHost(ctx, h); return })
	return
}

func (s *Store) UpdateHost(ctx context.Context, h model.Host) (out model.Host, err error) {
	err = s.WithTx(ctx, func(t *Tx) (e error) { out, e = t.UpdateHost(ctx, h); return })
	return
}

func (s *Store) DeleteHost(ctx context.Context, id int64) error {
	return s.WithTx(ctx, func(t *Tx) error { return t.DeleteHost(ctx, id) })
}

func (s *Store) GetHost(ctx context.Context, id int64) (model.Host, error) {
	return (&Tx{q: s.db, cipher: s.cipher}).GetHost(ctx, id)
}

func (s *Store) ListHosts(ctx context.Context) ([]model.Host, error) {
	return (&Tx{q: s.db, cipher: s.cipher}).ListHosts(ctx)
}

// checkResolver returns a *model.ValidationError on field acmeResolverId when
// id names a resolver that does not exist. The foreign key would refuse it too,
// but with an error nobody can show next to the right input.
//
// A host with a wildcard domain must name a resolver that uses the DNS
// challenge: no other challenge can prove a wildcard (docs/architecture.md 7.5).
// A custom certificate does not satisfy this, by the slice's decision.
func (t *Tx) checkResolver(ctx context.Context, id *int64, domains []string) error {
	wildcard := false
	for _, d := range domains {
		wildcard = wildcard || model.IsWildcard(d)
	}
	const needDNS = "a wildcard domain needs a certificate resolver that uses the DNS challenge"
	if id == nil {
		if wildcard {
			return &model.ValidationError{Field: "domains", Message: needDNS}
		}
		return nil
	}
	var challenge string
	err := t.q.QueryRowContext(ctx, `SELECT challenge FROM acme_resolvers WHERE id = ?`, *id).Scan(&challenge)
	if errors.Is(err, sql.ErrNoRows) {
		return &model.ValidationError{Field: "acmeResolverId", Message: fmt.Sprintf("certificate resolver %d does not exist", *id)}
	}
	if err != nil {
		return err
	}
	if wildcard && challenge != model.ChallengeDNS {
		return &model.ValidationError{Field: "domains", Message: needDNS}
	}
	return nil
}

// checkCertificate returns a *model.ValidationError on field customCertificateId
// when id names no certificate, or one whose names do not cover every domain of
// the host. A host the certificate does not cover would load and then be served
// Traefik's default certificate, which is never what an admin who picked a
// certificate meant.
func (t *Tx) checkCertificate(ctx context.Context, id *int64, domains []string) error {
	if id == nil {
		return nil
	}
	c, err := t.GetCertificate(ctx, *id)
	if errors.Is(err, ErrNotFound) {
		return &model.ValidationError{Field: "customCertificateId", Message: fmt.Sprintf("custom certificate %d does not exist", *id)}
	}
	if err != nil {
		return err
	}
	if un := model.UncoveredDomains(c.Domains, domains); len(un) > 0 {
		return model.CoverageError(c.Name, c.Domains, un[0])
	}
	return nil
}

// checkDomains returns a *DomainTakenError if any domain belongs to a host other
// than ownerID (0 for a host that does not exist yet). The unique index is the
// backstop; checking first lets the error name the domain.
func (t *Tx) checkDomains(ctx context.Context, ownerID int64, domains []string) error {
	if len(domains) == 0 {
		return nil
	}
	args := []any{ownerID}
	for _, d := range domains {
		args = append(args, d)
	}
	var taken string
	err := t.q.QueryRowContext(ctx,
		`SELECT domain FROM host_domains
		  WHERE host_id <> ? AND domain IN (`+placeholders(len(domains))+`)
		  ORDER BY id LIMIT 1`, args...).Scan(&taken)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return &DomainTakenError{Domain: taken}
}

func (t *Tx) insertDomains(ctx context.Context, hostID int64, domains []string) error {
	for _, d := range domains {
		if _, err := t.q.ExecContext(ctx,
			`INSERT INTO host_domains (host_id, domain) VALUES (?, ?)`, hostID, d); err != nil {
			return err
		}
	}
	return nil
}

func (t *Tx) listHosts(ctx context.Context, where string, args ...any) ([]model.Host, error) {
	rows, err := t.q.QueryContext(ctx,
		`SELECT h.id, h.kind, h.enabled, COALESCE(h.upstream_scheme, ''), COALESCE(h.upstream_host, ''),
		        COALESCE(h.upstream_port, 0), h.upstream_skip_tls_verify,
		        COALESCE(h.redirect_target, ''), h.redirect_status_code, h.redirect_preserve_path, h.acme_resolver_id, h.custom_certificate_id,
		        h.access_list_id, h.force_https, h.hsts_enabled, h.hsts_include_subdomains, h.default_entrypoint,
		        h.created_at, h.updated_at
		   FROM hosts h `+where+` ORDER BY h.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hosts []model.Host
	byID := map[int64]int{}
	for rows.Next() {
		var h model.Host
		var created, updated string
		if err := rows.Scan(&h.ID, &h.Kind, &h.Enabled, &h.UpstreamScheme, &h.UpstreamHost,
			&h.UpstreamPort, &h.UpstreamSkipTLSVerify,
			&h.RedirectTarget, &h.RedirectStatusCode, &h.RedirectPreservePath, &h.ACMEResolverID, &h.CustomCertificateID,
			&h.AccessListID, &h.ForceHTTPS, &h.HSTSEnabled, &h.HSTSIncludeSubdomains, &h.DefaultEntrypoint, &created, &updated); err != nil {
			return nil, err
		}
		if h.CreatedAt, err = time.Parse(timeLayout, created); err != nil {
			return nil, err
		}
		if h.UpdatedAt, err = time.Parse(timeLayout, updated); err != nil {
			return nil, err
		}
		if h.Kind != model.KindRedirect {
			// The columns hold defaults for a Proxy Host; they mean nothing there.
			h.RedirectStatusCode, h.RedirectPreservePath = 0, false
		}
		h.Domains = []string{}
		h.EntrypointIDs = []int64{}
		byID[h.ID] = len(hosts)
		hosts = append(hosts, h)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()

	// Domains come back in insertion order, which is the order the user gave.
	drows, err := t.q.QueryContext(ctx,
		`SELECT d.host_id, d.domain FROM host_domains d JOIN hosts h ON h.id = d.host_id `+where+` ORDER BY d.id`, args...)
	if err != nil {
		return nil, err
	}
	defer drows.Close()
	for drows.Next() {
		var id int64
		var domain string
		if err := drows.Scan(&id, &domain); err != nil {
			return nil, err
		}
		if i, ok := byID[id]; ok {
			hosts[i].Domains = append(hosts[i].Domains, domain)
		}
	}
	if err := drows.Err(); err != nil {
		return nil, err
	}
	drows.Close()

	// Extra entrypoints in id order.
	erows, err := t.q.QueryContext(ctx,
		`SELECT he.host_id, he.entrypoint_id FROM host_entrypoints he JOIN hosts h ON h.id = he.host_id `+where+` ORDER BY he.entrypoint_id`, args...)
	if err != nil {
		return nil, err
	}
	defer erows.Close()
	for erows.Next() {
		var id, ep int64
		if err := erows.Scan(&id, &ep); err != nil {
			return nil, err
		}
		if i, ok := byID[id]; ok {
			hosts[i].EntrypointIDs = append(hosts[i].EntrypointIDs, ep)
		}
	}
	return hosts, erows.Err()
}

// checkEntrypoints returns a *model.ValidationError on entrypointIds when one of
// the ids names no entrypoint. The foreign key would refuse it too, but with an
// error nobody can show next to the right input.
func (t *Tx) checkEntrypoints(ctx context.Context, ids []int64) error {
	for _, id := range ids {
		var n int
		if err := t.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM entrypoints WHERE id = ?`, id).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return &model.ValidationError{Field: "entrypointIds", Message: fmt.Sprintf("entrypoint %d does not exist", id)}
		}
	}
	return nil
}

func (t *Tx) insertEntrypoints(ctx context.Context, hostID int64, ids []int64) error {
	for _, id := range ids {
		if _, err := t.q.ExecContext(ctx,
			`INSERT INTO host_entrypoints (host_id, entrypoint_id) VALUES (?, ?)`, hostID, id); err != nil {
			return err
		}
	}
	return nil
}

// nullString and nullPort store an empty upstream field as NULL, which is what
// a Redirection Host has (the schema's CHECK wants them set for a Proxy Host).
func nullString(v string) any {
	if v == "" {
		return nil
	}
	return v
}

func nullPort(v int) any {
	if v == 0 {
		return nil
	}
	return v
}

// redirectColumns are the values stored in the redirect columns. A Proxy Host
// stores the column defaults (its model fields are zero).
func redirectColumns(h model.Host) (target any, code int, preserve bool) {
	if h.Kind != model.KindRedirect {
		return nil, model.RedirectPermanent, true
	}
	return h.RedirectTarget, h.RedirectStatusCode, h.RedirectPreservePath
}

// checkRedirectCycle returns a *model.ValidationError on redirectTarget when h is
// a Redirection Host whose target leads back to itself through other
// Redirection Hosts (A redirects to a domain of B, B to a domain of A). Traefik
// skips a redirect to an identical URL but cannot see a cycle between hosts, so
// a browser would bounce until it gives up. Disabled hosts count too: enabling
// one later would otherwise create the loop silently.
func (t *Tx) checkRedirectCycle(ctx context.Context, h model.Host) error {
	if h.Kind != model.KindRedirect {
		return nil
	}
	all, err := t.ListHosts(ctx)
	if err != nil {
		return err
	}
	// hosts[0] is the host being saved, which replaces its stored version.
	hosts := []model.Host{h}
	for _, o := range all {
		if o.Kind == model.KindRedirect && o.ID != h.ID {
			hosts = append(hosts, o)
		}
	}
	cur := h
	for range hosts { // a path without a repeat is at most len(hosts) hops
		tg, err := model.ParseRedirectTarget(cur.RedirectTarget)
		if err != nil {
			return nil // validation reports it
		}
		next := -1
		for i := range hosts {
			if slices.Contains(hosts[i].Domains, tg.Host) {
				next = i
				break
			}
		}
		if next < 0 {
			return nil
		}
		if next == 0 {
			return &model.ValidationError{Field: "redirectTarget",
				Message: fmt.Sprintf("the target leads back to this host (through %q), which would redirect in a loop", cur.Domains[0])}
		}
		cur = hosts[next]
	}
	return nil
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}
