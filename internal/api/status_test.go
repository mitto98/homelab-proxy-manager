package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/apply"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
	"github.com/mitto98/homelab-proxy-manager/internal/traefik"
)

// fakeTraefik serves a handcrafted Traefik API.
type fakeTraefik struct {
	mu      sync.Mutex
	version string
	routers []traefik.Router
	certs   []traefik.Certificate
	down    bool
	calls   []string
}

func (f *fakeTraefik) set(fn func(*fakeTraefik)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

func (f *fakeTraefik) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.URL.Path)
	if f.down {
		http.Error(w, "down", http.StatusBadGateway)
		return
	}
	w.Header().Set("X-Next-Page", "1")
	switch r.URL.Path {
	case "/api/version":
		fmt.Fprintf(w, `{"Version":%q,"Codename":"x"}`, f.version)
	case "/api/http/routers":
		json.NewEncoder(w).Encode(append([]traefik.Router{}, f.routers...))
	case "/api/certificates":
		json.NewEncoder(w).Encode(append([]traefik.Certificate{}, f.certs...))
	default:
		http.NotFound(w, r)
	}
}

// stampedApplier reports a chosen last-apply time instead of the real one.
type stampedApplier struct {
	*apply.Applier
	last time.Time
}

func (s *stampedApplier) LastApply() time.Time { return s.last }

type statusEnv struct {
	ts     *httptest.Server
	fake   *fakeTraefik
	client *http.Client
	data   string
	ap     *stampedApplier
	st     *store.Store
	port   *atomic.Int64 // the api_port the factory was last asked for
}

// newStatusEnv serves the API against a fake Traefik API. The fake is reached
// whatever the api_port setting says, as the factory ignores the port.
func newStatusEnv(t *testing.T, extra ...func(*store.Store) Option) *statusEnv {
	t.Helper()
	fake := &fakeTraefik{version: "3.7.19"}
	fakeSrv := httptest.NewServer(fake)
	t.Cleanup(fakeSrv.Close)

	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	data := filepath.Join(t.TempDir(), "data")
	real, err := apply.New(st, traefikNone{}, data)
	if err != nil {
		t.Fatal(err)
	}
	ap := &stampedApplier{Applier: real, last: time.Now().Add(-time.Hour)}
	port := &atomic.Int64{}
	opts := []Option{
		WithTraefikClient(func(p int) *traefik.Client { port.Store(int64(p)); return traefik.NewClient(fakeSrv.URL) })}
	for _, f := range extra {
		opts = append(opts, f(st))
	}
	h, err := New(st, ap, fstest.MapFS{"index.html": {Data: []byte("x")}}, opts...)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	return &statusEnv{ts: ts, fake: fake, client: signedIn(t, ts), data: data, ap: ap, st: st, port: port}
}

type traefikNone struct{}

func (traefikNone) Restart(context.Context) error { return nil }

func (e *statusEnv) createHost(t *testing.T, domain string, enabled bool) Host {
	t.Helper()
	res := do(t, e.client, "POST", e.ts.URL+"/api/hosts", hostBody(domain, "10.0.0.1", 8080, enabled))
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d", res.StatusCode)
	}
	return decodeHost(t, res)
}

