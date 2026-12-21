package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/apply"
	"github.com/mitto98/homelab-proxy-manager/internal/lock"
	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/secrets"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
	"github.com/mitto98/homelab-proxy-manager/internal/traefik"
)

var ctx = context.Background()

// newDataDir builds a data directory the way the Panel does: a migrated
// database, a key file, optionally acme.json. It returns the open store too.
func newDataDir(t *testing.T, acme bool) (string, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	key := bytes.Repeat([]byte{7}, secrets.KeySize)
	if err := os.WriteFile(filepath.Join(dir, KeyName), key, 0o600); err != nil {
		t.Fatal(err)
	}
	if acme {
		if err := os.WriteFile(filepath.Join(dir, ACMEName), []byte(`{"le":{}}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	st, err := store.Open(ctx, filepath.Join(dir, DBName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return dir, st
}

func mustCreate(t *testing.T, dir string) string {
	t.Helper()
	dest := filepath.Join(t.TempDir(), "b.tar.gz")
	if _, err := Create(ctx, dir, dest, Options{}); err != nil {
		t.Fatal(err)
	}
	return dest
}

type tarEntry struct {
	name     string
	body     []byte
	typeflag byte
	link     string
	mode     int64
}

// writeArchive builds an archive by hand, for the refusal tests.
func writeArchive(t *testing.T, entries []tarEntry) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "x.tar.gz")
	f, _ := os.Create(path)
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		tf := e.typeflag
		if tf == 0 {
			tf = tar.TypeReg
		}
		mode := e.mode
		if mode == 0 {
			mode = 0o600
		}
		h := &tar.Header{Name: e.name, Typeflag: tf, Mode: mode, Size: int64(len(e.body)), Linkname: e.link}
		if tf != tar.TypeReg {
			h.Size = 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		tw.Write(e.body)
	}
	tw.Close()
	gz.Close()
	f.Close()
	return path
}

// readArchive returns the entries of a good backup.
func readArchive(t *testing.T, path string) []tarEntry {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	var out []tarEntry
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(tr)
		out = append(out, tarEntry{name: h.Name, body: b, mode: h.Mode})
	}
}

func entry(es []tarEntry, name string) *tarEntry {
	for i := range es {
		if es[i].name == name {
			return &es[i]
		}
	}
	return nil
}

func sum(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// goodEntries is a valid archive in memory, to be corrupted one way at a time.
func goodEntries(t *testing.T) []tarEntry {
	t.Helper()
	dir, st := newDataDir(t, true)
	st.Close()
	return readArchive(t, mustCreate(t, dir))
}

func withManifest(t *testing.T, es []tarEntry, edit func(*Manifest)) []tarEntry {
	t.Helper()
	out := append([]tarEntry{}, es...)
	for i := range out {
		if out[i].name == ManifestName {
			var m Manifest
			if err := json.Unmarshal(out[i].body, &m); err != nil {
				t.Fatal(err)
			}
			edit(&m)
			out[i].body, _ = json.Marshal(m)
		}
	}
	return out
}

func TestCreateArchiveContents(t *testing.T) {
	dir, st := newDataDir(t, true)
	if _, err := st.CreateUser(ctx, "alice", "hash", "admin"); err != nil {
		t.Fatal(err)
	}
	// Files that are regenerated must not travel.
	os.WriteFile(filepath.Join(dir, "traefik.yml"), []byte("x"), 0o644)
	os.Mkdir(filepath.Join(dir, "dynamic"), 0o755)
	dest := mustCreate(t, dir)

	fi, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("archive mode = %v, want 0600", fi.Mode().Perm())
	}
	es := readArchive(t, dest)
	var names []string
	for _, e := range es {
		names = append(names, e.name)
	}
	if strings.Join(names, ",") != "manifest.json,panel.db,secret.key,acme.json" {
		t.Fatalf("entries = %v", names)
	}
	if entry(es, KeyName).mode != 0o600 || entry(es, ACMEName).mode != 0o600 {
		t.Error("secret.key and acme.json must keep mode 0600")
	}
	var m Manifest
	if err := json.Unmarshal(entry(es, ManifestName).body, &m); err != nil {
		t.Fatal(err)
	}
	if m.Format != FormatVersion || m.PanelVersion == "" || m.CreatedAt == "" || m.SchemaVersion != SupportedSchema() {
		t.Errorf("manifest = %+v", m)
	}
	if len(m.Files) != 3 {
		t.Fatalf("manifest files = %+v", m.Files)
	}
	for _, f := range m.Files {
		e := entry(es, f.Name)
		if f.Size != int64(len(e.body)) || f.SHA256 != sum(e.body) {
			t.Errorf("manifest entry for %s does not match the archive", f.Name)
		}
	}
}

func TestCreateWithoutACMEOmitsIt(t *testing.T) {
	dir, _ := newDataDir(t, false)
	if entry(readArchive(t, mustCreate(t, dir)), ACMEName) != nil {
		t.Error("acme.json archived although it does not exist")
	}
}

func TestCreateNoDatabase(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(t.TempDir(), "b.tar.gz")
	_, err := Create(ctx, dir, dest, Options{})
	if err == nil || !strings.Contains(err.Error(), "no database") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, DBName)); err == nil {
		t.Error("backup created a database")
	}
}

func TestCreateRefusesOverwriteWithoutForce(t *testing.T) {
	dir, _ := newDataDir(t, false)
	dest := filepath.Join(t.TempDir(), "b.tar.gz")
	os.WriteFile(dest, []byte("precious"), 0o644)
	if _, err := Create(ctx, dir, dest, Options{}); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("err = %v", err)
	}
	if b, _ := os.ReadFile(dest); string(b) != "precious" {
		t.Error("existing file was modified")
	}
	if _, err := Create(ctx, dir, dest, Options{Force: true}); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(dest); fi.Mode().Perm() != 0o600 {
		t.Errorf("forced archive mode = %v", fi.Mode().Perm())
	}
	// No temp files left behind next to the archive.
	left, _ := os.ReadDir(filepath.Dir(dest))
	if len(left) != 1 {
		t.Errorf("leftovers: %v", left)
	}
}

func TestCreateDoesNotModifyDataDir(t *testing.T) {
	dir, st := newDataDir(t, true)
	st.Close() // checkpoints; the directory is quiet
	before := listDir(t, dir)
	mustCreate(t, dir)
	if after := listDir(t, dir); after != before {
		t.Errorf("data directory changed:\n%s\n---\n%s", before, after)
	}
}

func listDir(t *testing.T, dir string) string {
	t.Helper()
	es, _ := os.ReadDir(dir)
	var sb strings.Builder
	for _, e := range es {
		b, _ := os.ReadFile(filepath.Join(dir, e.Name()))
		fmt.Fprintf(&sb, "%s %s\n", e.Name(), sum(b))
	}
	return sb.String()
}

// The backup runs against a database a writer keeps inserting into. The copy
// must pass the integrity check and hold a consistent prefix of the rows.
func TestBackupWhileWriterIsActive(t *testing.T) {
	dir, st := newDataDir(t, false)
	st.Close()
	dsn := "file:" + filepath.Join(dir, DBName) + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
	w, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.SetMaxOpenConns(1)
	if _, err := w.Exec(`CREATE TABLE ticks (id INTEGER PRIMARY KEY, pad TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	var stop atomic.Bool
	var inserted atomic.Int64
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for !stop.Load() {
			if _, err := w.Exec(`INSERT INTO ticks (pad) VALUES (?)`, strings.Repeat("x", 200)); err != nil {
				t.Errorf("writer: %v", err)
				return
			}
			inserted.Add(1)
		}
	}()
	for inserted.Load() < 50 { // make sure the writer is running
	}
	dests := make([]string, 3)
	for i := range dests {
		dests[i] = filepath.Join(t.TempDir(), "b.tar.gz")
		if _, err := Create(ctx, dir, dests[i], Options{}); err != nil {
			t.Fatalf("backup %d: %v", i, err)
		}
	}
	stop.Store(true)
	wg.Wait()

	for _, dest := range dests {
		target := t.TempDir()
		if _, err := Restore(ctx, target, dest); err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", "file:"+filepath.Join(target, DBName))
		if err != nil {
			t.Fatal(err)
		}
		var verdict string
		db.QueryRow("PRAGMA integrity_check").Scan(&verdict)
		var n, maxID int64
		db.QueryRow("SELECT COUNT(*), COALESCE(MAX(id),0) FROM ticks").Scan(&n, &maxID)
		db.Close()
		if verdict != "ok" {
			t.Errorf("integrity_check = %q", verdict)
		}
		// Autoincrement ids with no deletes: a point-in-time copy is 1..n exactly.
		if n < 50 || n != maxID || n > inserted.Load() {
			t.Errorf("rows = %d, max id = %d, inserted in total = %d: not a point in time", n, maxID, inserted.Load())
		}
	}
}

// Round trip: users, hosts and a key; wipe; restore; the files regenerate.
func TestRoundTrip(t *testing.T) {
	src, st := newDataDir(t, true)
	if _, err := st.CreateUser(ctx, "alice", "hash-a", "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateUser(ctx, "bob", "hash-b", "viewer"); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"a.example.com", "b.example.com"} {
		if _, err := st.CreateHost(ctx, model.Host{Kind: model.KindProxy, Enabled: true, Domains: []string{d},
			UpstreamScheme: "http", UpstreamHost: "10.0.0.1", UpstreamPort: 8080, EntrypointIDs: []int64{1}}); err != nil {
			t.Fatal(err)
		}
	}
	wantKey, _ := os.ReadFile(filepath.Join(src, KeyName))
	dest := mustCreate(t, src) // the Panel (store) is still open: backup works live

	dst := t.TempDir() // a wiped data directory
	res, err := Restore(ctx, dst, dest)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 3 {
		t.Errorf("restored %v", res.Files)
	}
	if got, _ := os.ReadFile(filepath.Join(dst, KeyName)); !bytes.Equal(got, wantKey) {
		t.Error("secret.key differs")
	}
	if fi, _ := os.Stat(filepath.Join(dst, KeyName)); fi.Mode().Perm() != 0o600 {
		t.Errorf("restored key mode %v", fi.Mode().Perm())
	}
	if _, err := os.Stat(filepath.Join(dst, "traefik.yml")); err == nil {
		t.Fatal("test precondition: nothing generated yet")
	}

	st2, err := store.Open(ctx, filepath.Join(dst, DBName))
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	if u, err := st2.UserByUsername(ctx, "bob"); err != nil || u.Role != "viewer" || u.PasswordHash != "hash-b" {
		t.Errorf("bob = %+v, %v", u, err)
	}
	hosts, err := st2.ListHosts(ctx)
	if err != nil || len(hosts) != 2 {
		t.Fatalf("hosts = %v, %v", hosts, err)
	}
	if _, err := secrets.Open(dst, nil); err != nil {
		t.Errorf("restored key unusable: %v", err)
	}
}

// ---- restore refusals ----

func restoreErr(t *testing.T, entries []tarEntry) (string, error) {
	t.Helper()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, KeyName), bytes.Repeat([]byte{1}, secrets.KeySize), 0o600)
	os.WriteFile(filepath.Join(dir, DBName), []byte("original"), 0o644)
	_, err := Restore(ctx, dir, writeArchive(t, entries))
	if err != nil {
		// A refusal changes nothing.
		if b, _ := os.ReadFile(filepath.Join(dir, DBName)); string(b) != "original" {
			t.Errorf("refused restore modified panel.db")
		}
		if _, e := os.Stat(filepath.Join(dir, DBName+SafetySuffix)); e == nil {
			t.Errorf("refused restore moved files aside")
		}
	}
	return dir, err
}

func wantRefusal(t *testing.T, entries []tarEntry, substr string) {
	t.Helper()
	_, err := restoreErr(t, entries)
	if err == nil || !strings.Contains(err.Error(), substr) {
		t.Fatalf("err = %v, want it to contain %q", err, substr)
	}
}

func TestRestoreRefusesWhilePanelHoldsLock(t *testing.T) {
	src, st := newDataDir(t, false)
	st.Close()
	dest := mustCreate(t, src)
	dst := t.TempDir()
	l, err := lock.Acquire(dst) // what a running Panel holds
	if err != nil {
		t.Fatal(err)
	}
	_, err = Restore(ctx, dst, dest)
	if !errors.Is(err, lock.ErrHeld) || !strings.Contains(err.Error(), "Panel is running") {
		t.Fatalf("err = %v", err)
	}
	if _, e := os.Stat(filepath.Join(dst, DBName)); e == nil {
		t.Error("restore wrote despite the lock")
	}
	l.Close()
	if _, err := Restore(ctx, dst, dest); err != nil {
		t.Fatalf("after release: %v", err)
	}
}

func TestRestoreRefusesNewerSchema(t *testing.T) {
	es := goodEntries(t)
	// A database that claims a migration this binary does not have.
	dir := t.TempDir()
	db, _ := sql.Open("sqlite", "file:"+filepath.Join(dir, "n.db"))
	db.Exec(`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT)`)
	newer := SupportedSchema() + 1
	db.Exec(`INSERT INTO schema_migrations (version) VALUES (?)`, newer)
	db.Close()
	body, _ := os.ReadFile(filepath.Join(dir, "n.db"))
	es = withManifest(t, es, func(m *Manifest) {
		m.SchemaVersion = newer
		for i := range m.Files {
			if m.Files[i].Name == DBName {
				m.Files[i].Size, m.Files[i].SHA256 = int64(len(body)), sum(body)
			}
		}
	})
	for i := range es {
		if es[i].name == DBName {
			es[i].body = body
		}
	}
	_, err := restoreErr(t, es)
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("schema version %d", newer)) ||
		!strings.Contains(err.Error(), fmt.Sprintf("up to schema version %d", SupportedSchema())) {
		t.Fatalf("err = %v", err)
	}
}

