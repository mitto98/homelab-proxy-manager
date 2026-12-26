package traefikupdate

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/mod/semver"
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

const (
	// versionTimeout bounds one "traefik version" call.
	versionTimeout = 15 * time.Second
	// busyRetries and busyWait cover ETXTBSY: another goroutine may fork while
	// the binary is still open for writing.
	busyRetries = 20
	busyWait    = 50 * time.Millisecond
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
	return selectActive(ctx, dataDir, installed, readActive(dataDir))
}

// selectActive is Select for a given active version ("" for installed). It runs
// the installed binary, and the download only when it claims to be newer.
func selectActive(ctx context.Context, dataDir, installed, active string) (string, string) {
	instVer, instErr := BinaryVersion(ctx, installed)
	if active != "" && (instErr != nil || semver.Compare("v"+active, "v"+instVer) > 0) {
		if p := BinaryPath(dataDir, active); runsAs(ctx, p, active) {
			return p, active
		}
	}
	if instErr != nil {
		slog.Warn("installed Traefik does not run", "path", installed, "error", instErr)
		return installed, ""
	}
	return installed, instVer
}

// runsAs reports whether path is an executable regular file that answers
// version with want.
func runsAs(ctx context.Context, path, want string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return false
	}
	v, err := BinaryVersion(ctx, path)
	return err == nil && v == want
}

// BinaryVersion runs "<path> version" and returns the version it prints, without
// a leading "v".
func BinaryVersion(ctx context.Context, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	var out []byte
	var err error
	for tries := 0; ; tries++ {
		out, err = runVersion(ctx, path)
		if !errors.Is(err, syscall.ETXTBSY) || tries == busyRetries || ctx.Err() != nil {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(busyWait):
		}
	}
	if err != nil {
		return "", fmt.Errorf("%s version: %w", path, err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "Version:")
		if !ok {
			continue
		}
		v := strings.TrimPrefix(strings.TrimSpace(rest), "v")
		if !validVersion(v) {
			return "", fmt.Errorf("%s reports version %q", path, v)
		}
		return v, nil
	}
	return "", fmt.Errorf("%s printed no version", path)
}

// runVersion runs the command. A child that outlives the binary and keeps its
// output open does not hold the call: the pipes are closed WaitDelay after exit.
func runVersion(ctx context.Context, path string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, path, "version")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.Success() {
		err = nil
	}
	return out, err
}
