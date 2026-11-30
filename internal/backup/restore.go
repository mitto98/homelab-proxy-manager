package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/lock"
	"github.com/mitto98/homelab-proxy-manager/internal/secrets"
)

// Limits that stop a hostile or corrupt archive from filling the disk.
const (
	maxManifestSize = 1 << 20
	maxFileSize     = 64 << 30
)

// SafetySuffix marks the copy of a file that restore replaced.
const SafetySuffix = ".pre-restore"

// Restored is one file restore wrote.
type Restored struct {
	Name string
	// Kept is the path of the safety copy of the file it replaced, if there was one.
	Kept string
}

// RestoreResult reports what Restore did.
type RestoreResult struct {
	Manifest Manifest
	Files    []Restored
	// KeptOther lists safety copies of files that were removed without a
	// replacement (the old database's -wal and -shm).
	KeptOther []string
}

// Test seams: the half-way failure test makes the n-th install fail.
var renameFile = os.Rename

// Restore validates the archive completely, then replaces panel.db, secret.key
// and acme.json (when archived) in dataDir. Every file it replaces is kept as
// <name>.pre-restore. It holds the data directory lock, so it refuses to run
// while a Panel is using the directory, and nothing is changed before the whole
// archive has been checked.
func Restore(ctx context.Context, dataDir, archive string) (RestoreResult, error) {
	var res RestoreResult
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return res, err
	}
	// The lock, not a port probe, decides whether the Panel is running.
	l, err := lock.Acquire(dataDir)
	if err != nil {
		if errors.Is(err, lock.ErrHeld) {
			return res, fmt.Errorf("refusing to restore: the Panel is running on %s (stop it first; in Docker, stop the container and run restore in a one-off container with the same volume): %w", dataDir, err)
		}
		return res, err
	}
	defer l.Close()

	// Staging inside the data directory so the final renames stay on one file
	// system. Removed on every exit; stale ones are harmless.
	staging, err := os.MkdirTemp(dataDir, ".restore-*")
	if err != nil {
		return res, fmt.Errorf("create staging directory: %w", err)
	}
	defer os.RemoveAll(staging)

	man, err := extract(archive, staging)
	if err != nil {
		return res, err
	}
	res.Manifest = man
	if err := validate(ctx, man, staging); err != nil {
		return res, err
	}

	// Install. Phase 1 moves every original aside, phase 2 puts the new files in
	// place, so a failure in phase 2 leaves every original under .pre-restore.
	stamp := time.Now().UTC().Format("20060102T150405Z")
	kept := map[string]string{}
	moveAside := func(name string) error {
		src := filepath.Join(dataDir, name)
		if _, err := os.Lstat(src); errors.Is(err, fs.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
		}
		dst, err := safetyName(src, stamp)
		if err != nil {
			return err
		}
		if err := renameFile(src, dst); err != nil {
			return err
		}
		kept[name] = dst
		return nil
	}
	var names []string
	for _, f := range man.Files {
		names = append(names, f.Name)
	}
	// The old database's journal files belong to the old database and must not
	// be replayed onto the new one; they are kept, not deleted.
	asideList := append(append([]string{}, names...), DBName+"-wal", DBName+"-shm")
	for _, name := range asideList {
		if err := moveAside(name); err != nil {
			return res, partialError(dataDir, kept, fmt.Errorf("keep %s: %w", name, err))
		}
	}
	for _, name := range names {
		if err := renameFile(filepath.Join(staging, name), filepath.Join(dataDir, name)); err != nil {
			return res, partialError(dataDir, kept, fmt.Errorf("install %s: %w", name, err))
		}
	}
	syncDir(dataDir)

	for _, name := range names {
		res.Files = append(res.Files, Restored{Name: name, Kept: kept[name]})
	}
	for _, name := range []string{DBName + "-wal", DBName + "-shm"} {
		if p, ok := kept[name]; ok {
			res.KeptOther = append(res.KeptOther, p)
		}
	}
	return res, nil
}

// safetyName picks <path>.pre-restore, or a timestamped name when one already
// exists: an earlier safety copy is never overwritten.
func safetyName(path, stamp string) (string, error) {
	cands := []string{path + SafetySuffix, path + SafetySuffix + "-" + stamp}
	for i := 2; i < 100; i++ {
		cands = append(cands, fmt.Sprintf("%s%s-%s-%d", path, SafetySuffix, stamp, i))
	}
	for _, c := range cands {
		if _, err := os.Lstat(c); errors.Is(err, fs.ErrNotExist) {
			return c, nil
		} else if err != nil {
			return "", err
		}
	}
	return "", fmt.Errorf("no free safety name for %s", path)
}

func partialError(dataDir string, kept map[string]string, cause error) error {
	var list []string
	for name, p := range kept {
		list = append(list, fmt.Sprintf("%s -> %s", name, filepath.Base(p)))
	}
	return fmt.Errorf("restore stopped half-way: %w; the originals are kept in %s (%s). Move them back to undo, or run restore again", cause, dataDir, strings.Join(list, ", "))
}

