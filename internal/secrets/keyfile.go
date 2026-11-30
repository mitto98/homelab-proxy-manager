package secrets

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
)

// KeyFileName is the key's file name in the data directory. Backup (slice 7.1)
// must include it.
const KeyFileName = "secret.key"

// Open loads or creates secret.key in dataDir and returns a ready Service.
func Open(dataDir string, log *slog.Logger) (*Service, error) {
	key, err := LoadOrCreateKey(dataDir, log)
	if err != nil {
		return nil, err
	}
	return New(key)
}

// LoadOrCreateKey returns the 32-byte key stored in dataDir/secret.key,
// creating it on first run. An existing file is never overwritten or
// regenerated: a bad one is an error, because a silent new key would make
// every stored secret unrecoverable.
func LoadOrCreateKey(dataDir string, log *slog.Logger) ([]byte, error) {
	path := filepath.Join(dataDir, KeyFileName)
	key, err := readKey(path, log)
	if err == nil {
		return key, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err := createKey(dataDir, path); err != nil {
		return nil, err
	}
	// Read back rather than trust our own bytes: if another process won the
	// race, its key is the one on disk and the one we must use.
	return readKey(path, log)
}

// createKey writes a random key to a private temp file, then hard-links it to
// the final name. link(2) fails with EEXIST instead of replacing, so the final
// file appears atomically, fully written, and a concurrent first start can
// never produce a second key. A crash leaves at most a stray temp file.
func createKey(dataDir, path string) error {
	key := make([]byte, KeySize)
	if _, err := rand.Read(key); err != nil {
		return fmt.Errorf("secrets: generate key: %w", err)
	}
	tmp, err := os.CreateTemp(dataDir, KeyFileName+".tmp-*") // created 0600
	if err != nil {
		return fmt.Errorf("secrets: create %s: %w", KeyFileName, err)
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("secrets: create %s: %w", KeyFileName, err)
	}
	if _, err := tmp.Write(key); err != nil {
		tmp.Close()
		return fmt.Errorf("secrets: write %s: %w", KeyFileName, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("secrets: sync %s: %w", KeyFileName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("secrets: write %s: %w", KeyFileName, err)
	}
	switch err := linkFile(tmp.Name(), path); {
	case err == nil, errors.Is(err, fs.ErrExist):
		return nil
	default:
		// Not every file system supports hard links (SMB/CIFS shares and some
		// FUSE mounts do not), and /data on a NAS is a normal homelab setup.
		// Fall back to creating the final file exclusively.
		return createKeyExclusive(path, key)
	}
}

// linkFile is os.Link; tests replace it to simulate a file system without
// hard links.
var linkFile = os.Link

// createKeyExclusive is the fallback of createKey. O_EXCL means it can never
// replace an existing key, but unlike the hard-link path the file is visible
// while it is being written: a crash in between leaves a file of the wrong size,
// which readKey rejects with a clear error instead of using it. A concurrent
// first start by another process could read that partial file and refuse to
// start; the Panel is a single process per data directory, so that is accepted
// for the fallback.
func createKeyExclusive(path string, key []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return nil // another start won; the caller reads its key back
	}
	if err != nil {
		return fmt.Errorf("secrets: install %s: %w", KeyFileName, err)
	}
	_, werr := f.Write(key)
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		os.Remove(path) // never leave a partial key behind after a failed write
		return fmt.Errorf("secrets: write %s: %w", KeyFileName, werr)
	}
	return nil
}

// readKey loads and validates the key file. A missing file is returned as an
// error wrapping fs.ErrNotExist so the caller can create it.
func readKey(path string, log *slog.Logger) ([]byte, error) {
	// Stat before open so a FIFO or device cannot block the read.
	fi, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		return nil, fmt.Errorf("secrets: cannot read %s: %w", path, err)
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("secrets: %s is not a regular file (mode %v)", path, fi.Mode())
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("secrets: cannot read %s: %w", path, err)
	}
	defer f.Close()
	key, err := io.ReadAll(io.LimitReader(f, KeySize+1))
	if err != nil {
		return nil, fmt.Errorf("secrets: cannot read %s: %w", path, err)
	}
	if len(key) != KeySize {
		return nil, fmt.Errorf("secrets: %s must be exactly %d bytes; refusing to start. Restore it from a backup; do not delete it, existing secrets could not be decrypted", path, KeySize)
	}
	warnIfPermissive(log, path, fi.Mode())
	return key, nil
}

// warnIfPermissive logs when group or others can access the key. It does not
// refuse: the packaging or Docker user may legitimately differ.
func warnIfPermissive(log *slog.Logger, path string, mode fs.FileMode) {
	if mode.Perm()&0o077 != 0 && log != nil {
		log.Warn("secret key file is accessible to group or others; run chmod 600",
			"file", path, "mode", fmt.Sprintf("%04o", mode.Perm()))
	}
}
