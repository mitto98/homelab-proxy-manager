package traefikupdate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Limits of one download. Exceeding one is an error.
const (
	checksumsLimit  = 1 << 20
	archiveLimit    = 300 << 20
	binaryLimit     = 600 << 20
	downloadTimeout = 15 * time.Minute
	userAgent       = "homelab-proxy-manager"
)

// download fetches, checks and unpacks Traefik j.To into its version directory,
// then verifies the binary runs as that version. On success the journal says
// Verifying (set by the caller's commit) and the binary is in place.
func (u *Updater) download(ctx context.Context, j *journal) error {
	u.prune(readActive(u.cfg.DataDir), j.RevertActive)
	dir := filepath.Dir(BinaryPath(u.cfg.DataDir, j.To))
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return err
	}
	dctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()
	bin, err := u.fetch(dctx, dir, j.To)
	if err != nil {
		if ctx.Err() == nil && errors.Is(dctx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("the download did not finish within %s", downloadTimeout)
		}
		return err
	}
	defer os.Remove(bin) // no-op once renamed

	j.Phase = Verifying
	if err := u.commit(*j); err != nil {
		return fmt.Errorf("the update could not be saved: %w", err)
	}
	v, err := BinaryVersion(ctx, bin)
	if err != nil {
		return fmt.Errorf("the downloaded Traefik does not run: %v", err)
	}
	if v != j.To {
		return fmt.Errorf("the downloaded Traefik reports version %s, not %s", v, j.To)
	}
	if err := os.Rename(bin, BinaryPath(u.cfg.DataDir, j.To)); err != nil {
		return err
	}
	return nil
}

// fetch downloads the checksums and the tarball of version into dir, checks the
// tarball and extracts the traefik file. It returns the path of the extracted,
// synced binary, which the caller removes unless it renames it.
func (u *Updater) fetch(ctx context.Context, dir, version string) (string, error) {
	base := u.cfg.BaseURL + "/v" + version + "/"
	asset := "traefik_v" + version + "_linux_" + u.cfg.Arch + ".tar.gz"

	var sums bytes.Buffer
	if err := u.get(ctx, base+"traefik_v"+version+"_checksums.txt", checksumsLimit, &sums); err != nil {
		return "", fmt.Errorf("the checksums of Traefik %s could not be downloaded: %w", version, err)
	}
	want, ok := checksumFor(sums.Bytes(), asset)
	if !ok {
		return "", fmt.Errorf("the checksums of Traefik %s do not list %s", version, asset)
	}

	arc, err := os.CreateTemp(dir, ".archive-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(arc.Name())
	defer arc.Close()
	h := sha256.New()
	if err := u.get(ctx, base+asset, archiveLimit, io.MultiWriter(arc, h)); err != nil {
		return "", fmt.Errorf("Traefik %s could not be downloaded: %w", version, err)
	}
	if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), want) {
		return "", errors.New("the download does not match Traefik's published sha256")
	}
	if _, err := arc.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	return extractBinary(arc, dir)
}

// get copies the body of a 200 response into w, at most limit bytes.
func (u *Updater) get(ctx context.Context, url string, limit int64, w io.Writer) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := u.cfg.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the server answered %s", resp.Status)
	}
	n, err := io.Copy(w, io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return err
	}
	if n > limit {
		return fmt.Errorf("the response is larger than %d MiB", limit>>20)
	}
	return nil
}

// checksumFor finds the sha256 listed for the file name in a checksums file of
// "<hash>  <name>" lines.
func checksumFor(sums []byte, name string) (string, bool) {
	for _, line := range strings.Split(string(sums), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name && len(f[0]) == 2*sha256.Size {
			if _, err := hex.DecodeString(f[0]); err == nil {
				return strings.ToLower(f[0]), true
			}
		}
	}
	return "", false
}

// extractBinary copies the regular file "traefik" of the archive into dir. Other
// entries are skipped, so nothing from the archive is written under a name of
// its own.
func extractBinary(src io.Reader, dir string) (string, error) {
	gz, err := gzip.NewReader(src)
	if err != nil {
		return "", errors.New("the download is not a gzip archive")
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return "", errors.New("the archive has no traefik file")
		}
		if err != nil {
			return "", fmt.Errorf("the download is not a tar archive: %v", err)
		}
		if path.Clean(h.Name) != "traefik" {
			continue
		}
		if h.Typeflag != tar.TypeReg {
			return "", errors.New("traefik in the archive is not a regular file")
		}
		return writeBinary(tr, dir)
	}
}

// writeBinary writes src as an executable temporary file in dir, synced.
func writeBinary(src io.Reader, dir string) (string, error) {
	f, err := os.CreateTemp(dir, ".traefik-*")
	if err != nil {
		return "", err
	}
	name := f.Name()
	n, err := io.Copy(f, io.LimitReader(src, binaryLimit+1))
	switch {
	case err != nil:
	case n > binaryLimit:
		err = fmt.Errorf("traefik in the archive is larger than %d MiB", binaryLimit>>20)
	}
	if err == nil {
		err = f.Chmod(0o755)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(name)
		return "", err
	}
	return name, nil
}

// prune removes the download directories of all versions except the kept ones.
func (u *Updater) prune(keep ...string) {
	root := filepath.Join(u.cfg.DataDir, Dir)
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || !validVersion(name) || slices.Contains(keep, name) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(root, name)); err != nil {
			slog.Warn("could not remove an old Traefik download", "version", name, "error", err)
		}
	}
}
