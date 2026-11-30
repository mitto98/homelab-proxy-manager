package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

// User is a Panel user. PasswordHash never leaves the server: the API maps a
// User to its own type without it.
type User struct {
	ID           int64
	Username     string
	PasswordHash string
	Role         string
	CreatedAt    time.Time
}

func userColumns(alias string) string {
	return alias + `.id, ` + alias + `.username, ` + alias + `.password_hash, ` + alias + `.role, ` + alias + `.created_at`
}

type rowScanner interface{ Scan(dest ...any) error }

func scanUser(r rowScanner) (User, error) {
	var u User
	var created string
	if err := r.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &created); err != nil {
		return User{}, err
	}
	var err error
	u.CreatedAt, err = time.Parse(timeLayout, created)
	return u, err
}

// UserUpdate is a change to an existing user. The username is not editable.
type UserUpdate struct {
	// Role is the new role (admin or viewer).
	Role string
	// PasswordHash, when not empty, replaces the password hash and revokes the
	// user's sessions.
	PasswordHash string
	// KeepSession is the token hash of one session that survives a password
	// change: the caller's own, when they change their own password.
	KeepSession string
}

// CreateUser adds a user with the given role ("admin" or "viewer"; the database
// rejects anything else). It returns ErrConflict when the username is taken
// (compared ignoring case).
func (t *Tx) CreateUser(ctx context.Context, username, passwordHash, role string) (User, error) {
	res, err := t.q.ExecContext(ctx,
		`INSERT INTO users (username, password_hash, role) VALUES (?, ?, ?)`,
		username, passwordHash, role)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return User{}, ErrConflict
		}
		return User{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return User{}, err
	}
	return t.GetUser(ctx, id)
}

// GetUser returns one user, or ErrNotFound.
func (t *Tx) GetUser(ctx context.Context, id int64) (User, error) {
	u, err := scanUser(t.q.QueryRowContext(ctx,
		`SELECT `+userColumns("u")+` FROM users u WHERE u.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

// UserByUsername looks a user up by login name (case-insensitive).
func (t *Tx) UserByUsername(ctx context.Context, username string) (User, error) {
	u, err := scanUser(t.q.QueryRowContext(ctx,
		`SELECT `+userColumns("u")+` FROM users u WHERE u.username = ?`, username))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

// ListUsers returns every user, oldest first.
func (t *Tx) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := t.q.QueryContext(ctx, `SELECT `+userColumns("u")+` FROM users u ORDER BY u.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// CountAdmins returns how many users have the admin role.
func (t *Tx) CountAdmins(ctx context.Context) (int, error) {
	var n int
	err := t.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE role = 'admin'`).Scan(&n)
	return n, err
}

// UpdateUser changes a user's role and, if u.PasswordHash is set, their
// password, which also deletes their sessions (all but u.KeepSession). It
// returns ErrNotFound for an unknown user and ErrLastAdmin, changing nothing,
// when it would demote the only admin.
//
// The last-admin check and the write happen in one transaction on the store's
// single connection, so two concurrent demotions cannot both pass the check.
func (t *Tx) UpdateUser(ctx context.Context, id int64, u UserUpdate) (User, error) {
	cur, err := t.GetUser(ctx, id)
	if err != nil {
		return User{}, err
	}
	if cur.Role == model.RoleAdmin && u.Role != model.RoleAdmin {
		if err := t.requireOtherAdmin(ctx); err != nil {
			return User{}, err
		}
	}
	if _, err := t.q.ExecContext(ctx,
		`UPDATE users SET role = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = ?`,
		u.Role, id); err != nil {
		return User{}, err
	}
	if u.PasswordHash != "" {
		if err := t.SetPasswordHash(ctx, id, u.PasswordHash, u.KeepSession); err != nil {
			return User{}, err
		}
	}
	return t.GetUser(ctx, id)
}

// SetPasswordHash replaces a user's password hash and revokes their sessions
// except keepSession (a token hash; "" keeps none). A password change must end
// every session that might belong to whoever knew the old password.
func (t *Tx) SetPasswordHash(ctx context.Context, id int64, hash, keepSession string) error {
	res, err := t.q.ExecContext(ctx,
		`UPDATE users SET password_hash = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = ?`,
		hash, id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrNotFound
	}
	return t.DeleteSessionsForUser(ctx, id, keepSession)
}

// DeleteSessionsForUser deletes all of a user's sessions except the one with
// token hash keep ("" keeps none).
func (t *Tx) DeleteSessionsForUser(ctx context.Context, userID int64, keep string) error {
	_, err := t.q.ExecContext(ctx,
		`DELETE FROM sessions WHERE user_id = ? AND token_hash <> ?`, userID, keep)
	return err
}

// DeleteUser removes a user; the database deletes their sessions with them. It
// returns ErrNotFound for an unknown user and ErrLastAdmin, deleting nothing,
// for the only admin.
func (t *Tx) DeleteUser(ctx context.Context, id int64) error {
	cur, err := t.GetUser(ctx, id)
	if err != nil {
		return err
	}
	if cur.Role == model.RoleAdmin {
		if err := t.requireOtherAdmin(ctx); err != nil {
			return err
		}
	}
	_, err = t.q.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, id)
	return err
}

// requireOtherAdmin returns ErrLastAdmin unless at least two admins exist. It
// is called for a user who is an admin, so "two" means one other remains.
func (t *Tx) requireOtherAdmin(ctx context.Context) error {
	n, err := t.CountAdmins(ctx)
	if err != nil {
		return err
	}
	if n < 2 {
		return ErrLastAdmin
	}
	return nil
}

// The Store methods run in their own transaction (writes) or read directly.

func (s *Store) CreateUser(ctx context.Context, username, passwordHash, role string) (out User, err error) {
	err = s.WithTx(ctx, func(t *Tx) (e error) { out, e = t.CreateUser(ctx, username, passwordHash, role); return })
	return
}

func (s *Store) UpdateUser(ctx context.Context, id int64, u UserUpdate) (out User, err error) {
	err = s.WithTx(ctx, func(t *Tx) (e error) { out, e = t.UpdateUser(ctx, id, u); return })
	return
}

func (s *Store) DeleteUser(ctx context.Context, id int64) error {
	return s.WithTx(ctx, func(t *Tx) error { return t.DeleteUser(ctx, id) })
}

func (s *Store) DeleteSessionsForUser(ctx context.Context, userID int64, keep string) error {
	return s.WithTx(ctx, func(t *Tx) error { return t.DeleteSessionsForUser(ctx, userID, keep) })
}

func (s *Store) GetUser(ctx context.Context, id int64) (User, error) {
	return (&Tx{q: s.db, cipher: s.cipher}).GetUser(ctx, id)
}

func (s *Store) UserByUsername(ctx context.Context, username string) (User, error) {
	return (&Tx{q: s.db, cipher: s.cipher}).UserByUsername(ctx, username)
}

func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	return (&Tx{q: s.db, cipher: s.cipher}).ListUsers(ctx)
}

func (s *Store) CountAdmins(ctx context.Context) (int, error) {
	return (&Tx{q: s.db, cipher: s.cipher}).CountAdmins(ctx)
}
