package store

import (
	"context"
	"database/sql"
	"io/fs"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/migrations"
)

type catchAllFields struct {
	mode, scheme, host string
	port               int
	skip               bool
}

func catchAllOf(e model.Entrypoint) catchAllFields {
	return catchAllFields{e.CatchAll, e.CatchAllScheme, e.CatchAllHost, e.CatchAllPort, e.CatchAllSkipTLSVerify}
}

var noCatchAll = catchAllFields{mode: model.CatchAllNone, scheme: "http"}

func TestMigration0016GivesEntrypointsNoCatchAll(t *testing.T) {
	ctx := context.Background()
	old := fstest.MapFS{}
	all, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range all {
		if name < "0016" {
			b, _ := fs.ReadFile(migrations.FS, name)
			old[name] = &fstest.MapFile{Data: b}
		}
	}
	if len(old) != 15 {
		t.Fatalf("expected migrations 0001 to 0015, got %d files", len(old))
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "m.db")+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(ctx, old); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO entrypoints (name, https_port) VALUES ('external', 8443)`); err != nil {
		t.Fatal(err)
	}

	if err := s.migrate(ctx, migrations.FS); err != nil {
		t.Fatalf("migration 0016: %v", err)
	}

	es, err := s.ListEntrypoints(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 2 {
		t.Fatalf("entrypoints after 0016: %+v", es)
	}
	for _, e := range es {
		if got := catchAllOf(e); got != noCatchAll {
			t.Errorf("entrypoint %q: %+v, want %+v", e.Name, got, noCatchAll)
		}
	}
}

func TestEntrypointCatchAllRoundTrip(t *testing.T) {
	s, ctx := open(t), context.Background()
	want := catchAllFields{model.CatchAllForward, "https", "nas.lan", 8443, true}
	created, err := s.CreateEntrypoint(ctx, model.Entrypoint{Name: "x", HTTPSPort: 8443,
		CatchAll: want.mode, CatchAllScheme: want.scheme, CatchAllHost: want.host,
		CatchAllPort: want.port, CatchAllSkipTLSVerify: want.skip})
	if err != nil {
		t.Fatal(err)
	}
	check := func(step string, e model.Entrypoint, want catchAllFields) {
		t.Helper()
		if got := catchAllOf(e); got != want {
			t.Errorf("%s: %+v, want %+v", step, got, want)
		}
		got, err := s.GetEntrypoint(ctx, e.ID)
		if err != nil || catchAllOf(got) != want {
			t.Errorf("%s, get: %+v, %v", step, catchAllOf(got), err)
		}
		es, err := s.ListEntrypoints(ctx)
		if err != nil || len(es) != 2 || catchAllOf(es[0]) != noCatchAll || catchAllOf(es[1]) != want {
			t.Errorf("%s, list: %+v, %v", step, es, err)
		}
	}
	check("create", created, want)

	e := created
	want = catchAllFields{model.CatchAllForward, "http", "192.168.1.20", 80, false}
	e.CatchAllScheme, e.CatchAllHost, e.CatchAllPort, e.CatchAllSkipTLSVerify = want.scheme, want.host, want.port, want.skip
	updated, err := s.UpdateEntrypoint(ctx, e)
	if err != nil {
		t.Fatal(err)
	}
	check("update", updated, want)

	e.CatchAll, e.CatchAllHost, e.CatchAllPort = model.CatchAllPage, "", 0
	updated, err = s.UpdateEntrypoint(ctx, e)
	if err != nil {
		t.Fatal(err)
	}
	check("page", updated, catchAllFields{mode: model.CatchAllPage, scheme: "http"})
}

// Callers that build an entrypoint without the catch-all fields get none.
func TestEntrypointZeroCatchAllIsStoredAsNone(t *testing.T) {
	s, ctx := open(t), context.Background()
	e, err := s.CreateEntrypoint(ctx, model.Entrypoint{Name: "x", HTTPSPort: 8443})
	if err != nil {
		t.Fatal(err)
	}
	if got := catchAllOf(e); got != noCatchAll {
		t.Errorf("create: %+v, want %+v", got, noCatchAll)
	}
	e, err = s.UpdateEntrypoint(ctx, model.Entrypoint{ID: e.ID, Name: "x", HTTPSPort: 8443})
	if err != nil {
		t.Fatal(err)
	}
	if got := catchAllOf(e); got != noCatchAll {
		t.Errorf("update: %+v, want %+v", got, noCatchAll)
	}
}
