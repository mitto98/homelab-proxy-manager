package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/store"
	"github.com/mitto98/homelab-proxy-manager/internal/traefikupdate"
	"github.com/mitto98/homelab-proxy-manager/internal/update"
)

// fakeUpdater is a TraefikUpdater: a successful Update or Revert moves the
// status to the running phase, as the real one does before it returns.
type fakeUpdater struct {
	mu        sync.Mutex
	status    traefikupdate.Status
	updateErr error
	revertErr error
	updates   []string
	reverts   int
}

func (f *fakeUpdater) Status() traefikupdate.Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status
}

func (f *fakeUpdater) Update(_ context.Context, version string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updates = append(f.updates, version)
	if f.updateErr != nil {
		return f.updateErr
	}
	f.status = traefikupdate.Status{Phase: traefikupdate.Downloading, Action: traefikupdate.ActionUpdate, From: "3.7.19", To: version}
	return nil
}

func (f *fakeUpdater) Revert() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reverts++
	if f.revertErr != nil {
		return f.revertErr
	}
	f.status = traefikupdate.Status{Phase: traefikupdate.Restarting, Action: traefikupdate.ActionRevert, From: f.status.RevertFrom, To: f.status.RevertTo}
	return nil
}

func (f *fakeUpdater) set(fn func(*fakeUpdater)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

func (f *fakeUpdater) calls() (updates []string, reverts int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.updates...), f.reverts
}

func idleUpdater() *fakeUpdater {
	return &fakeUpdater{status: traefikupdate.Status{Phase: traefikupdate.Idle, Action: traefikupdate.ActionUpdate}}
}

// revertableUpdater is after a successful update from 3.6.0 to the running 3.7.19.
func revertableUpdater() *fakeUpdater {
	return &fakeUpdater{status: traefikupdate.Status{
		Phase: traefikupdate.Done, Action: traefikupdate.ActionUpdate, From: "3.6.0", To: "3.7.19",
		RevertTo: "3.6.0", RevertFrom: "3.7.19",
	}}
}

func offering(versions ...string) *fakeUpdates {
	f := &fakeUpdates{}
	for _, v := range versions {
		f.state.Traefik = append(f.state.Traefik, update.Release{Version: v, URL: "https://github.com/t"})
	}
	return f
}

// newUpdateEnv is a status environment (Traefik answers 3.7.19) with the given
// updater and release checker; either may be nil.
func newUpdateEnv(t *testing.T, u *fakeUpdater, checker *fakeUpdates) *statusEnv {
	t.Helper()
	var extra []func(*store.Store) Option
	if u != nil {
		extra = append(extra, func(*store.Store) Option { return WithTraefikUpdater(u) })
	}
	if checker != nil {
		extra = append(extra, func(*store.Store) Option { return WithUpdateChecker(checker, false) })
	}
	return newStatusEnv(t, extra...)
}

const (
	traefikUpdatePath = "/api/system/traefik-update"
	traefikRevertPath = "/api/system/traefik-update/revert"
)

func decodeTraefikUpdate(t *testing.T, res *http.Response) TraefikUpdate {
	t.Helper()
	// Decode into a map first: every field is required, also when empty.
	var raw map[string]any
	if err := json.NewDecoder(res.Body).Decode(&raw); err != nil {
		t.Fatalf("decode: %d %v", res.StatusCode, err)
	}
	for _, k := range []string{"supported", "phase", "action", "from", "to", "error", "revertTo"} {
		if _, ok := raw[k]; !ok {
			t.Fatalf("%d: field %q missing in %v", res.StatusCode, k, raw)
		}
	}
	b, _ := json.Marshal(raw)
	var out TraefikUpdate
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func getTraefikUpdate(t *testing.T, e *statusEnv) TraefikUpdate {
	t.Helper()
	res := do(t, e.client, "GET", e.ts.URL+traefikUpdatePath, "")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("get: %d", res.StatusCode)
	}
	return decodeTraefikUpdate(t, res)
}

func postUpdate(t *testing.T, e *statusEnv, version string) *http.Response {
	t.Helper()
	return do(t, e.client, "POST", e.ts.URL+traefikUpdatePath, fmt.Sprintf(`{"version":%q}`, version))
}

func postRevert(t *testing.T, e *statusEnv) *http.Response {
	t.Helper()
	return do(t, e.client, "POST", e.ts.URL+traefikRevertPath, "")
}

