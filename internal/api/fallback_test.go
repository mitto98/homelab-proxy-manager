package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/mitto98/homelab-proxy-manager/internal/apply"
	"github.com/mitto98/homelab-proxy-manager/internal/fallback"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
	"github.com/mitto98/homelab-proxy-manager/internal/traefik"
)

// fallbackServer serves the whole Panel handler, with or without the SPA.
func fallbackServer(t *testing.T, withSPA bool) *httptest.Server {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"), store.WithCipher(testCipher(t)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ap, err := apply.New(st, traefik.None{}, filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	var h http.Handler
	if withSPA {
		h, err = New(st, ap, fstest.MapFS{"index.html": {Data: []byte("<html>spa</html>")}})
	} else {
		h, err = New(st, ap, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	return ts
}

// anonCall makes a request with no cookie and only the given Content-Type.
func anonCall(t *testing.T, ts *httptest.Server, method, path, contentType, body string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res, string(b)
}

// The page is what a catch-all reaches: every method, no session, no JSON.
func TestFallbackPageMounted(t *testing.T) {
	for name, withSPA := range map[string]bool{"with SPA": true, "without SPA": false} {
		t.Run(name, func(t *testing.T) {
			ts := fallbackServer(t, withSPA)
			for _, method := range []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "PROPFIND"} {
				for _, ct := range []string{"", "application/x-www-form-urlencoded"} {
					res, body := anonCall(t, ts, method, fallback.Path+"?x=1", ct, "a=b")
					if res.StatusCode != http.StatusNotFound {
						t.Errorf("%s %q: status = %d, want 404", method, ct, res.StatusCode)
					}
					if got := res.Header.Get("Content-Type"); got != "text/html; charset=utf-8" {
						t.Errorf("%s %q: Content-Type = %q", method, ct, got)
					}
					if got := res.Header.Get("Cache-Control"); got != "no-store" {
						t.Errorf("%s %q: Cache-Control = %q", method, ct, got)
					}
					if method == "HEAD" {
						if body != "" {
							t.Errorf("HEAD body = %q", body)
						}
					} else if !strings.Contains(strings.ToLower(body), "<!doctype html") || strings.Contains(body, "spa") {
						t.Errorf("%s %q: not the fallback page: %q", method, ct, body)
					}
				}
			}
		})
	}
}

// Mounting the page changes nothing else: passes before and after.
func TestFallbackPageLeavesSPAAndAPIAlone(t *testing.T) {
	ts := fallbackServer(t, true)
	for _, path := range []string{"/", "/hosts", fallback.Path + "x", fallback.Path + "/x"} {
		res, body := anonCall(t, ts, "GET", path, "", "")
		if res.StatusCode != http.StatusOK || body != "<html>spa</html>" {
			t.Errorf("GET %s = %d %q, want the SPA", path, res.StatusCode, body)
		}
	}
	for _, c := range []struct {
		method, path, contentType string
		status                    int
	}{
		{"POST", "/", "", http.StatusMethodNotAllowed},
		{"GET", "/api/status", "", http.StatusOK},
		{"GET", "/api/auth/me", "", http.StatusUnauthorized},
		{"GET", "/api" + fallback.Path, "", http.StatusNotFound},
		{"POST", "/api/auth/logout", "", http.StatusUnsupportedMediaType},
	} {
		res, body := anonCall(t, ts, c.method, c.path, c.contentType, "")
		if res.StatusCode != c.status {
			t.Errorf("%s %s = %d, want %d", c.method, c.path, res.StatusCode, c.status)
		}
		if strings.HasPrefix(c.path, "/api/") && !strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") {
			t.Errorf("%s %s: not JSON: %q", c.method, c.path, body)
		}
	}
}
