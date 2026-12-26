package store

import (
	"context"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

// EntrypointInUseError reports that hosts still use an entrypoint, so it cannot
// be deleted. Domains lists the first domain of each of those hosts, in host
// order. It matches ErrConflict with errors.Is.
type EntrypointInUseError struct{ Domains []string }

func (e *EntrypointInUseError) Error() string {
	return "the entrypoint is used by hosts: " + strings.Join(e.Domains, ", ")
}

func (e *EntrypointInUseError) Is(target error) bool { return target == ErrConflict }

// HTTPChallengeListenerError reports that a change would leave no entrypoint
// with an HTTP port while resolvers use the http challenge, which Traefik
// answers on one. Resolvers lists their names. It matches ErrConflict with
// errors.Is.
type HTTPChallengeListenerError struct{ Resolvers []string }

func (e *HTTPChallengeListenerError) Error() string {
	return "no entrypoint would have an HTTP port, which the HTTP challenge of these resolvers needs: " +
		strings.Join(e.Resolvers, ", ")
}

func (e *HTTPChallengeListenerError) Is(target error) bool { return target == ErrConflict }

// checkHTTPChallengeListener returns an *HTTPChallengeListenerError when, as
// the transaction stands, resolvers use the http challenge and no entrypoint
// has an HTTP port. Called after a change, so returning it rolls that back.
func (t *Tx) checkHTTPChallengeListener(ctx context.Context) error {
	if ok, err := t.hasHTTPListener(ctx); err != nil || ok {
		return err
	}
	rows, err := t.q.QueryContext(ctx, `SELECT name FROM acme_resolvers WHERE challenge = ? ORDER BY id`, model.ChallengeHTTP)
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
		return &HTTPChallengeListenerError{Resolvers: names}
	}
	return nil
}

const entrypointColumns = `id, name, bind_ip, http_port, https_port, public_https_port,
	catch_all, catch_all_scheme, catch_all_host, catch_all_port, catch_all_skip_tls_verify, catch_all_proxy_protocol, created_at, updated_at`