func TestRestoreRefusesCorruptGzip(t *testing.T) {
	src, st := newDataDir(t, false)
	st.Close()
	b, _ := os.ReadFile(mustCreate(t, src))
	for name, data := range map[string][]byte{
		"not gzip":  []byte("this is not an archive"),
		"truncated": b[:len(b)/2],
		"bad crc":   append(append([]byte{}, b[:len(b)-5]...), b[len(b)-5]^0xff, b[len(b)-4], b[len(b)-3], b[len(b)-2], b[len(b)-1]),
	} {
		p := filepath.Join(t.TempDir(), "c.tar.gz")
		os.WriteFile(p, data, 0o600)
		dst := t.TempDir()
		if _, err := Restore(ctx, dst, p); err == nil {
			t.Errorf("%s: restore succeeded", name)
		}
		if _, e := os.Stat(filepath.Join(dst, DBName)); e == nil {
			t.Errorf("%s: wrote a database", name)
		}
	}
}

func TestRestoreRefusesChecksumMismatch(t *testing.T) {
	es := goodEntries(t)
	for i := range es {
		if es[i].name == KeyName {
			es[i].body = bytes.Repeat([]byte{9}, secrets.KeySize) // same size, other bytes
		}
	}
	wantRefusal(t, es, "checksum of secret.key")
}

