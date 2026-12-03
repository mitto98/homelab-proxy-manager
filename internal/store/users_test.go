package store

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// mustUser creates a user with a session and returns both.
func mustUser(t *testing.T, s *Store, name, role string) (User, string) {
	t.Helper()
	u, err := s.CreateUser(context.Background(), name, "hash-"+name, role)
	if err != nil {
		t.Fatal(err)
	}
	return u, mustSession(t, s, u, name+"-token")
}

func mustSession(t *testing.T, s *Store, u User, tokenHash string) string {
	t.Helper()
	if err := s.CreateSession(context.Background(), tokenHash, u.ID, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	return tokenHash
}

func hasSession(t *testing.T, s *Store, tokenHash string) bool {
	t.Helper()
	_, err := s.SessionUser(context.Background(), tokenHash, time.Now())
	if err != nil && !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	return err == nil
}

func TestUsersCaseInsensitiveUniqueness(t *testing.T) {
	s, ctx := open(t), context.Background()
	u, _ := mustUser(t, s, "Alice", "viewer")
	if u.CreatedAt.IsZero() {
		t.Error("CreatedAt not loaded")
	}
	for _, name := range []string{"alice", "ALICE", "aLiCe"} {
		if _, err := s.CreateUser(ctx, name, "h", "viewer"); !errors.Is(err, ErrConflict) {
			t.Errorf("%q: got %v, want ErrConflict", name, err)
		}
	}
	// Lookup is case-insensitive too, and keeps the stored spelling.
	got, err := s.UserByUsername(ctx, "aLICE")
	if err != nil || got.ID != u.ID || got.Username != "Alice" {
		t.Errorf("UserByUsername = %+v, %v", got, err)
	}
}

func TestListGetUsers(t *testing.T) {
	s, ctx := open(t), context.Background()
	if us, err := s.ListUsers(ctx); err != nil || us == nil || len(us) != 0 {
		t.Fatalf("empty list = %v, %v (want an empty non-nil slice)", us, err)
	}
	a, _ := mustUser(t, s, "a", "admin")
	b, _ := mustUser(t, s, "b", "viewer")
	us, err := s.ListUsers(ctx)
	if err != nil || len(us) != 2 || us[0].ID != a.ID || us[1].ID != b.ID {
		t.Fatalf("ListUsers = %+v, %v (want oldest first)", us, err)
	}
	if _, err := s.GetUser(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown id: %v", err)
	}
	if n, err := s.CountAdmins(ctx); err != nil || n != 1 {
		t.Errorf("CountAdmins = %d, %v", n, err)
	}
}

func TestUpdateUserRole(t *testing.T) {
	s, ctx := open(t), context.Background()
	mustUser(t, s, "root", "admin")
	v, _ := mustUser(t, s, "v", "viewer")
	got, err := s.UpdateUser(ctx, v.ID, UserUpdate{Role: "admin"})
	if err != nil || got.Role != "admin" || got.PasswordHash != "hash-v" {
		t.Fatalf("promote: %+v, %v", got, err)
	}
	// With two admins either may be demoted.
	if got, err = s.UpdateUser(ctx, v.ID, UserUpdate{Role: "viewer"}); err != nil || got.Role != "viewer" {
		t.Fatalf("demote: %+v, %v", got, err)
	}
	if _, err := s.UpdateUser(ctx, 999, UserUpdate{Role: "viewer"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown user: %v", err)
	}
	if _, err := s.UpdateUser(ctx, v.ID, UserUpdate{Role: "root"}); err == nil {
		t.Error("an unknown role must be rejected by the database")
	}
}

func TestLastAdminCannotBeDemotedOrDeleted(t *testing.T) {
	s, ctx := open(t), context.Background()
	root, tok := mustUser(t, s, "root", "admin")
	mustUser(t, s, "v", "viewer")

	if _, err := s.UpdateUser(ctx, root.ID, UserUpdate{Role: "viewer"}); !errors.Is(err, ErrLastAdmin) || !errors.Is(err, ErrConflict) {
		t.Errorf("demote last admin: %v", err)
	}
	if err := s.DeleteUser(ctx, root.ID); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("delete last admin: %v", err)
	}
	// Nothing changed, not even the session.
	got, _ := s.GetUser(ctx, root.ID)
	if got.Role != "admin" || !hasSession(t, s, tok) {
		t.Errorf("the refused change had effects: %+v", got)
	}
	// Staying an admin while changing the password is not a demotion.
	if _, err := s.UpdateUser(ctx, root.ID, UserUpdate{Role: "admin", PasswordHash: "new"}); err != nil {
		t.Errorf("update keeping the role: %v", err)
	}
	// A viewer can always be deleted.
	v, _ := s.UserByUsername(ctx, "v")
	if err := s.DeleteUser(ctx, v.ID); err != nil {
		t.Errorf("delete viewer: %v", err)
	}
}

func TestSecondAdminAllowsRemovingTheFirst(t *testing.T) {
	s, ctx := open(t), context.Background()
	a, _ := mustUser(t, s, "a", "admin")
	b, _ := mustUser(t, s, "b", "admin")
	if err := s.DeleteUser(ctx, a.ID); err != nil {
		t.Fatalf("delete one of two admins: %v", err)
	}
	if err := s.DeleteUser(ctx, b.ID); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("the remaining admin: %v", err)
	}
	if err := s.DeleteUser(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting twice: %v", err)
	}
}