// CreateEntrypoint stores a new entrypoint and returns it as stored. A name
// taken, or a listener that clashes, is a *model.ValidationError.
func (t *Tx) CreateEntrypoint(ctx context.Context, e model.Entrypoint) (model.Entrypoint, error) {
	defaultCatchAll(&e)
	if err := t.checkListeners(ctx, e); err != nil {
		return model.Entrypoint{}, err
	}
	res, err := t.q.ExecContext(ctx,
		`INSERT INTO entrypoints (name, bind_ip, http_port, https_port, public_https_port,
		        catch_all, catch_all_scheme, catch_all_host, catch_all_port, catch_all_skip_tls_verify, catch_all_proxy_protocol)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.Name, e.BindIP, e.HTTPPort, e.HTTPSPort, e.PublicHTTPSPort,
		e.CatchAll, e.CatchAllScheme, e.CatchAllHost, e.CatchAllPort, e.CatchAllSkipTLSVerify, e.CatchAllProxyProtocol)
	if err != nil {
		return model.Entrypoint{}, entrypointNameTaken(err, e.Name)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return model.Entrypoint{}, err
	}
	return t.GetEntrypoint(ctx, id)
}

// UpdateEntrypoint replaces an entrypoint's fields. It returns ErrNotFound if it
// does not exist; a name taken or a clash is a *model.ValidationError.
func (t *Tx) UpdateEntrypoint(ctx context.Context, e model.Entrypoint) (model.Entrypoint, error) {
	defaultCatchAll(&e)
	if err := t.checkListeners(ctx, e); err != nil {
		return model.Entrypoint{}, err
	}
	res, err := t.q.ExecContext(ctx,
		`UPDATE entrypoints SET name = ?, bind_ip = ?, http_port = ?, https_port = ?, public_https_port = ?,
		        catch_all = ?, catch_all_scheme = ?, catch_all_host = ?, catch_all_port = ?, catch_all_skip_tls_verify = ?,
		        catch_all_proxy_protocol = ?,
		        updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
		  WHERE id = ?`,
		e.Name, e.BindIP, e.HTTPPort, e.HTTPSPort, e.PublicHTTPSPort,
		e.CatchAll, e.CatchAllScheme, e.CatchAllHost, e.CatchAllPort, e.CatchAllSkipTLSVerify, e.CatchAllProxyProtocol, e.ID)
	if err != nil {
		return model.Entrypoint{}, entrypointNameTaken(err, e.Name)
	}
	if n, err := res.RowsAffected(); err != nil {
		return model.Entrypoint{}, err
	} else if n == 0 {
		return model.Entrypoint{}, ErrNotFound
	}
	if err := t.checkHTTPChallengeListener(ctx); err != nil {
		return model.Entrypoint{}, &model.ValidationError{Field: "httpPort", Message: err.Error()}
	}
	return t.GetEntrypoint(ctx, e.ID)
}

// defaultCatchAll fills the catch-all fields a caller left empty, so the CHECK
// constraints accept an entrypoint that was never normalized.
func defaultCatchAll(e *model.Entrypoint) {
	if e.CatchAll == "" {
		e.CatchAll = model.CatchAllNone
	}
	if e.CatchAllScheme == "" {
		e.CatchAllScheme = model.SchemeHTTP
	}
}

// DeleteEntrypoint removes an entrypoint. It returns ErrNotFound if it does not
// exist and an *EntrypointInUseError, deleting nothing, if any host uses it. Any
// entrypoint can go, the one the migration made from the old default pair
// included; deleting the last one with an HTTP port while a resolver uses the
// http challenge is an *HTTPChallengeListenerError.
func (t *Tx) DeleteEntrypoint(ctx context.Context, id int64) error {
	if _, err := t.GetEntrypoint(ctx, id); err != nil {
		return err
	}
	domains, err := t.HostsUsingEntrypoint(ctx, id)
	if err != nil {
		return err
	}
	if len(domains) > 0 {
		return &EntrypointInUseError{Domains: domains}
	}
	if _, err = t.q.ExecContext(ctx, `DELETE FROM entrypoints WHERE id = ?`, id); err != nil {
		return err
	}
	return t.checkHTTPChallengeListener(ctx)
}

// HostsUsingEntrypoint returns the first domain of every host (Proxy or
// Redirection) served on the entrypoint, in host order. The foreign key
// host_entrypoints.entrypoint_id backs this check up.
func (t *Tx) HostsUsingEntrypoint(ctx context.Context, id int64) ([]string, error) {
	rows, err := t.q.QueryContext(ctx,
		`SELECT COALESCE((SELECT d.domain FROM host_domains d WHERE d.host_id = h.id ORDER BY d.id LIMIT 1), '')
		   FROM hosts h JOIN host_entrypoints he ON he.host_id = h.id
		  WHERE he.entrypoint_id = ? ORDER BY h.id`, id)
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

// GetEntrypoint returns one entrypoint, or ErrNotFound.
func (t *Tx) GetEntrypoint(ctx context.Context, id int64) (model.Entrypoint, error) {
	es, err := t.listEntrypoints(ctx, `WHERE id = ?`, id)
	if err != nil {
		return model.Entrypoint{}, err
	}
	if len(es) == 0 {
		return model.Entrypoint{}, ErrNotFound
	}
	return es[0], nil
}

// ListEntrypoints returns every entrypoint, oldest first.
func (t *Tx) ListEntrypoints(ctx context.Context) ([]model.Entrypoint, error) {
	return t.listEntrypoints(ctx, ``)
}

// checkListeners returns a *model.ValidationError when e's ports clash with a
// listener another entrypoint has, or with the API. The clash is named on the field of the port that clashes.
func (t *Tx) checkListeners(ctx context.Context, e model.Entrypoint) error {
	s, err := t.GetSettings(ctx)
	if err != nil {
		return err
	}
	all, err := t.ListEntrypoints(ctx)
	if err != nil {
		return err
	}
	type owner struct {
		name string
		b    model.Bind
	}
	// The API, then every other entrypoint: the candidate's own stored
	// version is skipped.
	taken := []owner{
		{"the API", model.Bind{IP: netip.MustParseAddr("127.0.0.1"), Port: s.APIPort}},
	}
	for _, o := range all {
		if o.ID == e.ID {
			continue
		}
		for _, b := range o.Binds() {
			taken = append(taken, owner{fmt.Sprintf("entrypoint %q", o.Name), b})
		}
	}
	for _, c := range e.Binds() {
		field := "httpsPort"
		if e.HTTPPort != nil && c.Port == *e.HTTPPort {
			field = "httpPort"
		}
		for _, o := range taken {
			if c.Clashes(o.b) {
				return &model.ValidationError{Field: field,
					Message: fmt.Sprintf("port %d clashes with %s", c.Port, o.name)}
			}
		}
	}
	return nil
}

func (t *Tx) listEntrypoints(ctx context.Context, where string, args ...any) ([]model.Entrypoint, error) {
	rows, err := t.q.QueryContext(ctx,
		`SELECT `+entrypointColumns+` FROM entrypoints `+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Entrypoint{}
	for rows.Next() {
		var e model.Entrypoint
		var created, updated string
		if err := rows.Scan(&e.ID, &e.Name, &e.BindIP, &e.HTTPPort, &e.HTTPSPort, &e.PublicHTTPSPort,
			&e.CatchAll, &e.CatchAllScheme, &e.CatchAllHost, &e.CatchAllPort, &e.CatchAllSkipTLSVerify,
			&e.CatchAllProxyProtocol, &created, &updated); err != nil {
			return nil, err
		}
		if e.CreatedAt, err = time.Parse(timeLayout, created); err != nil {
			return nil, err
		}
		if e.UpdatedAt, err = time.Parse(timeLayout, updated); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// entrypointNameTaken turns the unique-name violation into a *model.ValidationError
// on name.
func entrypointNameTaken(err error, name string) error {
	if strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return &model.ValidationError{Field: "name", Message: fmt.Sprintf("an entrypoint named %q already exists", name)}
	}
	return err
}

// The Store methods run in their own transaction.

func (s *Store) CreateEntrypoint(ctx context.Context, e model.Entrypoint) (out model.Entrypoint, err error) {
	err = s.WithTx(ctx, func(t *Tx) (e2 error) { out, e2 = t.CreateEntrypoint(ctx, e); return })
	return
}

func (s *Store) UpdateEntrypoint(ctx context.Context, e model.Entrypoint) (out model.Entrypoint, err error) {
	err = s.WithTx(ctx, func(t *Tx) (e2 error) { out, e2 = t.UpdateEntrypoint(ctx, e); return })
	return
}

func (s *Store) DeleteEntrypoint(ctx context.Context, id int64) error {
	return s.WithTx(ctx, func(t *Tx) error { return t.DeleteEntrypoint(ctx, id) })
}

func (s *Store) GetEntrypoint(ctx context.Context, id int64) (model.Entrypoint, error) {
	return (&Tx{q: s.db, cipher: s.cipher}).GetEntrypoint(ctx, id)
}

func (s *Store) ListEntrypoints(ctx context.Context) ([]model.Entrypoint, error) {
	return (&Tx{q: s.db, cipher: s.cipher}).ListEntrypoints(ctx)
}