func TestRestoreRefusesSizeMismatch(t *testing.T) {
	es := withManifest(t, goodEntries(t), func(m *Manifest) {
		for i := range m.Files {
			if m.Files[i].Name == KeyName {
				m.Files[i].Size++
			}
		}
	})
	wantRefusal(t, es, "the manifest says")
}

func TestRestoreRefusesMissingManifest(t *testing.T) {
	var es []tarEntry
	for _, e := range goodEntries(t) {
		if e.name != ManifestName {
			es = append(es, e)
		}
	}
	wantRefusal(t, es, "manifest.json is missing")
}

func TestRestoreRefusesMalformedManifest(t *testing.T) {
	es := goodEntries(t)
	for i := range es {
		if es[i].name == ManifestName {
			es[i].body = []byte("{nope")
		}
	}
	wantRefusal(t, es, "malformed")
}

func TestRestoreRefusesListedFileMissing(t *testing.T) {
	var es []tarEntry
	for _, e := range goodEntries(t) {
		if e.name != ACMEName {
			es = append(es, e)
		}
	}
	wantRefusal(t, es, "missing from the archive")
}

func TestRestoreRefusesBadPaths(t *testing.T) {
	good := goodEntries(t)
	for name, bad := range map[string]tarEntry{
		"absolute":   {name: "/etc/passwd", body: []byte("x")},
		"traversal":  {name: "../evil", body: []byte("x")},
		"nested":     {name: "dynamic/../../evil", body: []byte("x")},
		"symlink":    {name: "link", typeflag: tar.TypeSymlink, link: "/etc/passwd"},
		"hardlink":   {name: "hl", typeflag: tar.TypeLink, link: "panel.db"},
		"directory":  {name: "sub/", typeflag: tar.TypeDir},
		"unexpected": {name: "traefik.yml", body: []byte("x")},
		"subdir":     {name: "certs/a.pem", body: []byte("x")},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := restoreErr(t, append(append([]tarEntry{}, good...), bad))
			if err == nil {
				t.Fatal("restore accepted it")
			}
		})
	}
	// A symlink under an allowed name is a link, not a file.
	es := append([]tarEntry{}, good...)
	for i := range es {
		if es[i].name == KeyName {
			es[i] = tarEntry{name: KeyName, typeflag: tar.TypeSymlink, link: "/etc/shadow"}
		}
	}
	wantRefusal(t, es, "link")
}

