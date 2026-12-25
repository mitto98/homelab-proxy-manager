package update

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNewest(t *testing.T) {
	rel := func(vs ...string) []Release {
		var out []Release
		for _, v := range vs {
			out = append(out, Release{Version: v, Prerelease: strings.Contains(v, "-")})
		}
		return out
	}
	for _, tc := range []struct {
		name, current string
		releases      []Release
		major         int
		want          string
		newer         bool
	}{
		{"newer patch", "3.7.19", rel("3.7.20", "3.7.19"), 3, "3.7.20", true},
		{"backport published last", "3.7.19", rel("2.11.40", "3.8.0", "3.7.20"), 3, "3.8.0", true},
		{"next major is left out", "3.7.19", rel("4.0.0", "3.7.19"), 3, "3.7.19", false},
		{"stable ignores prereleases", "3.7.19", rel("3.8.0-rc.1", "3.7.19"), 3, "3.7.19", false},
		{"prerelease sees prereleases, compared as numbers", "0.0.2-rc.9", rel("0.0.2-rc.9", "0.0.2-rc.10"), 0, "0.0.2-rc.10", true},
		{"prerelease sees its final release", "0.0.2-rc.4", rel("0.0.2", "0.0.2-rc.4"), 0, "0.0.2", true},
		{"installed is newer than published", "0.2.0", rel("0.1.0"), 0, "0.1.0", false},
		{"development build", "dev", rel("0.1.0"), 0, "0.1.0", false},
		{"unknown installed version", "", rel("3.8.0"), 3, "3.8.0", false},
		{"nothing published", "0.1.0", nil, 0, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Newest(tc.current, tc.releases, tc.major)
			if got == nil {
				if tc.want != "" {
					t.Fatalf("got none, want %s", tc.want)
				}
				return
			}
			if got.Version != tc.want || IsNewer(got.Version, tc.current) != tc.newer {
				t.Fatalf("got %s (newer %v), want %s (newer %v)", got.Version, IsNewer(got.Version, tc.current), tc.want, tc.newer)
			}
		})
	}
}

// github is a fake API. When failTraefik is set, Traefik's list answers 403, as
// GitHub does past its rate limit.
type github struct {
	requests    atomic.Int32
	failTraefik atomic.Bool
}

func (g *github) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.requests.Add(1)
	switch r.URL.Path {
	case "/repos/" + PanelRepo + "/releases":
		w.Write([]byte(`[{"tag_name":"v0.2.0-rc.1","prerelease":true},{"tag_name":"nightly"},{"tag_name":"v0.1.0","html_url":"javascript:alert(1)"}]`))
	case "/repos/" + TraefikRepo + "/releases":
		if g.failTraefik.Load() {
			http.Error(w, "rate limited", http.StatusForbidden)
			return
		}
		w.Write([]byte(`[{"tag_name":"v3.8.0"},{"tag_name":"v3.9.0","draft":true}]`))
	default:
		http.NotFound(w, r)
	}
}

func TestStep(t *testing.T) {
	gh := &github{}
	ts := httptest.NewServer(gh)
	defer ts.Close()
	on := false
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c := New(ts.URL, func(context.Context) (bool, error) { return on, nil })
	c.now = func() time.Time { return now }
	ctx := context.Background()

	c.step(ctx)
	if n := gh.requests.Load(); n != 0 {
		t.Fatalf("%d requests while off, want none", n)
	}

	on = true
	gh.failTraefik.Store(true)
	if wait := c.step(ctx); wait != RetryInterval {
		t.Errorf("wait after a failure = %v, want %v", wait, RetryInterval)
	}
	s := c.State()
	if s.Err == nil || !strings.Contains(s.Err.Error(), TraefikRepo) || !s.CheckedAt.IsZero() {
		t.Errorf("after a failure: err %v, checked at %v", s.Err, s.CheckedAt)
	}
	if len(s.Panel) != 2 || s.Panel[1] != (Release{Version: "0.1.0", URL: "https://github.com/" + PanelRepo + "/releases/tag/v0.1.0"}) {
		t.Errorf("panel releases = %+v: want the list that worked, without the bad tag, with our own link", s.Panel)
	}

	c.step(ctx)
	if n := gh.requests.Load(); n != 2 {
		t.Errorf("%d requests, want 2: a kick before the next check is due must not ask again", n)
	}

	now = now.Add(RetryInterval)
	gh.failTraefik.Store(false)
	if wait := c.step(ctx); wait != Interval {
		t.Errorf("wait after success = %v, want %v", wait, Interval)
	}
	s = c.State()
	if s.Err != nil || !s.CheckedAt.Equal(now) || len(s.Traefik) != 1 || s.Traefik[0].Version != "3.8.0" {
		t.Errorf("after success: %+v", s)
	}

	now = now.Add(Interval)
	gh.failTraefik.Store(true)
	c.step(ctx)
	if s = c.State(); s.Err == nil || len(s.Traefik) != 1 {
		t.Errorf("a failed check must keep what is known: %+v", s)
	}
}

func TestRunChecksWhenTurnedOnAndStops(t *testing.T) {
	gh := &github{}
	ts := httptest.NewServer(gh)
	defer ts.Close()
	var on atomic.Bool
	c := New(ts.URL, func(context.Context) (bool, error) { return on.Load(), nil })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); c.Run(ctx) }()

	on.Store(true)
	c.Refresh()
	for deadline := time.Now().Add(5 * time.Second); c.State().CheckedAt.IsZero(); {
		if time.Now().After(deadline) {
			t.Fatal("no check after the setting was turned on")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop")
	}
}
