package apply

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/mitto98/homelab-proxy-manager/internal/render"
)

// File modes: the data and dynamic directories are for the Panel's user and
// its group (Traefik runs in that group in the packages); config files are
// group-readable and never world-readable.
//
// The certificate directory holds private keys, so it and its files are
// readable by the Panel's user only (Traefik runs as the same user).
const (
	dirMode      os.FileMode = 0o750
	fileMode     os.FileMode = 0o640
	certDirMode  os.FileMode = 0o700
	certFileMode os.FileMode = 0o600
)

// writeIfChanged atomically replaces dir/name with content unless the file
// already holds exactly that. It reports whether it wrote.
//
// A reader, Traefik's file provider above all, must see either the old file or
// the whole new one. The content goes to a temporary file in the same
// directory (so the rename cannot cross filesystems), is synced, and is renamed
// into place. The temporary name ends in ".tmp": Traefik loads every .yml,
// .yaml and .toml file in the watched directory, so a temporary file with one of
// those endings could be parsed half-written, and one invalid file freezes every
// change (see internal/traefiktest).
func (a *Applier) writeIfChanged(dir, name string, content []byte) (bool, error) {
	return a.writeFileIfChanged(dir, name, content, fileMode)
}

// writeFileIfChanged is writeIfChanged with an explicit mode, set on the
// temporary file before it is renamed so the content is never visible with a
// looser one.
func (a *Applier) writeFileIfChanged(dir, name string, content []byte, mode os.FileMode) (bool, error) {
	path := filepath.Join(dir, name)
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, content) {
		return false, nil
	}
	if err := a.replaceFile(dir, name, content, mode); err != nil {
		return false, err
	}
	return true, nil
}

// replaceFile atomically replaces dir/name with content, even when it already
// holds exactly that.
func (a *Applier) replaceFile(dir, name string, content []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(dir, tempPattern(name))
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op once renamed
	if _, err := tmp.Write(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if a.afterTempWritten != nil {
		a.afterTempWritten(dir)
	}
	if err := os.Rename(tmp.Name(), filepath.Join(dir, name)); err != nil {
		return fmt.Errorf("replace %s: %w", filepath.Join(dir, name), err)
	}
	// Make the rename durable; best effort, some filesystems refuse to sync a directory.
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		d.Close()
	}
	return nil
}

// tempPattern is the os.CreateTemp pattern for name's temporary file. It never
// ends in a watched extension.
func tempPattern(name string) string { return "." + name + ".*.tmp" }

// certFileName matches the files the Panel writes under certs/ (render.CertFileName).
// Only these are ever deleted there.
var certFileName = regexp.MustCompile(`^[0-9]+-[0-9a-f]{8}\.pem$`)

// writeCertFiles writes the custom certificate files (mode 0600, directory
// 0700). It runs before panel.yml is written, so Traefik never reads a
// configuration that names a file that is not there yet.
func (a *Applier) writeCertFiles(files []render.CertFile) error {
	if len(files) == 0 {
		return nil
	}
	if err := os.MkdirAll(a.certsDir, certDirMode); err != nil {
		return err
	}
	// MkdirAll leaves an existing directory alone; keys must not be readable by
	// others even if an older version or an administrator created it looser.
	if err := os.Chmod(a.certsDir, certDirMode); err != nil {
		return err
	}
	for _, f := range files {
		if _, err := a.writeFileIfChanged(a.certsDir, f.Name, f.Content, certFileMode); err != nil {
			return fmt.Errorf("write certificate file %s: %w", f.Name, err)
		}
	}
	return nil
}

// removeStaleCertFiles deletes the certificate files the new panel.yml no
// longer refers to, and leftover temporary files of an interrupted write. It
// runs after panel.yml is written: deleting a file Traefik has not yet stopped
// using would break its next reload, and Traefik does not notice a deletion
// anyway (internal/traefiktest). Anything not named like a Panel file is kept.
func (a *Applier) removeStaleCertFiles(files []render.CertFile) error {
	entries, err := os.ReadDir(a.certsDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	keep := make(map[string]bool, len(files))
	for _, f := range files {
		keep[f.Name] = true
	}
	for _, e := range entries {
		name := e.Name()
		stale := certFileName.MatchString(name) && !keep[name]
		// The pipeline holds the writer lock, so no write is in flight.
		leftover := strings.HasPrefix(name, ".") && strings.HasSuffix(name, ".tmp")
		if !e.IsDir() && (stale || leftover) {
			if err := os.Remove(filepath.Join(a.certsDir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}
