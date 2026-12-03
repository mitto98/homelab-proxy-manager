package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestSessionCookieAttributes(t *testing.T) {
	ts := newServer(t)
	c := &http.Client{} // no jar: inspect Set-Cookie ourselves
	res := do(t, c, "POST", ts.URL+"/api/setup", `{"username":"admin","password":"correct horse"}`)
	if res.StatusCode != 201 {
		t.Fatalf("setup: %d", res.StatusCode)
	}
	cs := res.Cookies()
	if len(cs) != 1 || cs[0].Name != "hpm_session" {
		t.Fatalf("setup must set exactly the session cookie, got %v", cs)
	}
	got := cs[0]
	if !got.HttpOnly || got.SameSite != http.SameSiteLaxMode || got.Path != "/" || got.Value == "" || got.Expires.IsZero() {
		t.Errorf("session cookie attributes wrong: %+v", got)
	}
	if got.Secure {
		t.Error("cookie must not be Secure over plain HTTP (the Panel may be reached without TLS)")
	}

	// The test server's peer is loopback, so it plays Traefik on the same host:
	// the proxy's X-Forwarded-Proto makes the cookie Secure (the rule and the
	// untrusted-peer cases are in signin_test.go).
	req, _ := http.NewRequest("POST", ts.URL+"/api/auth/login", strings.NewReader(`{"username":"admin","password":"correct horse"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-Proto", "https")
	viaProxy, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer viaProxy.Body.Close()
	if pc := viaProxy.Cookies(); len(pc) != 1 || !pc[0].Secure || !pc[0].HttpOnly || pc[0].SameSite != http.SameSiteLaxMode {
		t.Errorf("behind an HTTPS proxy the cookie must be Secure, HttpOnly and Lax: %v", pc)
	}

	req, _ = http.NewRequest("POST", ts.URL+"/api/auth/logout", nil)
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(got)
	out, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Body.Close()
	if out.StatusCode != 204 {
		t.Fatalf("logout without a body: %d", out.StatusCode)
	}
	cleared := out.Cookies()
	if len(cleared) != 1 || cleared[0].MaxAge >= 0 || cleared[0].Value != "" {
		t.Errorf("logout must expire the session cookie, got %v", cleared)
	}
}

func TestErrorShapes(t *testing.T) {
	ts := newServer(t)
	for name, tc := range map[string]struct {
		method, path, body string
		want               int
	}{
		"malformed JSON":     {"POST", "/api/auth/login", `{"username":`, 400},
		"empty body":         {"POST", "/api/auth/login", ``, 400},
		"oversized body":     {"POST", "/api/auth/login", `{"username":"` + strings.Repeat("a", 2<<20) + `"}`, 400},
		"unknown api route":  {"GET", "/api/nope", ``, 404},
		"wrong method":       {"DELETE", "/api/status", `{}`, 404},
		"username too long":  {"POST", "/api/setup", `{"username":"` + strings.Repeat("a", 65) + `","password":"correct horse"}`, 400},
		"blank username":     {"POST", "/api/setup", `{"username":"   ","password":"correct horse"}`, 400},
		"password too long":  {"POST", "/api/setup", `{"username":"admin","password":"` + strings.Repeat("p", 73) + `"}`, 400},
		"unknown user login": {"POST", "/api/auth/login", `{"username":"ghost","password":"whatever"}`, 401},
	} {
		t.Run(name, func(t *testing.T) {
			res := do(t, http.DefaultClient, tc.method, ts.URL+tc.path, tc.body)
			if res.StatusCode != tc.want {
				t.Fatalf("status %d, want %d", res.StatusCode, tc.want)
			}
			if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				t.Errorf("error responses must be JSON, got %q", ct)
			}
			var body struct{ Error string }
			if err := json.NewDecoder(res.Body).Decode(&body); err != nil || body.Error == "" {
				t.Errorf("want {\"error\": ...}, got err=%v body=%+v", err, body)
			}
		})
	}
}

func TestStatusShape(t *testing.T) {
	ts := newServer(t)
	var got Status
	if err := json.NewDecoder(do(t, http.DefaultClient, "GET", ts.URL+"/api/status", "").Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if !got.SetupRequired || got.Version == "" {
		t.Errorf("unexpected status: %+v", got)
	}
}
