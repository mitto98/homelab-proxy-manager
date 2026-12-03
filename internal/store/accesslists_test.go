package store

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

func list(name string) model.AccessList {
	return model.AccessList{Name: name,
		Users: []model.AccessListUser{{Username: "alice", PasswordHash: "h-alice"}, {Username: "bob", PasswordHash: "h-bob"}},
		Rules: []string{"192.168.0.0/16", "10.0.0.1/32"}}
}

func TestAccessListRoundTrip(t *testing.T) {
	s, ctx := open(t), context.Background()
	if ls, err := s.ListAccessLists(ctx); err != nil || ls == nil || len(ls) != 0 {
		t.Fatalf("empty store: %#v, %v (want an empty, non-nil list)", ls, err)
	}
	got, err := s.CreateAccessList(ctx, list("lan"))
	if err != nil {
		t.Fatal(err)
	}
	want := list("lan")
	want.ID = got.ID
	if got.ID == 0 || !reflect.DeepEqual(got, want) {
		t.Fatalf("stored list differs:\n got  %+v\n want %+v", got, want)
	}

	// An empty list has non-nil slices, so the API renders [] and not null.
	empty, err := s.CreateAccessList(ctx, model.AccessList{Name: "open"})
	if err != nil || empty.Users == nil || empty.Rules == nil {
		t.Fatalf("empty list: %+v, %v", empty, err)
	}

	// Update: keep alice's hash (empty hash), change bob's, add carol, new rules.
	upd := model.AccessList{ID: got.ID, Name: "lan2",
		Users: []model.AccessListUser{{Username: "alice"}, {Username: "bob", PasswordHash: "h-bob2"}, {Username: "carol", PasswordHash: "h-carol"}},
		Rules: []string{"172.16.0.0/12"}}
	out, err := s.UpdateAccessList(ctx, upd)
	if err != nil {
		t.Fatal(err)
	}
	wantUsers := []model.AccessListUser{{Username: "alice", PasswordHash: "h-alice"}, {Username: "bob", PasswordHash: "h-bob2"}, {Username: "carol", PasswordHash: "h-carol"}}
	if out.Name != "lan2" || !reflect.DeepEqual(out.Users, wantUsers) || !reflect.DeepEqual(out.Rules, []string{"172.16.0.0/12"}) {
		t.Errorf("update not stored: %+v", out)
	}

	// A new user without a password is a validation error and changes nothing.
	bad := upd
	bad.Users = []model.AccessListUser{{Username: "dave"}}
	var ve *model.ValidationError
	if _, err := s.UpdateAccessList(ctx, bad); !errors.As(err, &ve) || ve.Field != "users" {
		t.Errorf("new user without password: %v, want a users ValidationError", err)
	}
	if again, _ := s.GetAccessList(ctx, got.ID); len(again.Users) != 3 {
		t.Errorf("a failed update must change nothing for a stand-alone call: %+v", again)
	}

	if _, err := s.UpdateAccessList(ctx, model.AccessList{ID: 999, Name: "x"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("update of a missing list: %v, want ErrNotFound", err)
	}
	if _, err := s.GetAccessList(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Errorf("get of a missing list: %v, want ErrNotFound", err)
	}
	if err := s.DeleteAccessList(ctx, got.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteAccessList(ctx, got.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete: %v, want ErrNotFound", err)
	}
	// Users and rules went with the list.
	var n int
	if err := s.db.QueryRow(`SELECT (SELECT COUNT(*) FROM access_list_users) + (SELECT COUNT(*) FROM access_list_rules)`).Scan(&n); err != nil || n != 0 {
		t.Errorf("orphans after delete: %d, %v", n, err)
	}
}

func TestAccessListNameUniqueIgnoringCase(t *testing.T) {
	s, ctx := open(t), context.Background()
	a, err := s.CreateAccessList(ctx, model.AccessList{Name: "LAN"})
	if err != nil {
		t.Fatal(err)
	}
	var taken *AccessListNameTakenError
	if _, err := s.CreateAccessList(ctx, model.AccessList{Name: "lan"}); !errors.As(err, &taken) || !errors.Is(err, ErrConflict) {
		t.Errorf("create duplicate: %v", err)
	}
	b, _ := s.CreateAccessList(ctx, model.AccessList{Name: "other"})
	if _, err := s.UpdateAccessList(ctx, model.AccessList{ID: b.ID, Name: "Lan"}); !errors.As(err, &taken) {
		t.Errorf("rename to a taken name: %v", err)
	}
	if _, err := s.UpdateAccessList(ctx, model.AccessList{ID: a.ID, Name: "lan"}); err != nil {
		t.Errorf("renaming to its own name in other case: %v", err)
	}
}

func TestHostAccessListReferenceAndDeleteInUse(t *testing.T) {
	s, ctx := open(t), context.Background()
	l, _ := s.CreateAccessList(ctx, list("lan"))

	h := host("a.example.com", "www.a.example.com")
	h.AccessListID = &l.ID
	created, err := s.CreateHost(ctx, h)
	if err != nil || created.AccessListID == nil || *created.AccessListID != l.ID {
		t.Fatalf("create: %+v, %v", created, err)
	}
	if got, _ := s.GetAccessList(ctx, l.ID); got.HostCount != 1 {
		t.Errorf("HostCount = %d, want 1", got.HostCount)
	}

	var inUse *AccessListInUseError
	err = s.DeleteAccessList(ctx, l.ID)
	if !errors.As(err, &inUse) || !errors.Is(err, ErrConflict) || !reflect.DeepEqual(inUse.Domains, []string{"a.example.com"}) {
		t.Fatalf("delete of a used list: %v", err)
	}
	if !strings.Contains(err.Error(), "a.example.com") {
		t.Errorf("message does not name the host: %v", err)
	}
	// The foreign key backs the check up when a caller skips it.
	if _, err := s.db.Exec(`DELETE FROM access_lists WHERE id = ?`, l.ID); err == nil {
		t.Error("the database let a used list be deleted")
	}

	// A host may point at no list again; then the list can go.
	created.AccessListID = nil
	if _, err := s.UpdateHost(ctx, created); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteAccessList(ctx, l.ID); err != nil {
		t.Errorf("delete after release: %v", err)
	}

	missing := int64(999)
	h2 := host("b.example.com")
	h2.AccessListID = &missing
	var ve *model.ValidationError
	if _, err := s.CreateHost(ctx, h2); !errors.As(err, &ve) || ve.Field != "accessListId" {
		t.Errorf("host with a missing list: %v, want an accessListId ValidationError", err)
	}
}
