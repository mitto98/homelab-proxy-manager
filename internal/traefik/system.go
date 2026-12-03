package traefik

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// SupportedMajor is the Traefik major version the Panel is built and tested
// against ("3.x"). Another major version still runs; it only raises a warning.
const SupportedMajor = 3

// SupportedRange is the supported range as shown to users.
const SupportedRange = "3.x"

// VersionSupported reports whether a version string such as "3.7.19" (a
// leading "v" and pre-release or build suffixes such as "3.8.0-rc.1" are
// tolerated) is in the supported range. An unparsable string is not supported.
func VersionSupported(v string) bool {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	major, _, _ := strings.Cut(v, ".")
	n, err := strconv.Atoi(major)
	return err == nil && n == SupportedMajor
}

// PanelDynamicFile is the one file in the dynamic directory the Panel owns.
// It duplicates apply.DynamicFile because apply imports this package.
const PanelDynamicFile = "panel.yml"

// StrayFiles lists the files in the dynamic directory that the Panel does not
// own: everything except panel.yml, subdirectories (certs/ holds custom
// certificates) and the Panel's own in-flight temporary files (".tmp", which
// Traefik ignores). A missing directory has none.
//
// This matters because one malformed YAML file there stops Traefik from
// applying any later edit to the directory, and the API does not show it
// (docs/research/traefik-api-status.md, section 3(i)).
func StrayFiles(dynamicDir string) ([]string, error) {
	entries, err := os.ReadDir(dynamicDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() || e.Name() == PanelDynamicFile || strings.HasSuffix(e.Name(), ".tmp") {
			continue
		}
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out, nil
}

// CheckVersion is the startup check: it asks Traefik for its version and logs
// a warning when it is outside the supported range. It never fails the Panel.
// Traefik usually starts alongside the Panel, so it tries a few times; this
// is a bounded startup check, not a background poll. It returns when it has an
// answer, when the attempts are used up, or when ctx ends.
func CheckVersion(ctx context.Context, c *Client, log *slog.Logger, attempts int, wait time.Duration) {
	for i := range attempts {
		v, err := c.Version(ctx)
		if err == nil {
			if VersionSupported(v) {
				log.Info("traefik version", "version", v)
			} else {
				log.Warn("traefik version is outside the supported range; it may work, but is untested",
					"version", v, "supported", SupportedRange)
			}
			return
		}
		if i == attempts-1 {
			log.Info("traefik API not reachable at startup; the version was not checked", "error", err)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}