// extract reads the archive once into staging, rejecting anything outside the
// allow-list, and returns the manifest. Entry names are only ever compared with
// the allow-list, never joined to a path before they match it.
func extract(archive, staging string) (Manifest, error) {
	var man Manifest
	f, err := os.Open(archive)
	if err != nil {
		return man, fmt.Errorf("open backup: %w", err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return man, fmt.Errorf("%s is not a valid .tar.gz backup: %w", archive, err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)

	allowed := map[string]bool{ManifestName: true}
	for _, p := range payload {
		allowed[p.name] = true
	}
	seen := map[string]bool{}
	var manBytes []byte
	hashes := map[string]ManifestFile{}
	modes := map[string]fs.FileMode{}
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return man, fmt.Errorf("read backup: %w", err)
		}
		name := hdr.Name
		switch {
		case strings.HasPrefix(name, "/") || filepath.IsAbs(name):
			return man, fmt.Errorf("unsafe backup: entry %q has an absolute path", name)
		case containsDotDot(name):
			return man, fmt.Errorf("unsafe backup: entry %q escapes the data directory", name)
		case hdr.Typeflag == tar.TypeSymlink || hdr.Typeflag == tar.TypeLink:
			return man, fmt.Errorf("unsafe backup: entry %q is a link", name)
		case hdr.Typeflag != tar.TypeReg:
			return man, fmt.Errorf("unexpected backup entry %q (only regular files are allowed)", name)
		case !allowed[name]:
			return man, fmt.Errorf("unexpected file %q in backup (allowed: %s, %s, %s, %s)", name, ManifestName, DBName, KeyName, ACMEName)
		case seen[name]:
			return man, fmt.Errorf("unsafe backup: %q appears twice", name)
		}
		seen[name] = true
		if hdr.Size < 0 || (name == ManifestName && hdr.Size > maxManifestSize) || hdr.Size > maxFileSize {
			return man, fmt.Errorf("backup entry %q has an unreasonable size (%d)", name, hdr.Size)
		}
		if name == ManifestName {
			manBytes, err = io.ReadAll(io.LimitReader(tr, hdr.Size))
			if err != nil {
				return man, fmt.Errorf("read backup: %w", err)
			}
			continue
		}
		sum, size, err := writeStaged(filepath.Join(staging, name), tr)
		if err != nil {
			return man, fmt.Errorf("read backup entry %s: %w", name, err)
		}
		hashes[name] = ManifestFile{Name: name, Size: size, SHA256: sum}
		modes[name] = fs.FileMode(hdr.Mode).Perm()
	}
	// The tar reader stops at its end marker; draining the rest makes gzip check
	// its own CRC, which catches truncation and corruption in the tail.
	if _, err := io.Copy(io.Discard, gz); err != nil {
		return man, fmt.Errorf("backup is corrupt: %w", err)
	}

	if manBytes == nil {
		return man, fmt.Errorf("not a Panel backup: %s is missing", ManifestName)
	}
	dec := json.NewDecoder(strings.NewReader(string(manBytes)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&man); err != nil {
		return man, fmt.Errorf("%s is malformed: %w", ManifestName, err)
	}
	if man.Format != FormatVersion {
		return man, fmt.Errorf("%s has format %d; this binary reads format %d", ManifestName, man.Format, FormatVersion)
	}
	if man.SchemaVersion < 1 {
		return man, fmt.Errorf("%s has no valid schemaVersion", ManifestName)
	}

	// Every listed file must be in the archive with the recorded size and hash,
	// and every archived file must be listed.
	listed := map[string]bool{}
	for _, mf := range man.Files {
		if listed[mf.Name] {
			return man, fmt.Errorf("%s lists %q twice", ManifestName, mf.Name)
		}
		listed[mf.Name] = true
		got, ok := hashes[mf.Name]
		if !ok {
			return man, fmt.Errorf("backup is incomplete: %s is listed in the manifest but missing from the archive", mf.Name)
		}
		if got.Size != mf.Size {
			return man, fmt.Errorf("backup is corrupt: %s is %d bytes, the manifest says %d", mf.Name, got.Size, mf.Size)
		}
		if got.SHA256 != mf.SHA256 {
			return man, fmt.Errorf("backup is corrupt: checksum of %s does not match the manifest", mf.Name)
		}
	}
	for name := range hashes {
		if !listed[name] {
			return man, fmt.Errorf("unexpected file %q: archived but not listed in the manifest", name)
		}
	}
	for _, p := range payload {
		if p.required && !listed[p.name] {
			return man, fmt.Errorf("backup is incomplete: %s is missing", p.name)
		}
	}
	// Permissions: the archive's, but secrets are never looser than 0600.
	for name, m := range modes {
		if name == KeyName || name == ACMEName {
			m = 0o600
		}
		if m == 0 {
			m = 0o600
		}
		if err := os.Chmod(filepath.Join(staging, name), m); err != nil {
			return man, err
		}
	}
	return man, nil
}

func containsDotDot(name string) bool {
	for _, part := range strings.FieldsFunc(name, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == ".." {
			return true
		}
	}
	return false
}

// writeStaged copies r to path (0600, fsynced) and returns its hash and size.
func writeStaged(path string, r io.Reader) (sum string, size int64, err error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", 0, err
	}
	h := sha256.New()
	size, err = io.Copy(io.MultiWriter(f, h), r)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return hex.EncodeToString(h.Sum(nil)), size, err
}

// validate checks the staged files' content: key size, database integrity and
// schema version against this binary.
func validate(ctx context.Context, man Manifest, staging string) error {
	key, err := os.Stat(filepath.Join(staging, KeyName))
	if err != nil {
		return err
	}
	if key.Size() != secrets.KeySize {
		return fmt.Errorf("backup is invalid: %s is %d bytes, expected %d", KeyName, key.Size(), secrets.KeySize)
	}
	schema, err := inspectDB(ctx, filepath.Join(staging, DBName))
	if err != nil {
		return fmt.Errorf("backup database is not usable: %w", err)
	}
	if schema != man.SchemaVersion {
		return fmt.Errorf("backup is inconsistent: manifest says schema version %d, the database has %d", man.SchemaVersion, schema)
	}
	if supported := SupportedSchema(); schema > supported {
		return fmt.Errorf("backup was made by Panel %s with schema version %d; this binary supports up to schema version %d: upgrade the Panel before restoring it", man.PanelVersion, schema, supported)
	}
	return nil
}