func (e *statusEnv) hostStatus(t *testing.T, id int64) HostStatus {
	t.Helper()
	res := do(t, e.client, "GET", fmt.Sprintf("%s/api/hosts/%d/status", e.ts.URL, id), "")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status: %d", res.StatusCode)
	}
	var s HostStatus
	if err := json.NewDecoder(res.Body).Decode(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func routerNamed(id int64, kind, status string, errs ...string) traefik.Router {
	return traefik.Router{Name: fmt.Sprintf("host-%d-%s@file", id, kind), Provider: "file", Status: status, Errors: errs}
}

func TestHostStatusEndpoint(t *testing.T) {
	e := newStatusEnv(t)
	active := e.createHost(t, "ok.test", true)
	failed := e.createHost(t, "bad.test", true)
	off := e.createHost(t, "off.test", false)
	missing := e.createHost(t, "missing.test", true)
	e.fake.set(func(f *fakeTraefik) {
		f.routers = []traefik.Router{
			routerNamed(active.Id, "http", "enabled"),
			routerNamed(failed.Id, "http", "disabled", `middleware "nope@file" does not exist`),
			{Name: "api@internal", Provider: "internal", Status: "enabled"},
		}
	})

	check := func(id int64, state HostStatusState, msg string, applying bool) {
		t.Helper()
		got := e.hostStatus(t, id)
		if got.HostId != id || got.State != state || got.Message != msg || got.Applying != applying {
			t.Errorf("host %d = %+v, want %s %q applying=%v", id, got, state, msg, applying)
		}
	}
	check(active.Id, Active, "", false)
	check(failed.Id, Failed, `middleware "nope@file" does not exist`, false)
	check(off.Id, Disabled, traefik.MsgDisabled, false)
	check(missing.Id, Failed, traefik.MsgRouterNotLoaded, false)

	// A fresh apply turns "not loaded" into "applying".
	e.ap.last = time.Now()
	check(missing.Id, Active, traefik.MsgApplying, true)
	e.ap.last = time.Now().Add(-time.Hour)

	// Traefik's API down: unknown for enabled hosts, still disabled for the rest.
	e.fake.set(func(f *fakeTraefik) { f.down = true })
	check(active.Id, Unknown, traefik.MsgUnknown, false)
	check(failed.Id, Unknown, traefik.MsgUnknown, false)
	check(off.Id, Disabled, traefik.MsgDisabled, false)
}

func TestHostStatusUnknownHostIs404(t *testing.T) {
	e := newStatusEnv(t)
	res := do(t, e.client, "GET", e.ts.URL+"/api/hosts/999/status", "")
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d", res.StatusCode)
	}
	decodeError(t, res)
}

// The bulk endpoint costs one pass over Traefik however many hosts exist.
func TestBulkHostStatuses(t *testing.T) {
	e := newStatusEnv(t)
	var hosts []Host
	var routers []traefik.Router
	for i := range 5 {
		h := e.createHost(t, fmt.Sprintf("h%d.test", i), true)
		hosts = append(hosts, h)
		routers = append(routers, routerNamed(h.Id, "http", "enabled"))
	}
	e.fake.set(func(f *fakeTraefik) { f.routers = routers; f.calls = nil })

	res := do(t, e.client, "GET", e.ts.URL+"/api/hosts/status", "")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", res.StatusCode)
	}
	var got []HostStatus
	if err := json.NewDecoder(res.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if len(got) != len(hosts) {
		t.Fatalf("got %d statuses", len(got))
	}
	for i, s := range got {
		if s.HostId != hosts[i].Id || s.State != Active {
			t.Errorf("status %d = %+v", i, s)
		}
	}
	e.fake.mu.Lock()
	defer e.fake.mu.Unlock()
	if len(e.fake.calls) != 2 {
		t.Errorf("Traefik calls = %v, want one routers and one certificates request", e.fake.calls)
	}
}

func TestBulkWithNoHostsIsAnEmptyArray(t *testing.T) {
	e := newStatusEnv(t)
	res := do(t, e.client, "GET", e.ts.URL+"/api/hosts/status", "")
	var buf strings.Builder
	b := make([]byte, 64)
	n, _ := res.Body.Read(b)
	buf.Write(b[:n])
	if strings.TrimSpace(buf.String()) != "[]" {
		t.Errorf("body = %q", buf.String())
	}
}