func TestRestoreRefusesDuplicateEntry(t *testing.T) {
	es := goodEntries(t)
	wantRefusal(t, append(es, *entry(es, KeyName)), "twice")
}

func TestRestoreRefusesCorruptDatabase(t *testing.T) {
	garbage := bytes.Repeat([]byte("not a database "), 100)
	es := withManifest(t, goodEntries(t), func(m *Manifest) {
		for i := range m.Files {
			if m.Files[i].Name == DBName {
				m.Files[i].Size, m.Files[i].SHA256 = int64(len(garbage)), sum(garbage)
			}
		}
	})
	for i := range es {
		if es[i].name == DBName {
			es[i].body = garbage
		}
	}
	wantRefusal(t, es, "database is not usable")
}

func TestRestoreRefusesWrongKeySize(t *testing.T) {
	short := []byte("short")
	es := withManifest(t, goodEntries(t), func(m *Manifest) {
		for i := range m.Files {
			if m.Files[i].Name == KeyName {
				m.Files[i].Size, m.Files[i].SHA256 = int64(len(short)), sum(short)
			}
		}
	})
	for i := range es {
		if es[i].name == KeyName {
			es[i].body = short
		}
	}
	wantRefusal(t, es, "secret.key is 5 bytes")
}

// ---- .pre-restore handling ----

