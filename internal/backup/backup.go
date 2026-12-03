// Package backup creates and restores Panel backups.
//
// A backup is one .tar.gz holding exactly panel.db, secret.key, acme.json (when
// it exists) and manifest.json; everything else in the data directory is
// regenerated from the database at the next Panel start. The archive contains
// the secret key, so it is as sensitive as the key itself: it is always created
// 0600 and the package has no HTTP surface (the CLI is the only caller).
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
	"time"

	_ "modernc.org/sqlite" // pure-Go driver, registers "sqlite"

	"github.com/mitto98/homelab-proxy-manager/internal/secrets"
	"github.com/mitto98/homelab-proxy-manager/internal/version"
	"github.com/mitto98/homelab-proxy-manager/migrations"
)

// File names inside the archive and the data directory. The allow-list is the
// only set of names restore accepts.
const (
	ManifestName = "manifest.json"
	DBName       = "panel.db"
	KeyName      = secrets.KeyFileName
	ACMEName     = "acme.json"

	// FormatVersion is the manifest layout version.
	FormatVersion = 1
)

// payload lists the data files a backup may hold; required ones must be there.
var payload = []struct {
	name     string
	required bool
}{
	{DBName, true},
	{KeyName, true},
	{ACMEName, false},
}

// ManifestFile describes one archived file.
type ManifestFile struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Manifest is manifest.json.
type Manifest struct {
	Format        int            `json:"format"`
	PanelVersion  string         `json:"panelVersion"`
	SchemaVersion int            `json:"schemaVersion"`
	CreatedAt     string         `json:"createdAt"`
	Files         []ManifestFile `json:"files"`
}

// Options of Create.
type Options struct {
	// Force replaces an existing destination file.
	Force bool
}

// Result of Create.
type Result struct {
	Path     string
	Manifest Manifest
}

// Create writes a backup of dataDir to dest. It works while the Panel runs:
// the database is copied with VACUUM INTO, which gives a consistent snapshot
// under WAL mode without blocking the Panel's writers for long. It never
// modifies the data directory.
func Create(ctx context.Context, dataDir, dest string, opts Options) (Result, error) {
	dbPath := filepath.Join(dataDir, DBName)
	dbInfo, err := os.Stat(dbPath)
	if errors.Is(err, fs.ErrNotExist) {
		return Result{}, fmt.Errorf("no database at %s: is %s the right data directory (HPM_DATA_DIR)?", dbPath, dataDir)
	}
	if err != nil {
		return Result{}, err
	}
	if !opts.Force {
		if err := refuseExisting(dest); err != nil {
			return Result{}, err
		}
	}

	// A private directory next to the destination (same file system, and not a
	// RAM-backed /tmp) holds the database copy and then the archive under
	// construction. 0700 from MkdirTemp: the copy is as sensitive as the archive.
	work, err := os.MkdirTemp(filepath.Dir(dest), ".hpm-backup-*")
	if err != nil {
		return Result{}, fmt.Errorf("create working directory next to %s: %w", dest, err)
	}
	defer os.RemoveAll(work)

	snapshot := filepath.Join(work, DBName)
	if err := snapshotDB(ctx, dbPath, snapshot); err != nil {
		return Result{}, err
	}
	schema, err := inspectDB(ctx, snapshot)
	if err != nil {
		return Result{}, fmt.Errorf("the database copy is not usable, nothing was archived: %w", err)
	}

	// Collect the payload, hashing exactly the bytes that go into the archive.
	type entry struct {
		ManifestFile
		path string
		mode fs.FileMode
		mod  time.Time
	}
	var entries []entry
	for _, p := range payload {
		src := filepath.Join(dataDir, p.name)
		if p.name == DBName {
			src = snapshot
		}
		fi, err := os.Stat(src)
		if errors.Is(err, fs.ErrNotExist) && !p.required {
			continue
		}
		if err != nil {
			return Result{}, fmt.Errorf("backup %s: %w", p.name, err)
		}
		if !fi.Mode().IsRegular() {
			return Result{}, fmt.Errorf("backup %s: not a regular file", p.name)
		}
		mode := fi.Mode().Perm()
		if p.name == DBName {
			mode = dbInfo.Mode().Perm() // the copy has default permissions; keep the original's
		}
		sum, size, err := hashFile(src)
		if err != nil {
			return Result{}, fmt.Errorf("backup %s: %w", p.name, err)
		}
		entries = append(entries, entry{ManifestFile{p.name, size, sum}, src, mode, fi.ModTime()})
	}

	man := Manifest{
		Format:        FormatVersion,
		PanelVersion:  version.Version,
		SchemaVersion: schema,
		CreatedAt:     time.Now().UTC().Format(time.RFC3339),
	}
	for _, e := range entries {
		man.Files = append(man.Files, e.ManifestFile)
	}
	manJSON, err := json.MarshalIndent(man, "", "  ")
	if err != nil {
		return Result{}, err
	}

	// Write the archive to a temp file in the destination directory (0600 from
	// CreateTemp), fsync, then rename: a reader never sees a half-written backup.
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".hpm-backup-*.tmp")
	if err != nil {
		return Result{}, fmt.Errorf("create %s: %w", dest, err)
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return Result{}, err
	}
	gz := gzip.NewWriter(tmp)
	tw := tar.NewWriter(gz)
	now := time.Now()
	err = writeEntry(tw, ManifestName, 0o600, now, int64(len(manJSON)), bytes.NewReader(manJSON))
	for _, e := range entries {
		if err != nil {
			break
		}
		var f *os.File
		if f, err = os.Open(e.path); err != nil {
			break
		}
		err = writeEntry(tw, e.Name, e.mode, e.mod, e.Size, f)
		f.Close()
	}
	if err == nil {
		err = tw.Close()
	}
	if err == nil {
		err = gz.Close()
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return Result{}, fmt.Errorf("write archive: %w", err)
	}
	if !opts.Force {
		// Checked again: the first check was before the slow part.
		if err := refuseExisting(dest); err != nil {
			return Result{}, err
		}
	}
	if err := os.Rename(tmp.Name(), dest); err != nil {
		return Result{}, fmt.Errorf("install %s: %w", dest, err)
	}
	syncDir(filepath.Dir(dest))
	return Result{Path: dest, Manifest: man}, nil
}

