package traefikupdate

import (
	"context"
	"fmt"
	"os"
	"sync"

	"golang.org/x/mod/semver"
)

// targetCache remembers the version a revert would run, so that Status, which the
// UI polls, runs a binary only after one of the files changed.
type targetCache struct {
	mu      sync.Mutex
	key     string
	version string
}

// revertTarget is the version a revert would run now, "" when there is none. The
// administrator may have replaced the installed Traefik since the update: the
// target is then the replacement, and none when that is not older.
func (u *Updater) revertTarget(j journal) string {
	if j.RevertTo == "" {
		return ""
	}
	key := j.RevertActive + "|" + fileKey(u.cfg.Installed)
	if j.RevertActive != "" {
		key += "|" + fileKey(BinaryPath(u.cfg.DataDir, j.RevertActive))
	}
	u.target.mu.Lock()
	defer u.target.mu.Unlock()
	if u.target.key != key {
		_, v := selectActive(context.Background(), u.cfg.DataDir, u.cfg.Installed, j.RevertActive)
		if v == "" {
			return j.RevertTo // unknown for now; the revert itself finds out
		}
		u.target.key, u.target.version = key, v
	}
	if semver.Compare("v"+u.target.version, "v"+j.RevertFrom) >= 0 {
		return ""
	}
	return u.target.version
}

// fileKey changes when the file at path is replaced or rewritten.
func fileKey(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return "missing"
	}
	return fmt.Sprintf("%d %d", info.Size(), info.ModTime().UnixNano())
}
