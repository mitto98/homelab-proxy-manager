package api

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/traefiktest"
)

// These tests run the status endpoints against a real, pinned Traefik (see
// internal/traefiktest). They skip when the binary cannot be obtained and fail
// with HPM_REQUIRE_TRAEFIK=1.

// statusWithTraefik serves the Panel on the harness's data directory with its
// api_port setting pointing at the harness's Traefik API.
func statusWithTraefik(t *testing.T, tr *traefiktest.Traefik) (*httptest.Server, *http.Client, func(model.Host) model.Host) {
	t.Helper()
	ts, st := newServerAt(t, filepath.Dir(tr.DynamicDir()))
	cur, err := st.GetSettings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cur.APIPort = tr.APIPort()
	if err := st.UpdateSettings(t.Context(), cur); err != nil {
		t.Fatal(err)
	}
	// Hosts stored without going through the pipeline: no router is generated
	// for them, so a test can write that router by hand.
	store := func(h model.Host) model.Host {
		out, err := st.CreateHost(t.Context(), h)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	return ts, signedIn(t, ts), store
}

// unusedPort returns a loopback port nothing listens on right now.
func unusedPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func waitHostState(t *testing.T, tr *traefiktest.Traefik, ts *httptest.Server, c *http.Client, id int64, want HostStatusState) HostStatus {
	t.Helper()
	deadline := time.Now().Add(reloadTimeout)
	for {
		res := do(t, c, "GET", fmt.Sprintf("%s/api/hosts/%d/status", ts.URL, id), "")
		var s HostStatus
		if err := json.NewDecoder(res.Body).Decode(&s); err != nil {
			t.Fatal(err)
		}
		if s.State == want {
			return s
		}
		if time.Now().After(deadline) {
			t.Fatalf("host %d: state %q (%q), want %q\ntraefik output:\n%s", id, s.State, s.Message, want, tr.Output())
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func TestHostStatusAgainstRealTraefik(t *testing.T) {
	t.Parallel()
	tr := traefiktest.Start(t, panelNames)
	ts, c, storeHost := statusWithTraefik(t, tr)
	_, up, upPort := upstream(t, "ok")

	// A healthy host created through the API becomes active.
	res := do(t, c, "POST", ts.URL+"/api/hosts", hostBody("ok.test", up, upPort, true))
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d", res.StatusCode)
	}
	healthy := decodeHost(t, res)
	waitHostState(t, tr, ts, c, healthy.Id, Active)

	// A disabled host has no router and is "disabled", not failed.
	res = do(t, c, "POST", ts.URL+"/api/hosts", hostBody("off.test", up, upPort, false))
	off := decodeHost(t, res)
	if s := waitHostState(t, tr, ts, c, off.Id, Disabled); s.Applying {
		t.Errorf("disabled host reports applying: %+v", s)
	}

	// A host whose router Traefik rejects (it names a middleware that does not
	// exist) is failed, with Traefik's own error text.
	bad := storeHost(model.Host{Kind: model.KindProxy, Enabled: true, Domains: []string{"bad.test"},
		UpstreamScheme: "http", UpstreamHost: "127.0.0.1", UpstreamPort: 1, EntrypointIDs: []int64{1}})
	tr.WriteDynamic("zz-bad", fmt.Sprintf(`http:
  routers:
    host-%d-ep-1-http:
      rule: Host(`+"`bad.test`"+`)
      entryPoints: [ep-1-web]
      service: svc-bad
      middlewares: [nope]
  services:
    svc-bad:
      loadBalancer:
        servers:
          - url: http://127.0.0.1:1
`, bad.ID))
	s := waitHostState(t, tr, ts, c, bad.ID, Failed)
	if !strings.Contains(s.Message, `middleware "nope@file" does not exist`) {
		t.Errorf("message = %q, want Traefik's own error", s.Message)
	}

	// A stored host whose router never appears: failed "router not loaded"
	// once the applying window is over. The test Panel's last apply was just
	// now, so first it is "applying".
	ghost := storeHost(model.Host{Kind: model.KindProxy, Enabled: true, Domains: []string{"ghost.test"},
		UpstreamScheme: "http", UpstreamHost: "127.0.0.1", UpstreamPort: 1, EntrypointIDs: []int64{1}})
	got := do(t, c, "GET", fmt.Sprintf("%s/api/hosts/%d/status", ts.URL, ghost.ID), "")
	var gs HostStatus
	json.NewDecoder(got.Body).Decode(&gs)
	if gs.State != Active || !gs.Applying {
		t.Errorf("right after an apply a missing router is applying: %+v", gs)
	}

	// The bulk endpoint agrees and was one pass.
	res = do(t, c, "GET", ts.URL+"/api/hosts/status", "")
	var all []HostStatus
	if err := json.NewDecoder(res.Body).Decode(&all); err != nil {
		t.Fatal(err)
	}
	byID := map[int64]HostStatus{}
	for _, h := range all {
		byID[h.HostId] = h
	}
	if byID[healthy.Id].State != Active || byID[off.Id].State != Disabled || byID[bad.ID].State != Failed {
		t.Errorf("bulk = %+v", all)
	}
}

func TestSystemStatusAgainstRealTraefik(t *testing.T) {
	t.Parallel()
	tr := traefiktest.Start(t, panelNames)
	ts, c, _ := statusWithTraefik(t, tr)

	get := func() SystemStatus {
		res := do(t, c, "GET", ts.URL+"/api/system/status", "")
		var s SystemStatus
		if err := json.NewDecoder(res.Body).Decode(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := get()
	if !s.Traefik.Reachable || s.Traefik.Version != traefiktest.Version || len(s.Warnings) != 0 {
		t.Fatalf("status = %+v, want reachable %s with no warnings", s, traefiktest.Version)
	}

	// A stray file next to panel.yml raises the warning.
	tr.WriteDynamic("manual", "{}")
	s = get()
	if strings.Join(codes(s), ",") != "stray_files" || !strings.Contains(s.Warnings[0].Message, "manual.yml") {
		t.Errorf("with a stray file: %+v", s)
	}
	tr.RemoveDynamic("manual")
	if s = get(); len(s.Warnings) != 0 {
		t.Errorf("after removing it: %+v", s)
	}
}

// With nothing listening on the API port the Panel says "unknown" and
// "unreachable", it does not report every host as failed.
func TestStatusWithUnreachableTraefikAPI(t *testing.T) {
	t.Parallel()
	tr := traefiktest.Start(t, panelNames)
	ts, st := newServerAt(t, filepath.Dir(tr.DynamicDir()))
	c := signedIn(t, ts)
	cur, _ := st.GetSettings(t.Context())
	cur.APIPort = unusedPort(t)
	if err := st.UpdateSettings(t.Context(), cur); err != nil {
		t.Fatal(err)
	}
	_, up, upPort := upstream(t, "x")
	host := decodeHost(t, do(t, c, "POST", ts.URL+"/api/hosts", hostBody("u.test", up, upPort, true)))

	res := do(t, c, "GET", fmt.Sprintf("%s/api/hosts/%d/status", ts.URL, host.Id), "")
	var hs HostStatus
	json.NewDecoder(res.Body).Decode(&hs)
	if hs.State != Unknown {
		t.Errorf("host status = %+v, want unknown", hs)
	}
	res = do(t, c, "GET", ts.URL+"/api/system/status", "")
	var ss SystemStatus
	json.NewDecoder(res.Body).Decode(&ss)
	if ss.Traefik.Reachable || strings.Join(codes(ss), ",") != "traefik_unreachable" {
		t.Errorf("system status = %+v", ss)
	}
}
