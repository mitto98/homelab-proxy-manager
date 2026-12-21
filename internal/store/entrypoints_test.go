package store

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"path/filepath"
	"reflect"
	"testing"
	"testing/fstest"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/migrations"
)

// TestMigration0014MakesTheDefaultARow runs migrations up to 0013, fills it the
// way a running Panel would (custom default ports, an extra entrypoint named
// "default", hosts on the pair, on an extra only, and on both), then applies
// 0014. The pair must become a row with the old ports, and every host that was
// on it must be linked to that row, nothing else.
func TestMigration0014MakesTheDefaultARow(t *testing.T) {
	ctx := context.Background()
	old := fstest.MapFS{}
	all, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range all {
		if name < "0014" {
			b, _ := fs.ReadFile(migrations.FS, name)
			old[name] = &fstest.MapFile{Data: b}
		}
	}
	if len(old) != 13 {
		t.Fatalf("expected migrations 0001 to 0013, got %d files", len(old))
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
	for _, q := range []string{
		`UPDATE settings SET http_port = 8080, https_port = 8443 WHERE id = 1`,
		`INSERT INTO entrypoints (name, https_port) VALUES ('DEFAULT', 9443)`,                                                              // takes the name, ignoring case
		`INSERT INTO hosts (kind, upstream_scheme, upstream_host, upstream_port) VALUES ('proxy', 'http', 'a', 80)`,                        // 1: pair only
		`INSERT INTO hosts (kind, upstream_scheme, upstream_host, upstream_port, default_entrypoint) VALUES ('proxy', 'http', 'b', 80, 0)`, // 2: extra only
		`INSERT INTO hosts (kind, upstream_scheme, upstream_host, upstream_port) VALUES ('proxy', 'http', 'c', 80)`,                        // 3: both
		`INSERT INTO hosts (kind, upstream_scheme, upstream_host, upstream_port, default_entrypoint) VALUES ('proxy', 'http', 'd', 80, 0)`, // 4: flag off, no extra: on the pair
		`INSERT INTO host_entrypoints (host_id, entrypoint_id) VALUES (2, 1), (3, 1)`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}

	if err := s.migrate(ctx, migrations.FS); err != nil {
		t.Fatalf("migration 0014: %v", err)
	}

	es, err := s.ListEntrypoints(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 2 {
		t.Fatalf("entrypoints after 0014: %+v", es)
	}
	d := es[1]
	if d.Name != "default-8080-8443" || d.BindIP != "" || d.HTTPPort == nil || *d.HTTPPort != 8080 ||
		d.HTTPSPort != 8443 || d.PublicHTTPSPort != 0 {
		t.Errorf("the default row: %+v", d)
	}
	hosts, err := s.ListHosts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := map[int64][]int64{1: {d.ID}, 2: {1}, 3: {1, d.ID}, 4: {d.ID}}
	for _, h := range hosts {
		if !reflect.DeepEqual(h.EntrypointIDs, want[h.ID]) {
			t.Errorf("host %d entrypoints %v, want %v", h.ID, h.EntrypointIDs, want[h.ID])
		}
	}
	if _, err := db.ExecContext(ctx, `SELECT default_entrypoint FROM hosts`); err == nil {
		t.Error("hosts.default_entrypoint is still there")
	}
	if _, err := db.ExecContext(ctx, `SELECT http_port FROM settings`); err == nil {
		t.Error("settings.http_port is still there")
	}
}

// A new database starts with one entrypoint, "default", on 80 and 443: it is in
// the table, not assumed.
func TestFreshDatabaseHasTheDefaultEntrypoint(t *testing.T) {
	s, ctx := open(t), context.Background()
	es, err := s.ListEntrypoints(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 1 || es[0].ID != 1 || es[0].Name != "default" || es[0].BindIP != "" ||
		es[0].HTTPPort == nil || *es[0].HTTPPort != 80 || es[0].HTTPSPort != 443 || es[0].PublicHTTPSPort != 0 {
		t.Errorf("entrypoints of a new database: %+v", es)
	}
}

func TestDefaultEntrypointCanBeDeletedOnceUnused(t *testing.T) {
	s, ctx := open(t), context.Background()
	h, err := s.CreateHost(ctx, host("app.example.com"))
	if err != nil {
		t.Fatal(err)
	}
	var inUse *EntrypointInUseError
	if err := s.DeleteEntrypoint(ctx, 1); !errors.As(err, &inUse) || !reflect.DeepEqual(inUse.Domains, []string{"app.example.com"}) {
		t.Fatalf("deleting the default entrypoint a host uses: %v", err)
	}
	r, err := s.CreateHost(ctx, redirectHost("https://new.example.com", "old.example.com"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteHost(ctx, h.ID); err != nil {
		t.Fatal(err)
	}
	// A Redirection Host counts too.
	if err := s.DeleteEntrypoint(ctx, 1); !errors.As(err, &inUse) || !reflect.DeepEqual(inUse.Domains, []string{"old.example.com"}) {
		t.Fatalf("deleting the default entrypoint a Redirection Host uses: %v", err)
	}
	if err := s.DeleteHost(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteEntrypoint(ctx, 1); err != nil {
		t.Fatalf("deleting the unused default entrypoint: %v", err)
	}
	if es, _ := s.ListEntrypoints(ctx); len(es) != 0 {
		t.Errorf("entrypoints left: %+v", es)
	}
	// With the table empty nothing is assumed: a host must name one.
	var ve *model.ValidationError
	h2 := host("b.example.com")
	h2.EntrypointIDs = []int64{1}
	if _, err := s.CreateHost(ctx, h2); !errors.As(err, &ve) || ve.Field != "entrypointIds" {
		t.Errorf("a host on a deleted entrypoint: %v", err)
	}
	// 80 and 443 are free again for a new entrypoint.
	port := 80
	if _, err := s.CreateEntrypoint(ctx, model.Entrypoint{Name: "edge", HTTPPort: &port, HTTPSPort: 443}); err != nil {
		t.Errorf("an entrypoint on the freed ports: %v", err)
	}
}

func TestEntrypointPortsClashWithTheDefaultRow(t *testing.T) {
	s, ctx := open(t), context.Background()
	var ve *model.ValidationError
	if _, err := s.CreateEntrypoint(ctx, model.Entrypoint{Name: "x", HTTPSPort: 443}); !errors.As(err, &ve) || ve.Field != "httpsPort" {
		t.Errorf("443 again: %v", err)
	}
	// A router forwards internet 443 to 8443: a second HTTPS listener whose
	// redirects send visitors to 443.
	ep, err := s.CreateEntrypoint(ctx, model.Entrypoint{Name: "external", HTTPSPort: 8443, PublicHTTPSPort: 443})
	if err != nil || ep.PublicHTTPSPort != 443 {
		t.Errorf("an external entrypoint on 8443: %+v, %v", ep, err)
	}
}

// The http challenge needs an entrypoint with an HTTP port: removing the last
// one is refused while such a resolver exists, and such a resolver is refused
// while there is none.
func TestHTTPChallengeNeedsAnHTTPEntrypoint(t *testing.T) {
	s, ctx := open(t), context.Background()
	r, err := s.CreateResolver(ctx, resolver("le"))
	if err != nil || r.Challenge != model.ChallengeHTTP {
		t.Fatalf("CreateResolver: %+v, %v", r, err)
	}
	var challenge *HTTPChallengeListenerError
	if err := s.DeleteEntrypoint(ctx, 1); !errors.As(err, &challenge) || !errors.Is(err, ErrConflict) ||
		!reflect.DeepEqual(challenge.Resolvers, []string{"le"}) {
		t.Fatalf("deleting the only HTTP entrypoint: %v", err)
	}
	if es, _ := s.ListEntrypoints(ctx); len(es) != 1 {
		t.Fatalf("the refused delete removed it: %+v", es)
	}
	var ve *model.ValidationError
	if _, err := s.UpdateEntrypoint(ctx, model.Entrypoint{ID: 1, Name: "default", HTTPSPort: 443}); !errors.As(err, &ve) || ve.Field != "httpPort" {
		t.Errorf("dropping the only HTTP port: %v", err)
	}
	// Another HTTP entrypoint lets the default go.
	port := 8080
	if _, err := s.CreateEntrypoint(ctx, model.Entrypoint{Name: "lan", HTTPPort: &port, HTTPSPort: 8443}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteEntrypoint(ctx, 1); err != nil {
		t.Errorf("deleting the default with another HTTP entrypoint left: %v", err)
	}

	// No HTTP entrypoint: an http resolver is refused, others are not.
	s2 := open(t)
	if err := s2.DeleteEntrypoint(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := s2.CreateResolver(ctx, resolver("le")); !errors.As(err, &ve) || ve.Field != "challenge" {
		t.Errorf("an http resolver with no HTTP entrypoint: %v", err)
	}
	tls := resolver("alpn")
	tls.Challenge = model.ChallengeTLS
	if _, err := s2.CreateResolver(ctx, tls); err != nil {
		t.Errorf("a tls resolver with no HTTP entrypoint: %v", err)
	}
}