func TestRestoreKeepsReplacedFiles(t *testing.T) {
	src, st := newDataDir(t, true)
	st.Close()
	dest := mustCreate(t, src)

	dst := t.TempDir()
	write := func(name, body string) { os.WriteFile(filepath.Join(dst, name), []byte(body), 0o600) }
	write(DBName, "old-db")
	write(DBName+"-wal", "old-wal")
	write(DBName+"-shm", "old-shm")
	write(KeyName, "old-key")
	write(ACMEName, "old-acme")
	write("traefik.yml", "generated") // not ours to touch

	res, err := Restore(ctx, dst, dest)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		DBName + SafetySuffix: "old-db", DBName + "-wal" + SafetySuffix: "old-wal",
		DBName + "-shm" + SafetySuffix: "old-shm", KeyName + SafetySuffix: "old-key",
		ACMEName + SafetySuffix: "old-acme",
	} {
		if b, err := os.ReadFile(filepath.Join(dst, name)); err != nil || string(b) != want {
			t.Errorf("%s = %q, %v; want %q", name, b, err, want)
		}
	}
	for _, gone := range []string{DBName + "-wal", DBName + "-shm"} {
		if _, err := os.Stat(filepath.Join(dst, gone)); err == nil {
			t.Errorf("stale %s still in place", gone)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "traefik.yml")); string(b) != "generated" {
		t.Error("restore touched a generated file")
	}
	if len(res.KeptOther) != 2 || len(res.Files) != 3 || res.Files[0].Kept == "" {
		t.Errorf("result = %+v", res)
	}
	// No staging directory left behind.
	es, _ := os.ReadDir(dst)
	for _, e := range es {
		if strings.HasPrefix(e.Name(), ".restore-") {
			t.Errorf("staging left: %s", e.Name())
		}
	}
}

func TestRestoreNeverOverwritesAnEarlierSafetyCopy(t *testing.T) {
	src, st := newDataDir(t, false)
	st.Close()
	dest := mustCreate(t, src)
	dst := t.TempDir()
	os.WriteFile(filepath.Join(dst, KeyName), []byte("generation-1"), 0o600)
	if _, err := Restore(ctx, dst, dest); err != nil {
		t.Fatal(err)
	}
	// Second restore: the current files become the 2nd generation.
	if _, err := Restore(ctx, dst, dest); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, KeyName+SafetySuffix)); string(b) != "generation-1" {
		t.Errorf("first safety copy was replaced: %q", b)
	}
	matches, _ := filepath.Glob(filepath.Join(dst, KeyName+SafetySuffix+"-*"))
	if len(matches) != 1 {
		t.Fatalf("timestamped copies = %v", matches)
	}
	if b, _ := os.ReadFile(matches[0]); len(b) != secrets.KeySize {
		t.Errorf("timestamped copy holds %d bytes", len(b))
	}
}