// wantConflict checks a 409 with a message for people.
func wantConflict(t *testing.T, res *http.Response) string {
	t.Helper()
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("status = %d, want 409", res.StatusCode)
	}
	msg := decodeError(t, res).Error
	if strings.Contains(msg, "not implemented") {
		t.Errorf("message %q", msg)
	}
	return msg
}

func TestTraefikUpdateGetWithoutUpdater(t *testing.T) {
	e := newUpdateEnv(t, nil, offering("3.8.0"))
	want := TraefikUpdate{Supported: false, Phase: UpdateIdle, Action: ActionUpdate}
	if got := getTraefikUpdate(t, e); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestTraefikUpdateGetReportsStatus(t *testing.T) {
	u := idleUpdater()
	e := newUpdateEnv(t, u, nil)
	for _, tc := range []struct {
		status traefikupdate.Status
		want   TraefikUpdate
	}{
		{u.status, TraefikUpdate{Phase: UpdateIdle, Action: ActionUpdate}},
		{
			traefikupdate.Status{Phase: traefikupdate.Downloading, Action: traefikupdate.ActionUpdate, From: "3.7.19", To: "3.8.0"},
			TraefikUpdate{Phase: UpdateDownloading, Action: ActionUpdate, From: "3.7.19", To: "3.8.0"},
		},
		{
			traefikupdate.Status{Phase: traefikupdate.Verifying, Action: traefikupdate.ActionUpdate, From: "3.7.19", To: "3.8.0"},
			TraefikUpdate{Phase: UpdateVerifying, Action: ActionUpdate, From: "3.7.19", To: "3.8.0"},
		},
		{
			traefikupdate.Status{Phase: traefikupdate.Restarting, Action: traefikupdate.ActionRevert, From: "3.8.0", To: "3.7.19"},
			TraefikUpdate{Phase: UpdateRestarting, Action: ActionRevert, From: "3.8.0", To: "3.7.19"},
		},
		{
			traefikupdate.Status{Phase: traefikupdate.RollingBack, Action: traefikupdate.ActionUpdate, From: "3.7.19", To: "3.8.0"},
			TraefikUpdate{Phase: UpdateRollingBack, Action: ActionUpdate, From: "3.7.19", To: "3.8.0"},
		},
		{
			traefikupdate.Status{Phase: traefikupdate.Failed, Action: traefikupdate.ActionUpdate, From: "3.7.19", To: "3.8.0", Error: "the checksum differs"},
			TraefikUpdate{Phase: UpdateFailed, Action: ActionUpdate, From: "3.7.19", To: "3.8.0", Error: "the checksum differs"},
		},
	} {
		u.set(func(f *fakeUpdater) { f.status = tc.status })
		tc.want.Supported = true
		if got := getTraefikUpdate(t, e); got != tc.want {
			t.Errorf("%s: got %+v, want %+v", tc.status.Phase, got, tc.want)
		}
	}
}

func TestTraefikUpdateGetRevertTo(t *testing.T) {
	u := revertableUpdater()
	e := newUpdateEnv(t, u, nil)
	if got := getTraefikUpdate(t, e); got.RevertTo != "3.6.0" || got.Phase != UpdateDone {
		t.Errorf("running version is RevertFrom: %+v", got)
	}
	// The administrator installed another Traefik since.
	e.fake.set(func(f *fakeTraefik) { f.version = "3.9.0" })
	if got := getTraefikUpdate(t, e); got.RevertTo != "" || !got.Supported || got.Phase != UpdateDone || got.To != "3.7.19" {
		t.Errorf("another version runs: %+v, want only revertTo hidden", got)
	}
	e.fake.set(func(f *fakeTraefik) { f.down = true })
	if got := getTraefikUpdate(t, e); got.RevertTo != "3.6.0" {
		t.Errorf("Traefik unreachable: %+v, want revertTo kept", got)
	}
}

func TestTraefikUpdateStart(t *testing.T) {
	u := idleUpdater()
	e := newUpdateEnv(t, u, offering("4.0.0", "3.8.0", "3.7.19"))
	res := postUpdate(t, e, "3.8.0")
	if res.StatusCode != http.StatusAccepted {
		t.Fatalf("start: %d", res.StatusCode)
	}
	if h := res.Header.Get("X-Traefik-Restarted"); h != "false" {
		t.Errorf("X-Traefik-Restarted = %q", h)
	}
	want := TraefikUpdate{Supported: true, Phase: UpdateDownloading, Action: ActionUpdate, From: "3.7.19", To: "3.8.0"}
	if got := decodeTraefikUpdate(t, res); got != want {
		t.Errorf("body = %+v, want %+v (the state after starting)", got, want)
	}
	if got, _ := u.calls(); len(got) != 1 || got[0] != "3.8.0" {
		t.Errorf("Update calls = %q", got)
	}
}

func TestTraefikUpdateStartWithoutUpdater(t *testing.T) {
	e := newUpdateEnv(t, nil, offering("3.8.0"))
	wantConflict(t, postUpdate(t, e, "3.8.0"))
}

func TestTraefikUpdateStartRefusedWithoutCallingUpdate(t *testing.T) {
	for _, tc := range []struct {
		name    string
		checker *fakeUpdates
		version string
	}{
		{"older than offered", offering("3.8.0"), "3.7.20"},
		{"newer than offered", offering("3.8.0"), "3.8.1"},
		{"next major", offering("4.0.0", "3.8.0"), "4.0.0"},
		{"leading v", offering("3.8.0"), "v3.8.0"},
		{"nothing newer: the running one", offering("3.7.19"), "3.7.19"},
		{"nothing newer: only older", offering("3.6.0"), "3.6.0"},
		{"only the next major", offering("4.0.0"), "4.0.0"},
		{"no releases known", offering(), "3.8.0"},
		{"no checker", nil, "3.8.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := idleUpdater()
			e := newUpdateEnv(t, u, tc.checker)
			wantConflict(t, postUpdate(t, e, tc.version))
			if got, _ := u.calls(); len(got) != 0 {
				t.Errorf("Update called with %q", got)
			}
		})
	}
}

