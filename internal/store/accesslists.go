package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

// AccessListNameTakenError reports that another Access List has the name. It
// matches ErrConflict with errors.Is.
type AccessListNameTakenError struct{ Name string }

func (e *AccessListNameTakenError) Error() string {
	return fmt.Sprintf("an access list named %q already exists", e.Name)
}

func (e *AccessListNameTakenError) Is(target error) bool { return target == ErrConflict }

// AccessListInUseError reports that hosts still use a list, so it cannot be
// deleted. Domains lists the first domain of each such host. It matches
// ErrConflict with errors.Is.
type AccessListInUseError struct{ Domains []string }

func (e *AccessListInUseError) Error() string {
	return "the access list is used by hosts: " + strings.Join(e.Domains, ", ")
}

func (e *AccessListInUseError) Is(target error) bool { return target == ErrConflict }

// CreateAccessList stores a list with its users and rules (the users' hashes
// must be set) and returns it as stored. It returns a *AccessListNameTakenError
// if the name is taken (ignoring case).
func (t *Tx) CreateAccessList(ctx context.Context, l model.AccessList) (model.AccessList, error) {
	res, err := t.q.ExecContext(ctx, `INSERT INTO access_lists (name) VALUES (?)`, l.Name)
	if err != nil {
		return model.AccessList{}, accessListNameTaken(err, l.Name)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return model.AccessList{}, err
	}
	if err := t.insertAccessListMembers(ctx, id, l); err != nil {
		return model.AccessList{}, err
	}
	return t.GetAccessList(ctx, id)
}

// UpdateAccessList replaces a list's name, users and rules. A user whose hash
// is empty keeps the hash stored under the same username; if there is none the
// result is a *model.ValidationError on field users. It returns ErrNotFound if
// the list does not exist.
func (t *Tx) UpdateAccessList(ctx context.Context, l model.AccessList) (model.AccessList, error) {
	cur, err := t.GetAccessList(ctx, l.ID)
	if err != nil {
		return model.AccessList{}, err
	}
	hashes := make(map[string]string, len(cur.Users))
	for _, u := range cur.Users {
		hashes[u.Username] = u.PasswordHash
	}
	users := make([]model.AccessListUser, len(l.Users))
	for i, u := range l.Users {
		if u.PasswordHash == "" {
			u.PasswordHash = hashes[u.Username]
		}
		if u.PasswordHash == "" {
			return model.AccessList{}, &model.ValidationError{Field: "users",
				Message: fmt.Sprintf("a password is required for the new user %q", u.Username)}
		}
		users[i] = u
	}
	l.Users = users
	if _, err := t.q.ExecContext(ctx, `UPDATE access_lists SET name = ? WHERE id = ?`, l.Name, l.ID); err != nil {
		return model.AccessList{}, accessListNameTaken(err, l.Name)
	}
	for _, table := range []string{"access_list_users", "access_list_rules"} {
		if _, err := t.q.ExecContext(ctx, `DELETE FROM `+table+` WHERE access_list_id = ?`, l.ID); err != nil {
			return model.AccessList{}, err
		}
	}
	if err := t.insertAccessListMembers(ctx, l.ID, l); err != nil {
		return model.AccessList{}, err
	}
	return t.GetAccessList(ctx, l.ID)
}

func (t *Tx) insertAccessListMembers(ctx context.Context, id int64, l model.AccessList) error {
	for _, u := range l.Users {
		if _, err := t.q.ExecContext(ctx,
			`INSERT INTO access_list_users (access_list_id, username, password_hash) VALUES (?, ?, ?)`,
			id, u.Username, u.PasswordHash); err != nil {
			return err
		}
	}
	for _, r := range l.Rules {
		if _, err := t.q.ExecContext(ctx,
			`INSERT INTO access_list_rules (access_list_id, cidr) VALUES (?, ?)`, id, r); err != nil {
			return err
		}
	}
	return nil
}

// DeleteAccessList removes a list with its users and rules. It returns
// ErrNotFound if it does not exist and a *AccessListInUseError, deleting
// nothing, if any host uses it. The foreign key hosts.access_list_id has no
// ON DELETE action and backs the check up.
func (t *Tx) DeleteAccessList(ctx context.Context, id int64) error {
	if _, err := t.GetAccessList(ctx, id); err != nil {
		return err
	}
	domains, err := t.HostsUsingAccessList(ctx, id)
	if err != nil {
		return err
	}
	if len(domains) > 0 {
		return &AccessListInUseError{Domains: domains}
	}
	_, err = t.q.ExecContext(ctx, `DELETE FROM access_lists WHERE id = ?`, id)
	return err
}

