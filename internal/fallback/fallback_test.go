package fallback_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/fallback"
)

func request(t *testing.T, method, path, body, host string) (*http.Response, string) {
	t.Helper()
	ts := httptest.NewServer(fallback.Handler())
	t.Cleanup(ts.Close)
	req, err := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if host != "" {
		req.Host = host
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

func checkHeaders(t *testing.T, res *http.Response) {
	t.Helper()
	if res.StatusCode != http.StatusNotFound {
		t.Errorf("status = %d, want 404", res.StatusCode)
	}
	for name, want := range map[string]string{
		"Content-Type":           "text/html; charset=utf-8",
		"Cache-Control":          "no-store",
		"X-Content-Type-Options": "nosniff",
	} {
		if got := res.Header.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	csp := res.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'none'") {
		t.Errorf("Content-Security-Policy = %q, want default-src 'none'", csp)
	}
	if got := res.Header.Values("Set-Cookie"); len(got) != 0 {
		t.Errorf("Set-Cookie = %q, want none", got)
	}
}

func TestHandlerStatusAndHeaders(t *testing.T) {
	res, body := request(t, "GET", fallback.Path, "", "")
	checkHeaders(t, res)
	lower := strings.ToLower(body)
	for _, want := range []string{"<!doctype html", "<title>", "</html>", "color-scheme"} {
		if !strings.Contains(lower, want) {
			t.Errorf("body lacks %q", want)
		}
	}
	// An inline <style> is blocked by default-src 'none' unless it is allowed.
	if strings.Contains(lower, "<style") || strings.Contains(lower, "style=") {
		if csp := res.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "style-src 'unsafe-inline'") {
			t.Errorf("page has inline style but Content-Security-Policy = %q", csp)
		}
	}
}

func TestHandlerBodyIsNeutralAndSelfContained(t *testing.T) {
	_, body := request(t, "GET", fallback.Path+"?q=echo-query", "", "secret.example.com")
	if body == "" || !strings.Contains(strings.ToLower(body), "<html") {
		t.Fatalf("no HTML page: %q", body)
	}
	lower := strings.ToLower(body)
	for _, banned := range []string{
		// Nothing about what serves the page, or what was asked for.
		"panel", "traefik", "homelab", "proxy", "hpm", "secret.example.com", "echo-query",
		// Nothing loaded from anywhere, and nothing to follow or run.
		"http:", "https:", "src=", "href=", "url(", "@import", "<script", "<link", "<iframe", "<form",
	} {
		if strings.Contains(lower, banned) {
			t.Errorf("body contains %q", banned)
		}
	}
}

func TestHandlerHEAD(t *testing.T) {
	res, body := request(t, "HEAD", fallback.Path, "", "")
	checkHeaders(t, res)
	if body != "" {
		t.Errorf("HEAD body = %q, want empty", body)
	}
}

func TestHandlerAnyMethod(t *testing.T) {
	_, want := request(t, "GET", fallback.Path, "", "")
	for _, method := range []string{"POST", "PUT", "PATCH", "DELETE", "OPTIONS", "PROPFIND"} {
		t.Run(method, func(t *testing.T) {
			res, body := request(t, method, fallback.Path, "a=b", "")
			checkHeaders(t, res)
			if body != want || !strings.Contains(strings.ToLower(body), "<html") {
				t.Errorf("body = %q, want the same page as GET", body)
			}
		})
	}
}

func TestPanelURL(t *testing.T) {
	for listen, want := range map[string]string{
		":81":               "http://127.0.0.1:81",
		"0.0.0.0:81":        "http://127.0.0.1:81",
		"[::]:81":           "http://127.0.0.1:81",
		":8081":             "http://127.0.0.1:8081",
		"127.0.0.1:81":      "http://127.0.0.1:81",
		"192.168.1.10:8080": "http://192.168.1.10:8080",
		"localhost:81":      "http://localhost:81",
		"[::1]:81":          "http://[::1]:81",
		"[fd00::5]:8081":    "http://[fd00::5]:8081",
		":65535":            "http://127.0.0.1:65535",
	} {
		got, err := fallback.PanelURL(listen)
		if err != nil || got != want {
			t.Errorf("PanelURL(%q) = %q, %v; want %q", listen, got, err, want)
		}
	}
}

func TestPanelURLErrors(t *testing.T) {
	for _, listen := range []string{
		"", "81", "127.0.0.1", "[::1]", ":::81", "::1:81", "[::1:81",
		":", "127.0.0.1:", ":0", "127.0.0.1:0", "[::]:0", ":65536", ":-1", ":81x",
	} {
		if got, err := fallback.PanelURL(listen); err == nil || got != "" {
			t.Errorf("PanelURL(%q) = %q, %v; want \"\" and an error", listen, got, err)
		}
	}
}