func TestTraefikUpdateStartWhileCheckIsOff(t *testing.T) {
	u := idleUpdater()
	e := newUpdateEnv(t, u, offering("3.8.0"))
	if err := e.ap.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	if res := do(t, e.client, "PUT", e.ts.URL+"/api/system/updates", `{"enabled":false}`); res.StatusCode != 200 {
		t.Fatalf("turn off: %d", res.StatusCode)
	}
	wantConflict(t, postUpdate(t, e, "3.8.0"))
	if got, _ := u.calls(); len(got) != 0 {
		t.Errorf("Update called with %q", got)
	}
}

func TestTraefikUpdateStartWhileTraefikIsUnreachable(t *testing.T) {
	u := idleUpdater()
	u.updateErr = traefikupdate.ErrUnreachable
	e := newUpdateEnv(t, u, offering("3.8.0"))
	e.fake.set(func(f *fakeTraefik) { f.down = true })
	wantConflict(t, postUpdate(t, e, "3.8.0"))
}

func TestTraefikUpdateStartEngineErrors(t *testing.T) {
	for _, base := range []error{traefikupdate.ErrBusy, traefikupdate.ErrVersion, traefikupdate.ErrUnreachable} {
		for _, err := range []error{base, fmt.Errorf("engine detail: %w", base)} {
			u := idleUpdater()
			u.updateErr = err
			e := newUpdateEnv(t, u, offering("3.8.0"))
			wantConflict(t, postUpdate(t, e, "3.8.0"))
			if got, _ := u.calls(); len(got) != 1 {
				t.Errorf("%v: Update calls = %q", err, got)
			}
		}
	}
}

func TestTraefikUpdateStartUnknownError(t *testing.T) {
	u := idleUpdater()
	u.updateErr = errors.New("disk on fire")
	e := newUpdateEnv(t, u, offering("3.8.0"))
	if res := postUpdate(t, e, "3.8.0"); res.StatusCode != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", res.StatusCode)
	}
	if got, _ := u.calls(); len(got) != 1 {
		t.Errorf("Update calls = %q", got)
	}
}

func TestTraefikRevert(t *testing.T) {
	u := revertableUpdater()
	e := newUpdateEnv(t, u, nil)
	res := postRevert(t, e)
	if res.StatusCode != http.StatusAccepted {
		t.Fatalf("revert: %d", res.StatusCode)
	}
	if h := res.Header.Get("X-Traefik-Restarted"); h != "false" {
		t.Errorf("X-Traefik-Restarted = %q", h)
	}
	want := TraefikUpdate{Supported: true, Phase: UpdateRestarting, Action: ActionRevert, From: "3.7.19", To: "3.6.0"}
	if got := decodeTraefikUpdate(t, res); got != want {
		t.Errorf("body = %+v, want %+v (the state after starting)", got, want)
	}
	if _, n := u.calls(); n != 1 {
		t.Errorf("Revert calls = %d", n)
	}
}

