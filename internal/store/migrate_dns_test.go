package store

import (
	"context"
	"database/sql"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/mitto98/homelab-proxy-manager/migrations"
)

// TestMigration0009KeepsResolverData runs migrations up to 0008, fills the
// tables 0009 rebuilds and the ones that point at them, then applies 0009. The
// rebuild must keep every row, every reference (hosts and the default
// resolver; the latter has ON DELETE SET NULL, which DROP TABLE would trigger),
// the id counter, and must now accept the dns challenge.
func TestMigration0009KeepsResolverData(t *testing.T) {
	ctx := context.Background()
	old := fstest.MapFS{}
	all, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range all {
		if name < "0009" {
			b, _ := fs.ReadFile(migrations.FS, name)
			old[name] = &fstest.MapFile{Data: b}
		}
	}
	if len(old) != 8 {
		t.Fatalf("expected migrations 0001 to 0008, got %d files", len(old))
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
		`INSERT INTO acme_resolvers (name, email, challenge) VALUES ('one', 'a@example.com', 'http')`,
		`INSERT INTO acme_resolvers (name, email, challenge, use_staging) VALUES ('two', 'b@example.com', 'tls', 1)`,
		`INSERT INTO acme_resolvers (name, email, challenge) VALUES ('three', 'c@example.com', 'http')`,
		`DELETE FROM acme_resolvers WHERE id = 3`, // the counter must stay at 3
		`INSERT INTO hosts (kind, upstream_scheme, upstream_host, upstream_port, acme_resolver_id) VALUES ('proxy', 'http', 'nas', 80, 2)`,
		`UPDATE settings SET default_resolver_id = 1 WHERE id = 1`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}

	if err := s.migrate(ctx, migrations.FS); err != nil {
		t.Fatalf("migration 0009: %v", err)
	}

	var n int
	var staging bool
	if err := db.QueryRow(`SELECT COUNT(*), MAX(use_staging) FROM acme_resolvers`).Scan(&n, &staging); err != nil || n != 2 || !staging {
		t.Errorf("resolvers after the rebuild: n=%d staging=%v err=%v", n, staging, err)
	}
	var host, def int64
	if err := db.QueryRow(`SELECT acme_resolver_id FROM hosts`).Scan(&host); err != nil || host != 2 {
		t.Errorf("the host lost its resolver: %d, %v", host, err)
	}
	if err := db.QueryRow(`SELECT default_resolver_id FROM settings WHERE id = 1`).Scan(&def); err != nil || def != 1 {
		t.Errorf("the default resolver was cleared: %d, %v", def, err)
	}
	if _, err := db.Exec(`INSERT INTO acme_resolvers (name, email, challenge) VALUES ('dns', 'd@example.com', 'dns')`); err != nil {
		t.Errorf("the dns challenge is refused: %v", err)
	}
	var id int64
	if err := db.QueryRow(`SELECT id FROM acme_resolvers WHERE name = 'dns'`).Scan(&id); err != nil || id != 4 {
		t.Errorf("the id counter went backwards: new id %d, %v", id, err)
	}
	if _, err := db.Exec(`INSERT INTO acme_resolvers (name, email, challenge) VALUES ('bad', 'd@example.com', 'smtp')`); err == nil {
		t.Error("an unknown challenge is accepted")
	}
	// The foreign keys still hold: a used resolver cannot be deleted.
	if _, err := db.Exec(`DELETE FROM acme_resolvers WHERE id = 2`); err == nil {
		t.Error("a resolver used by a host could be deleted")
	}
	var bad int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&bad); err != nil || bad != 0 {
		t.Errorf("foreign key violations after the rebuild: %d, %v", bad, err)
	}
}
