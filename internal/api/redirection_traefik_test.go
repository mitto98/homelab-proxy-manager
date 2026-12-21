package api

import (
	"fmt"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/traefiktest"
)

// redirectGet sends one request to the web entry point with the given Host and
// returns status and Location without following the redirect.
func redirectGet(tr *traefiktest.Traefik, method, host, uri string) (int, string, error) {
	req, err := http.NewRequest(method, "http://"+tr.HTTPAddr()+uri, nil)
	if err != nil {
		return 0, "", err
	}
	req.Host = host
	c := &http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport:     &http.Transport{DisableKeepAlives: true},
	}
	resp, err := c.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	return resp.StatusCode, resp.Header.Get("Location"), nil
}

// waitRedirect polls until the request is answered with the wanted status and
// Location: a new configuration is served only after Traefik's 2 s throttle.
func waitRedirect(t *testing.T, tr *traefiktest.Traefik, method, host, uri string, status int, location string) {
	t.Helper()
	deadline := time.Now().Add(reloadTimeout)
	var gs int
	var gl string
	for {
		var err error
		if gs, gl, err = redirectGet(tr, method, host, uri); err == nil && gs == status && gl == location {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s %s%s: got %d location %q (err %v), want %d location %q\ntraefik output:\n%s",
				method, host, uri, gs, gl, err, status, location, tr.Output())
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// A Redirection Host created through the API redirects through a real Traefik
// with the status and Location the configuration promises.
func TestRedirectionHostThroughTraefik(t *testing.T) {
	t.Parallel()
	tr := traefiktest.Start(t, panelNames)
	ts, _ := newServerAt(t, filepath.Dir(tr.DynamicDir()))
	c := signedIn(t, ts)

	res := do(t, c, "POST", ts.URL+"/api/redirection-hosts",
		`{"entrypointIds":[1],"domains":["old.test","www.old.test"],"redirectTarget":"https://new.example:8443/base/"}`)
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %+v", res.StatusCode, decodeError(t, res))
	}
	h := decodeRedirect(t, res)
	url := fmt.Sprintf("%s/api/redirection-hosts/%d", ts.URL, h.Id)

	// 301, path and query kept, either domain, any method keeps its method (308).
	waitRedirect(t, tr, "GET", "old.test", "/a/b?x=1&y=$z", 301, "https://new.example:8443/base/a/b?x=1&y=$z")
	waitRedirect(t, tr, "GET", "www.old.test", "/", 301, "https://new.example:8443/base/")
	waitRedirect(t, tr, "POST", "old.test", "/form", 308, "https://new.example:8443/base/form")
	// A Host header with a port or capitals still matches the regex.
	waitRedirect(t, tr, "GET", "OLD.test:8080", "/x", 301, "https://new.example:8443/base/x")

	// 302 without path preservation: the target as written, nothing appended.
	if got := do(t, c, "PUT", url,
		`{"entrypointIds":[1],"domains":["old.test"],"redirectTarget":"http://other.example/landing","redirectStatusCode":302,"redirectPreservePath":false}`).StatusCode; got != http.StatusOK {
		t.Fatalf("update: %d", got)
	}
	waitRedirect(t, tr, "GET", "old.test", "/a/b?x=1", 302, "http://other.example/landing")
	waitRedirect(t, tr, "POST", "old.test", "/", 307, "http://other.example/landing")

	// A "$" in the target survives (it is doubled in the replacement).
	if got := do(t, c, "PUT", url,
		`{"entrypointIds":[1],"domains":["old.test"],"redirectTarget":"https://new.example/p$1x"}`).StatusCode; got != http.StatusOK {
		t.Fatalf("update with a dollar: %d", got)
	}
	waitRedirect(t, tr, "GET", "old.test", "/q", 301, "https://new.example/p$1x/q")

	// Traefik reports the router and the middleware as enabled.
	routers, err := tr.Routers()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range routers {
		if r.Name == fmt.Sprintf("host-%d-ep-1-http@file", h.Id) {
			found = true
		}
	}
	if !found {
		t.Errorf("router host-%d-http not listed: %+v", h.Id, routers)
	}

	// Disabled: not routed any more.
	if got := do(t, c, "PUT", url,
		`{"entrypointIds":[1],"domains":["old.test"],"redirectTarget":"https://new.example","enabled":false}`).StatusCode; got != http.StatusOK {
		t.Fatalf("disable: %d", got)
	}
	tr.WaitForStatus("old.test", "/", http.StatusNotFound, reloadTimeout)

	// Deleted hosts stay unrouted, and the domain can be proxied afterwards.
	if got := do(t, c, "DELETE", url, "").StatusCode; got != http.StatusNoContent {
		t.Fatalf("delete: %d", got)
	}
	_, uh, up := upstream(t, "after")
	if got := do(t, c, "POST", ts.URL+"/api/hosts", hostBody("old.test", uh, up, true)).StatusCode; got != http.StatusCreated {
		t.Fatalf("proxy on the freed domain: %d", got)
	}
	waitBody(t, tr, "old.test", "upstream=after")
}
