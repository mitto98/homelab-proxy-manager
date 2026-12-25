package api

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/store"
	"github.com/mitto98/homelab-proxy-manager/internal/update"
	"github.com/mitto98/homelab-proxy-manager/internal/version"
)

type fakeUpdates struct {
	state     update.State
	refreshed int
}

func (f *fakeUpdates) State() update.State { return f.state }
func (f *fakeUpdates) Refresh()            { f.refreshed++ }

func TestUpdates(t *testing.T) {
	old := version.Version
	version.Version = "0.1.0"
	t.Cleanup(func() { version.Version = old })

	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	fake := &fakeUpdates{state: update.State{
		CheckedAt: at,
		Panel:     []update.Release{{Version: "0.2.0", URL: "https://github.com/p"}},
		Traefik:   []update.Release{{Version: "4.0.0"}, {Version: "3.8.0", URL: "https://github.com/t"}, {Version: "3.7.19"}},
	}}
	e := newStatusEnv(t, func(*store.Store) Option { return WithUpdateChecker(fake, true) })
	get := func() Updates {
		t.Helper()
		res := do(t, e.client, "GET", e.ts.URL+"/api/system/updates", "")
		var u Updates
		if err := json.NewDecoder(res.Body).Decode(&u); err != nil || res.StatusCode != 200 {
			t.Fatalf("get: %d %v", res.StatusCode, err)
		}
		return u
	}

	u := get()
	if !u.Enabled || !u.TraefikBundled || u.CheckedAt == nil || !u.CheckedAt.Equal(at) || u.Error != "" {
		t.Errorf("defaults: %+v", u)
	}
	if want := (ComponentVersion{Current: "0.1.0", Latest: "0.2.0", UpdateAvailable: true, Url: "https://github.com/p"}); u.Panel != want {
		t.Errorf("panel = %+v, want %+v", u.Panel, want)
	}
	if want := (ComponentVersion{Current: "3.7.19", Latest: "3.8.0", UpdateAvailable: true, Url: "https://github.com/t"}); u.Traefik != want {
		t.Errorf("traefik = %+v, want %+v (never the next major version)", u.Traefik, want)
	}

	// Traefik down: no version to compare, so nothing is claimed.
	e.fake.set(func(f *fakeTraefik) { f.down = true })
	if u = get(); u.Traefik.Current != "" || u.Traefik.UpdateAvailable {
		t.Errorf("traefik down: %+v", u.Traefik)
	}
	e.fake.set(func(f *fakeTraefik) { f.down = false })

	fake.state.Err = errors.New("offline")
	if u = get(); u.Error != "offline" || !u.Panel.UpdateAvailable {
		t.Errorf("failed check: %+v, want the error next to what is already known", u)
	}

	// The first apply writes every file; get it out of the way, as main does.
	if err := e.ap.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Off: the cached answer is not shown any more, the versions in use still are.
	res := do(t, e.client, "PUT", e.ts.URL+"/api/system/updates", `{"enabled":false}`)
	if res.StatusCode != 200 || res.Header.Get("X-Traefik-Restarted") != "false" || fake.refreshed != 1 {
		t.Fatalf("turn off: %d, restarted %q, refreshed %d", res.StatusCode, res.Header.Get("X-Traefik-Restarted"), fake.refreshed)
	}
	if u = get(); u.Enabled || u.CheckedAt != nil || u.Error != "" || u.Panel != (ComponentVersion{Current: "0.1.0"}) || u.Traefik != (ComponentVersion{Current: "3.7.19"}) {
		t.Errorf("off: %+v", u)
	}

	// Another settings form does not turn it back on.
	do(t, e.client, "PUT", e.ts.URL+"/api/settings/logs", `{"traefikLogLevel":"INFO","accessLog":false}`)
	do(t, e.client, "PUT", e.ts.URL+"/api/settings", `{"defaultAcmeEmail":"","defaultResolverId":null}`)
	if get().Enabled {
		t.Error("saving other settings turned the update check back on")
	}
}