func TestTraefikRevertWhileUnreachable(t *testing.T) {
	u := revertableUpdater()
	e := newUpdateEnv(t, u, nil)
	e.fake.set(func(f *fakeTraefik) { f.down = true })
	if res := postRevert(t, e); res.StatusCode != http.StatusAccepted {
		t.Fatalf("revert: %d, want 202", res.StatusCode)
	}
	if _, n := u.calls(); n != 1 {
		t.Errorf("Revert calls = %d", n)
	}
}

func TestTraefikRevertWithoutUpdater(t *testing.T) {
	e := newUpdateEnv(t, nil, nil)
	wantConflict(t, postRevert(t, e))
}

func TestTraefikRevertOfHiddenTarget(t *testing.T) {
	u := revertableUpdater()
	e := newUpdateEnv(t, u, nil)
	e.fake.set(func(f *fakeTraefik) { f.version = "3.9.0" })
	wantConflict(t, postRevert(t, e))
	if _, n := u.calls(); n != 0 {
		t.Errorf("Revert calls = %d, want none", n)
	}
}

func TestTraefikRevertNothingToRevert(t *testing.T) {
	u := idleUpdater()
	u.revertErr = traefikupdate.ErrNothingToRevert
	e := newUpdateEnv(t, u, nil)
	wantConflict(t, postRevert(t, e))
}

func TestTraefikRevertEngineErrors(t *testing.T) {
	for _, base := range []error{traefikupdate.ErrBusy, traefikupdate.ErrNothingToRevert} {
		for _, err := range []error{base, fmt.Errorf("engine detail: %w", base)} {
			u := revertableUpdater()
			u.revertErr = err
			e := newUpdateEnv(t, u, nil)
			wantConflict(t, postRevert(t, e))
			if _, n := u.calls(); n != 1 {
				t.Errorf("%v: Revert calls = %d", err, n)
			}
		}
	}
}

func TestTraefikRevertUnknownError(t *testing.T) {
	u := revertableUpdater()
	u.revertErr = errors.New("disk on fire")
	e := newUpdateEnv(t, u, nil)
	if res := postRevert(t, e); res.StatusCode != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", res.StatusCode)
	}
	if _, n := u.calls(); n != 1 {
		t.Errorf("Revert calls = %d", n)
	}
}

func TestTraefikUpdateViewerOnlyReads(t *testing.T) {
	u := revertableUpdater()
	e := newUpdateEnv(t, u, offering("3.8.0"))
	viewer := &http.Client{Jar: viewerJar(t, e.ts, sessionFor(t, e.st, "viewer"))}
	res := do(t, viewer, "GET", e.ts.URL+traefikUpdatePath, "")
	if res.StatusCode != 200 {
		t.Fatalf("viewer GET: %d", res.StatusCode)
	}
	if got := decodeTraefikUpdate(t, res); !got.Supported || got.RevertTo != "3.6.0" {
		t.Errorf("viewer GET: %+v", got)
	}
	if res := do(t, viewer, "POST", e.ts.URL+traefikUpdatePath, `{"version":"3.8.0"}`); res.StatusCode != 403 {
		t.Errorf("viewer POST: %d", res.StatusCode)
	}
	if res := do(t, viewer, "POST", e.ts.URL+traefikRevertPath, ""); res.StatusCode != 403 {
		t.Errorf("viewer revert: %d", res.StatusCode)
	}
	if updates, reverts := u.calls(); len(updates) != 0 || reverts != 0 {
		t.Errorf("viewer reached the updater: %q %d", updates, reverts)
	}
}

// While a job runs the target of a revert is hidden and Traefik may not answer;
// the message must still be about the running job.
func TestTraefikUpdateWhileRunningSaysSo(t *testing.T) {
	for _, phase := range []traefikupdate.Phase{traefikupdate.Downloading, traefikupdate.Restarting, traefikupdate.RollingBack} {
		u := idleUpdater()
		e := newUpdateEnv(t, u, offering("3.8.0"))
		u.set(func(f *fakeUpdater) { f.status.Phase = phase })
		e.fake.set(func(f *fakeTraefik) { f.down = true })
		for _, res := range []*http.Response{postUpdate(t, e, "3.8.0"), postRevert(t, e)} {
			if msg := wantConflict(t, res); msg != msgBusy {
				t.Errorf("%s: message %q, want %q", phase, msg, msgBusy)
			}
		}
	}
}