// HostsUsingAccessList returns the first domain of every host that references
// the list, in host order.
func (t *Tx) HostsUsingAccessList(ctx context.Context, id int64) ([]string, error) {
	rows, err := t.q.QueryContext(ctx,
		`SELECT COALESCE((SELECT d.domain FROM host_domains d WHERE d.host_id = h.id ORDER BY d.id LIMIT 1), '')
		   FROM hosts h WHERE h.access_list_id = ? ORDER BY h.id`, id)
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

// GetAccessList returns one list, or ErrNotFound.
func (t *Tx) GetAccessList(ctx context.Context, id int64) (model.AccessList, error) {
	ls, err := t.listAccessLists(ctx, `WHERE l.id = ?`, id)
	if err != nil {
		return model.AccessList{}, err
	}
	if len(ls) == 0 {
		return model.AccessList{}, ErrNotFound
	}
	return ls[0], nil
}

// ListAccessLists returns every list, oldest first.
func (t *Tx) ListAccessLists(ctx context.Context) ([]model.AccessList, error) {
	return t.listAccessLists(ctx, ``)
}

// checkAccessList returns a *model.ValidationError on field accessListId when
// id names no list.
func (t *Tx) checkAccessList(ctx context.Context, id *int64) error {
	if id == nil {
		return nil
	}
	var n int
	if err := t.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM access_lists WHERE id = ?`, *id).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return &model.ValidationError{Field: "accessListId", Message: fmt.Sprintf("access list %d does not exist", *id)}
	}
	return nil
}

func (t *Tx) listAccessLists(ctx context.Context, where string, args ...any) ([]model.AccessList, error) {
	rows, err := t.q.QueryContext(ctx,
		`SELECT l.id, l.name, (SELECT COUNT(*) FROM hosts h WHERE h.access_list_id = l.id)
		   FROM access_lists l `+where+` ORDER BY l.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.AccessList{}
	byID := map[int64]int{}
	for rows.Next() {
		l := model.AccessList{Users: []model.AccessListUser{}, Rules: []string{}}
		if err := rows.Scan(&l.ID, &l.Name, &l.HostCount); err != nil {
			return nil, err
		}
		byID[l.ID] = len(out)
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()

	urows, err := t.q.QueryContext(ctx,
		`SELECT u.access_list_id, u.username, u.password_hash
		   FROM access_list_users u JOIN access_lists l ON l.id = u.access_list_id `+where+` ORDER BY u.id`, args...)
	if err != nil {
		return nil, err
	}
	defer urows.Close()
	for urows.Next() {
		var id int64
		var u model.AccessListUser
		if err := urows.Scan(&id, &u.Username, &u.PasswordHash); err != nil {
			return nil, err
		}
		out[byID[id]].Users = append(out[byID[id]].Users, u)
	}
	if err := urows.Err(); err != nil {
		return nil, err
	}
	urows.Close()

	rrows, err := t.q.QueryContext(ctx,
		`SELECT r.access_list_id, r.cidr
		   FROM access_list_rules r JOIN access_lists l ON l.id = r.access_list_id `+where+` ORDER BY r.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rrows.Close()
	for rrows.Next() {
		var id int64
		var cidr string
		if err := rrows.Scan(&id, &cidr); err != nil {
			return nil, err
		}
		out[byID[id]].Rules = append(out[byID[id]].Rules, cidr)
	}
	return out, rrows.Err()
}

func accessListNameTaken(err error, name string) error {
	if strings.Contains(err.Error(), "UNIQUE constraint failed: access_lists.name") {
		return &AccessListNameTakenError{Name: name}
	}
	return err
}

// The Store methods run in their own transaction.

func (s *Store) CreateAccessList(ctx context.Context, l model.AccessList) (out model.AccessList, err error) {
	err = s.WithTx(ctx, func(t *Tx) (e error) { out, e = t.CreateAccessList(ctx, l); return })
	return
}

func (s *Store) UpdateAccessList(ctx context.Context, l model.AccessList) (out model.AccessList, err error) {
	err = s.WithTx(ctx, func(t *Tx) (e error) { out, e = t.UpdateAccessList(ctx, l); return })
	return
}

func (s *Store) DeleteAccessList(ctx context.Context, id int64) error {
	return s.WithTx(ctx, func(t *Tx) error { return t.DeleteAccessList(ctx, id) })
}

func (s *Store) GetAccessList(ctx context.Context, id int64) (model.AccessList, error) {
	return (&Tx{q: s.db}).GetAccessList(ctx, id)
}

func (s *Store) ListAccessLists(ctx context.Context) ([]model.AccessList, error) {
	return (&Tx{q: s.db}).ListAccessLists(ctx)
}
