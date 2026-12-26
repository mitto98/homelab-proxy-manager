package traefikupdate

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/mod/semver"
)

const (
	dirMode  os.FileMode = 0o750
	fileMode os.FileMode = 0o640
)

// versionPattern is a strict three-part version, prerelease allowed. Versions
// end up in paths, so nothing looser may pass.
var versionPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?$`)

// validVersion reports whether v is a version the package may use, without a
// leading "v".
func validVersion(v string) bool {
	return versionPattern.MatchString(v) && semver.IsValid("v"+v)
}

// journal is update.json: what a job is doing, so that a Panel restarted halfway
// finishes or undoes it.
type journal struct {
	Phase  Phase  `json:"phase"`
	Action Action `json:"action,omitempty"`
	// From is the version that ran before the job, To the one it switches to.
	From string `json:"from,omitempty"`
	To   string `json:"to,omitempty"`
	// Error says why the job failed, or is about to roll back.
	Error string `json:"error,omitempty"`
	// Previous is the active value before the job ("" for the installed Traefik);
	// a rollback restores it.
	Previous string `json:"previous,omitempty"`
	// The revert target: the version Revert returns to, the version it returns
	// from, and the active value for it ("" for the installed Traefik).
	RevertTo     string `json:"revertTo,omitempty"`
	RevertFrom   string `json:"revertFrom,omitempty"`
	RevertActive string `json:"revertActive,omitempty"`
}

// valid reports whether every version the journal holds is usable in a path.
func (j journal) valid() bool {
	switch j.Phase {
	case Idle, Downloading, Verifying, Restarting, RollingBack, Done, Failed:
	default:
		return false
	}
	for _, v := range []string{j.From, j.To, j.RevertTo, j.RevertFrom} {
		if v != "" && !validVersion(v) {
			return false
		}
	}
	for _, v := range []string{j.Previous, j.RevertActive} {
		if v != "" && !validVersion(v) {
			return false
		}
	}
	return j.Phase == Idle || j.To != ""
}

var errCorrupt = errors.New("the Traefik update journal is corrupt")

// readJournal loads update.json. A missing file is fs.ErrNotExist; anything
// unreadable or invalid is errCorrupt.
func readJournal(dataDir string) (journal, error) {
	b, err := os.ReadFile(filepath.Join(dataDir, Dir, JournalFile))
	if err != nil {
		return journal{}, err
	}
	var j journal
	if err := json.Unmarshal(b, &j); err != nil {
		return journal{}, fmt.Errorf("%w: %v", errCorrupt, err)
	}
	if !j.valid() {
		return journal{}, fmt.Errorf("%w: it holds an unknown phase or version", errCorrupt)
	}
	return j, nil
}

// persist writes the journal atomically, so a reader sees the old or the new state.
func (u *Updater) persist(j journal) error {
	b, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(u.cfg.DataDir, Dir), JournalFile, append(b, '\n'), fileMode)
}

// readActive returns the version the active file names, "" for the installed
// Traefik. A file that holds anything else is ignored.
func readActive(dataDir string) string {
	b, err := os.ReadFile(filepath.Join(dataDir, Dir, ActiveFile))
	if err != nil {
		return ""
	}
	v := strings.TrimSuffix(string(b), "\n")
	if v != "" && !validVersion(v) {
		slog.Warn("ignoring an invalid Traefik active file; the installed Traefik is used")
		return ""
	}
	return v
}

// writeActive names v as the Traefik to run ("" for the installed one). The
// path unit restarts Traefik when the file changes.
func writeActive(dataDir, v string) error {
	content := ""
	if v != "" {
		content = v + "\n"
	}
	return writeAtomic(filepath.Join(dataDir, Dir), ActiveFile, []byte(content), fileMode)
}

// writeAtomic replaces dir/name with content: a temporary file in the same
// directory is written, synced and renamed over the name, so a reader never sees
// half of it.
func writeAtomic(dir, name string, content []byte, mode os.FileMode) error {
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+name+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op once renamed
	_, err = tmp.Write(content)
	if err == nil {
		err = tmp.Chmod(mode)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, name))
}
