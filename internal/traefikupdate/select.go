package traefikupdate

import (
	"context"
	"path/filepath"
)

// Names inside the data directory.
const (
	// Dir holds everything this package writes: <version>/traefik, ActiveFile
	// and JournalFile.
	Dir = "traefik-bin"
	// ActiveFile holds the version of the downloaded Traefik to run, or nothing
	// for the installed one. The systemd path unit watches it: writing it restarts
	// Traefik.
	ActiveFile = "active"
	// JournalFile is the persisted state, so an update survives a Panel restart.
	JournalFile = "update.json"
)

// BinaryPath is where the downloaded Traefik of a version lives. The file is
// called "traefik", so the process keeps its usual name.
func BinaryPath(dataDir, version string) string {
	return filepath.Join(dataDir, Dir, version, "traefik")
}

// Select returns the Traefik binary to run and its version: the downloaded one
// named by ActiveFile when it is newer than installed (a path), otherwise installed.
// It never fails: whatever is wrong with the download, the answer is installed,
// with an empty version when that cannot be read. If installed itself does not
// run, a working download is used.
func Select(ctx context.Context, dataDir, installed string) (path, version string) {
	return installed, ""
}

// BinaryVersion runs "<path> version" and returns the version it prints, without
// a leading "v".
func BinaryVersion(ctx context.Context, path string) (string, error) {
	return "", errNotImplemented
}