// Two admins each demoted (or deleted) at the same moment: the check and the
// write share a transaction, so exactly one succeeds and one admin remains.
func TestLastAdminRuleHoldsUnderConcurrency(t *testing.T) {
	for name, act := range map[string]func(s *Store, id int64) error{
		"demote": func(s *Store, id int64) error {
			_, err := s.UpdateUser(context.Background(), id, UserUpdate{Role: "viewer"})
			return err
		},
		"delete": func(s *Store, id int64) error { return s.DeleteUser(context.Background(), id) },
	} {
		t.Run(name, func(t *testing.T) {
			for round := 0; round < 20; round++ {
				s := open(t)
				a, _ := mustUser(t, s, "a", "admin")
				b, _ := mustUser(t, s, "b", "admin")
				errs := make([]error, 2)
				var wg sync.WaitGroup
				start := make(chan struct{})
				for i, id := range []int64{a.ID, b.ID} {
					wg.Add(1)
					go func() {
						defer wg.Done()
						<-start
						errs[i] = act(s, id)
					}()
				}
				close(start)
				wg.Wait()
				ok := 0
				for _, err := range errs {
					switch {
					case err == nil:
						ok++
					case !errors.Is(err, ErrLastAdmin):
						t.Fatalf("round %d: unexpected error %v", round, err)
					}
				}
				if n, err := s.CountAdmins(context.Background()); err != nil || n != 1 || ok != 1 {
					t.Fatalf("round %d: %d admins left, %d succeeded (%v)", round, n, ok, err)
				}
			}
		})
	}
}

// The rule is also enforced for two changes inside one transaction.
func TestLastAdminRuleSeesEarlierChangesInTheTransaction(t *testing.T) {
	s, ctx := open(t), context.Background()
	a, _ := mustUser(t, s, "a", "admin")
	b, _ := mustUser(t, s, "b", "admin")
	err := s.WithTx(ctx, func(tx *Tx) error {
		if _, err := tx.UpdateUser(ctx, a.ID, UserUpdate{Role: "viewer"}); err != nil {
			return err
		}
		return tx.DeleteUser(ctx, b.ID)
	})
	if !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("got %v", err)
	}
	if n, _ := s.CountAdmins(ctx); n != 2 {
		t.Errorf("the transaction must roll back as a whole: %d admins", n)
	}
}

func TestDeleteUserRevokesSessions(t *testing.T) {
	s, ctx := open(t), context.Background()
	mustUser(t, s, "root", "admin")
	v, tok := mustUser(t, s, "v", "viewer")
	tok2 := mustSession(t, s, v, "v-second")
	other, otherTok := mustUser(t, s, "w", "viewer")
	_ = other
	if err := s.DeleteUser(ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	if hasSession(t, s, tok) || hasSession(t, s, tok2) {
		t.Error("a deleted user's sessions must be gone")
	}
	if !hasSession(t, s, otherTok) {
		t.Error("another user's session was removed")
	}
}

func TestPasswordChangeRevokesSessions(t *testing.T) {
	s, ctx := open(t), context.Background()
	mustUser(t, s, "root", "admin")
	v, tok1 := mustUser(t, s, "v", "viewer")
	tok2 := mustSession(t, s, v, "v-second")
	_, otherTok := mustUser(t, s, "w", "viewer")

	// An admin resetting the password: every session of the user ends.
	got, err := s.UpdateUser(ctx, v.ID, UserUpdate{Role: "viewer", PasswordHash: "new-hash"})
	if err != nil || got.PasswordHash != "new-hash" {
		t.Fatalf("update: %+v, %v", got, err)
	}
	if hasSession(t, s, tok1) || hasSession(t, s, tok2) {
		t.Error("sessions survived an admin password reset")
	}
	if !hasSession(t, s, otherTok) {
		t.Error("another user's session was removed")
	}

	// Self-service: the session making the change survives, the others end.
	cur := mustSession(t, s, v, "v-current")
	mustSession(t, s, v, "v-elsewhere")
	if _, err := s.UpdateUser(ctx, v.ID, UserUpdate{Role: "viewer", PasswordHash: "h3", KeepSession: cur}); err != nil {
		t.Fatal(err)
	}
	if !hasSession(t, s, cur) || hasSession(t, s, "v-elsewhere") {
		t.Error("KeepSession must survive and the others must not")
	}

	// A role change alone leaves sessions and hash alone.
	keep := mustSession(t, s, v, "v-role")
	got, err = s.UpdateUser(ctx, v.ID, UserUpdate{Role: "viewer"})
	if err != nil || got.PasswordHash != "h3" || !hasSession(t, s, keep) {
		t.Errorf("role-only update touched the password or sessions: %+v, %v", got, err)
	}
}

func TestSetPasswordHashUnknownUser(t *testing.T) {
	s, ctx := open(t), context.Background()
	err := s.WithTx(ctx, func(tx *Tx) error { return tx.SetPasswordHash(ctx, 42, "h", "") })
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("got %v", err)
	}
}