func refuseExisting(dest string) error {
	if _, err := os.Lstat(dest); err == nil {
		return fmt.Errorf("%s already exists; choose another file name or pass --force to replace it", dest)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// writeEntry adds one regular file. Owner fields stay empty on purpose: the
// archive says nothing about the machine it came from.
func writeEntry(tw *tar.Writer, name string, mode fs.FileMode, mod time.Time, size int64, r io.Reader) error {
	hdr := &tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: int64(mode), Size: size, ModTime: mod}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	n, err := io.Copy(tw, r)
	if err != nil {
		return err
	}
	if n != size {
		return fmt.Errorf("%s changed size while it was archived (%d, expected %d)", name, n, size)
	}
	return nil
}

func hashFile(path string) (sum string, size int64, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	size, err = io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), size, err
}

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
}

// snapshotDB copies the live database to target with VACUUM INTO. The
// connection is the same driver in a second connection to the live database
// (SQLite allows that); it must not create the file, apply migrations or write
// to it, so it opens with mode=rw (never create); VACUUM INTO only reads it (query_only would forbid VACUUM INTO). VACUUM INTO
// fails when the target exists, which is why target is a fresh name inside a
// private directory.
func snapshotDB(ctx context.Context, dbPath, target string) error {
	db, err := sql.Open("sqlite", "file:"+dbPath+"?mode=rw&_pragma=busy_timeout(5000)")
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", target); err != nil {
		return fmt.Errorf("copy database: %w", err)
	}
	return nil
}

// inspectDB checks a database file without touching it and returns its schema
// version (the highest applied migration). immutable=1 opens it read-only and
// without locks or journal files, so even a WAL-mode file is left byte for byte
// as it was.
func inspectDB(ctx context.Context, path string) (int, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&immutable=1")
	if err != nil {
		return 0, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var verdict string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&verdict); err != nil {
		return 0, fmt.Errorf("integrity check: %w", err)
	}
	if verdict != "ok" {
		return 0, fmt.Errorf("integrity check failed: %s", verdict)
	}
	var v sql.NullInt64
	if err := db.QueryRowContext(ctx, "SELECT MAX(version) FROM schema_migrations").Scan(&v); err != nil {
		return 0, fmt.Errorf("read schema version (not a Panel database?): %w", err)
	}
	return int(v.Int64), nil
}

// SupportedSchema is the highest schema version this binary can run.
func SupportedSchema() int { return migrations.Latest() }