// A failure while installing leaves every original under .pre-restore.
func TestRestoreFailureHalfWayKeepsOriginals(t *testing.T) {
	src, st := newDataDir(t, true)
	st.Close()
	dest := mustCreate(t, src)
	dst := t.TempDir()
	orig := map[string]string{DBName: "old-db", KeyName: "old-key", ACMEName: "old-acme", DBName + "-wal": "old-wal"}
	for n, b := range orig {
		os.WriteFile(filepath.Join(dst, n), []byte(b), 0o600)
	}

	// Fail the second install rename (staging -> data dir), after the originals
	// were moved aside.
	var installs int
	old := renameFile
	renameFile = func(from, to string) error {
		if strings.Contains(from, ".restore-") {
			installs++
			if installs == 2 {
				return errors.New("injected failure")
			}
		}
		return old(from, to)
	}
	defer func() { renameFile = old }()

	_, err := Restore(ctx, dst, dest)
	if err == nil || !strings.Contains(err.Error(), "injected failure") || !strings.Contains(err.Error(), "half-way") {
		t.Fatalf("err = %v", err)
	}
	for n, want := range orig {
		b, err := os.ReadFile(filepath.Join(dst, n+SafetySuffix))
		if err != nil || string(b) != want {
			t.Errorf("original %s not kept: %q %v", n, b, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dst, lock.FileName)); err != nil {
		t.Error("lock file missing")
	}
	// The lock is released even on failure.
	if l, err := lock.Acquire(dst); err != nil {
		t.Errorf("lock still held after a failed restore: %v", err)
	} else {
		l.Close()
	}
	// Recoverable: running restore again completes.
	renameFile = old
	if _, err := Restore(ctx, dst, dest); err != nil {
		t.Fatalf("second attempt: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, DBName+SafetySuffix)); string(b) != "old-db" {
		t.Errorf("first safety copy lost: %q", b)
	}
}

func TestBackupCannotLeakThroughDirEntries(t *testing.T) {
	// The only data files that may ever be archived are the allow-list.
	var names []string
	for _, p := range payload {
		names = append(names, p.name)
	}
	if strings.Join(names, ",") != "panel.db,secret.key,acme.json" {
		t.Fatalf("payload = %v", names)
	}
	_ = fs.ErrNotExist
}

// After a restore into a wiped directory, Applier.Start regenerates the
// Traefik files from the restored database (the startup repair).
func TestRestoredDataDirRegeneratesTraefikFiles(t *testing.T) {
	src, st := newDataDir(t, false)
	if _, err := st.CreateHost(ctx, model.Host{Kind: model.KindProxy, Enabled: true, Domains: []string{"app.example.com"},
		UpstreamScheme: "http", UpstreamHost: "10.0.0.9", UpstreamPort: 3000, EntrypointIDs: []int64{1}}); err != nil {
		t.Fatal(err)
	}
	dest := mustCreate(t, src)

	dst := t.TempDir()
	if _, err := Restore(ctx, dst, dest); err != nil {
		t.Fatal(err)
	}
	st2, err := store.Open(ctx, filepath.Join(dst, DBName))
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	a, err := apply.New(st2, traefik.None{}, dst)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{apply.StaticFile, filepath.Join(apply.DynamicDir, apply.DynamicFile)} {
		if _, err := os.Stat(filepath.Join(dst, p)); err != nil {
			t.Errorf("%s not regenerated: %v", p, err)
		}
	}
	dyn, _ := os.ReadFile(filepath.Join(dst, apply.DynamicDir, apply.DynamicFile))
	if !strings.Contains(string(dyn), "app.example.com") {
		t.Errorf("restored host missing from generated config:\n%s", dyn)
	}
}

// Backups are CLI only: the key must never be behind HTTP.
func TestContractHasNoBackupOperation(t *testing.T) {
	spec, err := os.ReadFile(filepath.Join("..", "..", "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	low := strings.ToLower(string(spec))
	for _, word := range []string{"backup", "restore", "secret.key", "secretkey"} {
		if strings.Contains(low, word) {
			t.Errorf("api/openapi.yaml mentions %q: backups must not be exposed over HTTP", word)
		}
	}
}
