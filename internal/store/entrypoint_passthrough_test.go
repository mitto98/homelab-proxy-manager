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

type passthroughFields struct {
	catchAllFields
	proxy bool
}

func passthroughOf(e model.Entrypoint) passthroughFields {
	return passthroughFields{catchAllOf(e), e.CatchAllProxyProtocol}
}

// Migration 0017 widens the CHECK on catch_all without rebuilding the table,
// which hosts refer to: rows, values and host links must survive it.
func TestMigration0017AllowsPassthrough(t *testing.T) {
	ctx := context.Background()
	old := fstest.MapFS{}
	all, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range all {
		if name < "0017" {
			b, _ := fs.ReadFile(migrations.FS, name)
			old[name] = &fstest.MapFile{Data: b}
		}
	}
	if len(old) != 16 {
		t.Fatalf("expected migrations 0001 to 0016, got %d files", len(old))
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
	// Id 1 is the default entrypoint of the older migrations.
	for _, q := range []string{
		`INSERT INTO entrypoints (id, name, https_port, catch_all, catch_all_scheme, catch_all_host, catch_all_port, catch_all_skip_tls_verify)
		 VALUES (2, 'external', 8443, 'forward', 'https', 'nas.lan', 9000, 1)`,
		`INSERT INTO hosts (id, kind, upstream_scheme, upstream_host, upstream_port) VALUES (1, 'proxy', 'http', 'nas', 80)`,
		`INSERT INTO host_entrypoints (host_id, entrypoint_id) VALUES (1, 2)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}

	if err := s.migrate(ctx, migrations.FS); err != nil {
		t.Fatalf("migration 0017: %v", err)
	}

	es, err := s.ListEntrypoints(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []passthroughFields{
		{catchAllFields: noCatchAll},
		{catchAllFields: catchAllFields{model.CatchAllForward, "https", "nas.lan", 9000, true}},
	}
	if len(es) != 2 || passthroughOf(es[0]) != want[0] || passthroughOf(es[1]) != want[1] {
		t.Errorf("entrypoints after 0017: %+v", es)
	}
	var links int
	if err := db.QueryRow(`SELECT COUNT(*) FROM host_entrypoints WHERE host_id = 1 AND entrypoint_id = 2`).Scan(&links); err != nil || links != 1 {
		t.Errorf("the host lost its entrypoint: %d, %v", links, err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&links); err != nil || links != 0 {
		t.Errorf("foreign key violations: %d, %v", links, err)
	}
	if _, err := db.Exec(`DELETE FROM entrypoints WHERE id = 2`); err == nil {
		t.Error("an entrypoint used by a host could be deleted")
	}

	if _, err := db.Exec(`UPDATE entrypoints SET catch_all = 'passthrough', catch_all_proxy_protocol = 1 WHERE id = 2`); err != nil {
		t.Errorf("passthrough is refused: %v", err)
	}
	for _, q := range []string{
		`UPDATE entrypoints SET catch_all = 'redirect' WHERE id = 2`,
		`UPDATE entrypoints SET catch_all_proxy_protocol = 2 WHERE id = 2`,
		`UPDATE entrypoints SET catch_all_proxy_protocol = NULL WHERE id = 2`,
	} {
		if _, err := db.Exec(q); err == nil {
			t.Errorf("accepted: %s", q)
		}
	}
}

func TestEntrypointPassthroughRoundTrip(t *testing.T) {
	s, ctx := open(t), context.Background()
	want := passthroughFields{catchAllFields{model.CatchAllPassthrough, "http", "nas.lan", 443, false}, true}
	e, err := s.CreateEntrypoint(ctx, model.Entrypoint{Name: "x", HTTPSPort: 8443, CatchAll: want.mode,
		CatchAllScheme: want.scheme, CatchAllHost: want.host, CatchAllPort: want.port, CatchAllProxyProtocol: true})
	if err != nil {
		t.Fatal(err)
	}
	check := func(step string, e model.Entrypoint, want passthroughFields) {
		t.Helper()
		if got := passthroughOf(e); got != want {
			t.Errorf("%s: %+v, want %+v", step, got, want)
		}
		got, err := s.GetEntrypoint(ctx, e.ID)
		if err != nil || passthroughOf(got) != want {
			t.Errorf("%s, get: %+v, %v", step, passthroughOf(got), err)
		}
		es, err := s.ListEntrypoints(ctx)
		if err != nil || len(es) != 2 || passthroughOf(es[1]) != want {
			t.Errorf("%s, list: %+v, %v", step, es, err)
		}
	}
	check("create", e, want)

	for _, proxy := range []bool{false, true} {
		e.CatchAllProxyProtocol, want.proxy = proxy, proxy
		if e, err = s.UpdateEntrypoint(ctx, e); err != nil {
			t.Fatal(err)
		}
		check("update", e, want)
	}
}
