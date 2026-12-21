package apply

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
)

func (e *env) applyResolver(t *testing.T, change func(tx *store.Tx) error) Result {
	t.Helper()
	res, err := e.a.Apply(context.Background(), change)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func newResolver(name string) model.Resolver {
	return model.Resolver{Name: name, Email: "admin@example.com", Challenge: model.ChallengeHTTP}
}

// A resolver is static config, so changing resolvers restarts Traefik, and a
// host change does not.
func TestResolverChangesRestartTraefik(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	// The first write creates the static file, which counts as changed.
	e.create(t, "a.example.com")
	base := e.ctrl.count()

	var r model.Resolver
	res := e.applyResolver(t, func(tx *store.Tx) (err error) {
		r, err = tx.CreateResolver(ctx, newResolver("prod"))
		return err
	})
	if !res.Restarted || !res.StaticChanged || e.ctrl.count() != base+1 {
		t.Fatalf("creating a resolver: result %+v, restarts %d, want one more than %d", res, e.ctrl.count(), base)
	}
	static := e.read(t, e.staticPath())
	acme := filepath.Join(e.data, ACMEFile)
	for _, want := range []string{"certificatesResolvers:", "resolver-1:", "email: admin@example.com", "storage: " + acme, "entryPoint: ep-1-web"} {
		if !strings.Contains(static, want) {
			t.Errorf("traefik.yml lacks %q:\n%s", want, static)
		}
	}

	// A host change touches only the dynamic file.
	base = e.ctrl.count()
	e.create(t, "b.example.com")
	if e.ctrl.count() != base {
		t.Errorf("a host change restarted Traefik (%d -> %d)", base, e.ctrl.count())
	}

	// Renaming a resolver changes nothing Traefik sees (it is addressed by id).
	r.Name = "renamed"
	res = e.applyResolver(t, func(tx *store.Tx) error { _, err := tx.UpdateResolver(ctx, r); return err })
	if res.Restarted || e.ctrl.count() != base {
		t.Errorf("a rename restarted Traefik: result %+v", res)
	}

	// Changing the challenge, the staging flag or the email does.
	for name, mutate := range map[string]func(*model.Resolver){
		"challenge": func(r *model.Resolver) { r.Challenge = model.ChallengeTLS },
		"staging":   func(r *model.Resolver) { r.UseStaging = true },
		"email":     func(r *model.Resolver) { r.Email = "other@example.com" },
	} {
		before := e.ctrl.count()
		mutate(&r)
		res = e.applyResolver(t, func(tx *store.Tx) error { _, err := tx.UpdateResolver(ctx, r); return err })
		if !res.Restarted || e.ctrl.count() != before+1 {
			t.Errorf("changing the %s: result %+v, restarts %d -> %d", name, res, before, e.ctrl.count())
		}
	}

	// Deleting the last resolver removes the section, which is a change too.
	before := e.ctrl.count()
	res = e.applyResolver(t, func(tx *store.Tx) error { return tx.DeleteResolver(ctx, r.ID) })
	if !res.Restarted || e.ctrl.count() != before+1 {
		t.Errorf("deleting the resolver: result %+v", res)
	}
	if strings.Contains(e.read(t, e.staticPath()), "certificatesResolvers") {
		t.Error("traefik.yml still has certificatesResolvers after the last resolver was deleted")
	}
}

// The default email and default resolver are Panel conveniences: they must not
// restart Traefik.
func TestACMEDefaultsDoNotRestartTraefik(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	var r model.Resolver
	e.applyResolver(t, func(tx *store.Tx) (err error) {
		r, err = tx.CreateResolver(ctx, newResolver("prod"))
		return err
	})
	before := e.ctrl.count()
	res := e.applyResolver(t, func(tx *store.Tx) error {
		s, err := tx.GetSettings(ctx)
		if err != nil {
			return err
		}
		s.DefaultACMEEmail, s.DefaultResolverID = "me@example.com", &r.ID
		return tx.UpdateSettings(ctx, s)
	})
	if res.Restarted || e.ctrl.count() != before {
		t.Errorf("changing the ACME defaults restarted Traefik: %+v", res)
	}
}

// A resolver that cannot be rendered must not be stored.
func TestInvalidResolverIsRolledBack(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.create(t, "a.example.com")
	before := e.read(t, e.staticPath())
	// Bypass model validation to prove the pipeline's own check is the backstop:
	// SQLite's CHECK rejects an empty email too, so the error may come from either.
	_, err := e.a.Apply(ctx, func(tx *store.Tx) error {
		_, err := tx.CreateResolver(ctx, model.Resolver{Name: "bad", Email: "", Challenge: model.ChallengeHTTP})
		return err
	})
	if err == nil {
		t.Fatal("a resolver without an email was stored")
	}
	if rs, _ := e.st.ListResolvers(ctx); len(rs) != 0 {
		t.Errorf("rolled-back resolver is in the database: %+v", rs)
	}
	if e.read(t, e.staticPath()) != before {
		t.Error("traefik.yml changed although the apply failed")
	}
}
