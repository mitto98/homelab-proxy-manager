package apply

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
)

// Access Lists are dynamic config: changing one rewrites panel.yml for the hosts
// that use it and never restarts Traefik.
func TestAccessListChangesRewriteDynamicOnly(t *testing.T) {
	e, ctx := setup(t), context.Background()
	var l model.AccessList
	if _, err := e.a.Apply(ctx, func(tx *store.Tx) (err error) {
		l, err = tx.CreateAccessList(ctx, model.AccessList{Name: "lan", Rules: []string{"10.0.0.0/8"}})
		if err != nil {
			return err
		}
		h := newHost("a.example.com")
		h.AccessListID = &l.ID
		_, err = tx.CreateHost(ctx, h)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	base := e.ctrl.count()
	if dyn := e.read(t, e.dynamicPath()); !strings.Contains(dyn, "access-list-1-ip") || !strings.Contains(dyn, "10.0.0.0/8") {
		t.Fatalf("the host is not restricted:\n%s", dyn)
	}

	res, err := e.a.Apply(ctx, func(tx *store.Tx) error {
		l.Rules = []string{"172.16.0.0/12"}
		_, err := tx.UpdateAccessList(ctx, l)
		return err
	})
	if err != nil || !res.DynamicChanged || res.Restarted || e.ctrl.count() != base {
		t.Fatalf("update: result %+v, err %v, restarts %d (want %d)", res, err, e.ctrl.count(), base)
	}
	if dyn := e.read(t, e.dynamicPath()); !strings.Contains(dyn, "172.16.0.0/12") || strings.Contains(dyn, "10.0.0.0/8") {
		t.Errorf("the new rule is not rendered:\n%s", dyn)
	}

	// Emptying the list removes every middleware: no restriction is active.
	if _, err := e.a.Apply(ctx, func(tx *store.Tx) error {
		l.Rules = nil
		_, err := tx.UpdateAccessList(ctx, l)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if dyn := e.read(t, e.dynamicPath()); strings.Contains(dyn, "access-list") {
		t.Errorf("an empty list must render nothing:\n%s", dyn)
	}
}

// Even if a username with "{{" got past the model, the pipeline refuses to
// write it and rolls the change back.
func TestTemplateSyntaxInUsernameIsRefused(t *testing.T) {
	e, ctx := setup(t), context.Background()
	_, err := e.a.Apply(ctx, func(tx *store.Tx) error {
		l, err := tx.CreateAccessList(ctx, model.AccessList{Name: "x",
			Users: []model.AccessListUser{{Username: `{{ env "HOME" }}`, PasswordHash: "h"}}})
		if err != nil {
			return err
		}
		h := newHost("a.example.com")
		h.AccessListID = &l.ID
		_, err = tx.CreateHost(ctx, h)
		return err
	})
	var bad *InvalidConfigError
	if !errors.As(err, &bad) {
		t.Fatalf("got %v, want an InvalidConfigError", err)
	}
	if lists, _ := e.st.ListAccessLists(ctx); len(lists) != 0 {
		t.Errorf("the change was not rolled back: %+v", lists)
	}
}
