// Package update looks for newer releases of the Panel and of Traefik on GitHub,
// so the UI can say that one exists (docs/adr/0002-update-notices.md). It only
// reads the public release lists: nothing is downloaded or installed.
//
// A background loop does the asking, once a day while the setting is on; the
// API reads the cached answer and never waits for GitHub.
package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"
)

// The repositories whose releases are read.
const (
	PanelRepo   = "mitto98/homelab-proxy-manager"
	TraefikRepo = "traefik/traefik"
)

const (
	// DefaultBaseURL is GitHub's REST API. BaseURLEnv overrides it (e2e tests, or a mirror).
	DefaultBaseURL = "https://api.github.com"
	BaseURLEnv     = "HPM_UPDATE_API"

	// Interval is the pause after a check that worked, RetryInterval after one
	// that did not. GitHub allows 60 anonymous requests per hour and address.
	Interval      = 24 * time.Hour
	RetryInterval = time.Hour

	timeout = 30 * time.Second
	maxBody = 16 << 20
)

// Release is one published release.
type Release struct {
	// Version has no leading "v", like the versions the Panel and Traefik report.
	Version    string
	URL        string
	Prerelease bool
}

// State is the outcome of the checks so far.
type State struct {
	// CheckedAt is when both lists were last read, the zero time if never.
	CheckedAt time.Time
	// Err says why the latest check failed; nil when it worked or none ran yet.
	Err            error
	Panel, Traefik []Release
}

// Checker owns the loop and the cached state.
type Checker struct {
	enabled func(context.Context) (bool, error)
	baseURL string
	client  *http.Client
	now     func() time.Time
	kick    chan struct{}

	mu    sync.RWMutex
	state State
	next  time.Time // no check before this
}

// New builds a Checker. enabled is read before every check, so turning the
// setting off stops the requests. An empty baseURL means DefaultBaseURL.
func New(baseURL string, enabled func(context.Context) (bool, error)) *Checker {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	return &Checker{
		enabled: enabled,
		baseURL: strings.TrimRight(baseURL, "/"),
		client:  &http.Client{Timeout: timeout},
		now:     time.Now,
		kick:    make(chan struct{}, 1),
	}
}

// State returns the cached outcome. It never sends a request.
func (c *Checker) State() State {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.state
}

// Refresh wakes the loop after the setting changed. A check still runs only when
// one is due, so toggling the setting does not send requests each time.
func (c *Checker) Refresh() {
	select {
	case c.kick <- struct{}{}:
	default:
	}
}

// Run checks until ctx is done.
func (c *Checker) Run(ctx context.Context) {
	for {
		t := time.NewTimer(c.step(ctx))
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		case <-c.kick:
			t.Stop()
		}
	}
}

// step checks if the setting is on and a check is due, and returns how long to
// sleep.
func (c *Checker) step(ctx context.Context) time.Duration {
	on, err := c.enabled(ctx)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("update check skipped: cannot read settings", "error", err)
		}
		return RetryInterval
	}
	if !on {
		return Interval // Refresh wakes the loop when it is turned on
	}
	if wait := c.next.Sub(c.now()); wait > 0 {
		return wait
	}

	panel, perr := c.releases(ctx, PanelRepo)
	traefik, terr := c.releases(ctx, TraefikRepo)
	if ctx.Err() != nil {
		return RetryInterval
	}
	err = errors.Join(perr, terr)
	wait := Interval
	if err != nil {
		wait = RetryInterval
		slog.Warn("update check failed; trying again later", "error", err, "retry_in", wait)
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	// A list that could not be read keeps its previous content.
	if perr == nil {
		c.state.Panel = panel
	}
	if terr == nil {
		c.state.Traefik = traefik
	}
	c.state.Err = err
	if err == nil {
		c.state.CheckedAt = c.now()
	}
	c.next = c.now().Add(wait)
	return wait
}

// releases reads the most recent releases of repo. Tags that are not semantic
// versions are left out.
func (c *Checker) releases(ctx context.Context, repo string) ([]Release, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/repos/"+repo+"/releases?per_page=30", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	// GitHub requires a User-Agent. It names the program and nothing about this installation.
	req.Header.Set("User-Agent", "homelab-proxy-manager")
	res, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("releases of %s: GitHub answered %s", repo, res.Status)
	}
	var list []struct {
		TagName    string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxBody)).Decode(&list); err != nil {
		return nil, fmt.Errorf("releases of %s: %w", repo, err)
	}
	out := []Release{}
	for _, r := range list {
		if r.Draft || !strings.HasPrefix(r.TagName, "v") || !semver.IsValid(r.TagName) {
			continue
		}
		out = append(out, Release{
			Version: strings.TrimPrefix(r.TagName, "v"),
			// Built here rather than taken from the answer: the UI renders it as a link.
			URL:        "https://github.com/" + repo + "/releases/tag/" + r.TagName,
			Prerelease: r.Prerelease || semver.Prerelease(r.TagName) != "",
		})
	}
	return out, nil
}

// Newest returns the highest version among releases that suits an installation
// running current, or nil. Prereleases count only when current is one itself.
// major limits the choice to one major version; 0 means any.
func Newest(current string, releases []Release, major int) *Release {
	pre := semver.Prerelease(canonical(current)) != ""
	var best *Release
	for i, r := range releases {
		v := canonical(r.Version)
		if r.Prerelease && !pre || major != 0 && semver.Major(v) != fmt.Sprintf("v%d", major) {
			continue
		}
		if best == nil || semver.Compare(v, canonical(best.Version)) > 0 {
			best = &releases[i]
		}
	}
	return best
}

// IsNewer reports whether candidate is a later version than current. It is false
// when current is not a version (a development build, or Traefik not reachable).
func IsNewer(candidate, current string) bool {
	return semver.IsValid(canonical(current)) && semver.Compare(canonical(candidate), canonical(current)) > 0
}

func canonical(v string) string { return "v" + strings.TrimPrefix(strings.TrimSpace(v), "v") }