func (e *statusEnv) systemStatus(t *testing.T) SystemStatus {
	t.Helper()
	res := do(t, e.client, "GET", e.ts.URL+"/api/system/status", "")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("system status: %d", res.StatusCode)
	}
	var s SystemStatus
	if err := json.NewDecoder(res.Body).Decode(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func codes(s SystemStatus) []string {
	var out []string
	for _, w := range s.Warnings {
		out = append(out, string(w.Code))
	}
	return out
}

func TestSystemStatus(t *testing.T) {
	e := newStatusEnv(t)

	s := e.systemStatus(t)
	if got := e.port.Load(); got != 8899 {
		t.Errorf("client built for port %d, want the api_port setting (default 8899)", got)
	}
	if !s.Traefik.Reachable || s.Traefik.Version != "3.7.19" || len(s.Warnings) != 0 {
		t.Fatalf("healthy = %+v", s)
	}

	// Outside the supported range.
	e.fake.set(func(f *fakeTraefik) { f.version = "2.11.0" })
	s = e.systemStatus(t)
	if !s.Traefik.Reachable || strings.Join(codes(s), ",") != "traefik_version" || !strings.Contains(s.Warnings[0].Message, "2.11.0") {
		t.Errorf("old version = %+v", s)
	}

	// Unreachable.
	e.fake.set(func(f *fakeTraefik) { f.down = true })
	s = e.systemStatus(t)
	if s.Traefik.Reachable || s.Traefik.Version != "" || strings.Join(codes(s), ",") != "traefik_unreachable" {
		t.Errorf("down = %+v", s)
	}
	e.fake.set(func(f *fakeTraefik) { f.down = false; f.version = "3.7.19" })

	// Stray files in the dynamic directory.
	dyn := filepath.Join(e.data, apply.DynamicDir)
	if err := os.MkdirAll(filepath.Join(dyn, "certs"), 0o750); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dyn, "panel.yml"), []byte("{}"), 0o640)
	if s = e.systemStatus(t); len(s.Warnings) != 0 {
		t.Errorf("panel.yml and certs/ must not warn: %+v", s)
	}
	os.WriteFile(filepath.Join(dyn, "broken.yml"), []byte("a: [\n"), 0o640)
	s = e.systemStatus(t)
	if strings.Join(codes(s), ",") != "stray_files" || !strings.Contains(s.Warnings[0].Message, "broken.yml") {
		t.Errorf("stray = %+v", s)
	}
}

// Traefik details must never reach the public status route.
func TestPublicStatusStaysMinimal(t *testing.T) {
	e := newStatusEnv(t)
	res := do(t, http.DefaultClient, "GET", e.ts.URL+"/api/status", "")
	var m map[string]any
	if err := json.NewDecoder(res.Body).Decode(&m); err != nil {
		t.Fatal(err)
	}
	if len(m) != 2 || m["setupRequired"] == nil || m["version"] == nil {
		t.Errorf("public status = %v, want only setupRequired and version", m)
	}
}

// The viewer role is enough for all three routes, and a session is required.
func TestStatusRoutesNeedASession(t *testing.T) {
	e := newStatusEnv(t)
	for _, p := range []string{"/api/hosts/status", "/api/hosts/1/status", "/api/system/status"} {
		if got := do(t, http.DefaultClient, "GET", e.ts.URL+p, "").StatusCode; got != http.StatusUnauthorized {
			t.Errorf("%s without a session: %d", p, got)
		}
		c := sessionFor(t, e.st, "viewer")
		req, _ := http.NewRequest("GET", e.ts.URL+p, nil)
		req.AddCookie(c)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
			t.Errorf("%s as viewer: %d", p, res.StatusCode)
		}
	}
}

// With the default client and nothing listening on the API port, everything keeps working.
func TestNoTraefikAtAll(t *testing.T) {
	ts, st := newServerAt(t, filepath.Join(t.TempDir(), "data"))
	c := signedIn(t, ts)
	// Point the API port at one nothing listens on.
	cur, err := st.GetSettings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cur.APIPort = 1
	if err := st.UpdateSettings(t.Context(), cur); err != nil {
		t.Fatal(err)
	}
	h := do(t, c, "POST", ts.URL+"/api/hosts", hostBody("x.test", "10.0.0.1", 80, true))
	host := decodeHost(t, h)

	res := do(t, c, "GET", fmt.Sprintf("%s/api/hosts/%d/status", ts.URL, host.Id), "")
	var hs HostStatus
	json.NewDecoder(res.Body).Decode(&hs)
	if res.StatusCode != 200 || hs.State != Unknown {
		t.Errorf("host status = %d %+v", res.StatusCode, hs)
	}
	res = do(t, c, "GET", ts.URL+"/api/system/status", "")
	var ss SystemStatus
	json.NewDecoder(res.Body).Decode(&ss)
	if res.StatusCode != 200 || ss.Traefik.Reachable {
		t.Errorf("system status = %d %+v", res.StatusCode, ss)
	}
}
