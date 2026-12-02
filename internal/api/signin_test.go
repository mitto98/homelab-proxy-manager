package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/apply"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
	"github.com/mitto98/homelab-proxy-manager/internal/traefik"
)

// fakeClock is a settable clock for the limiter.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// handlerWithClock serves the API in-process, without a socket, so a test can
// choose the request's peer address (RemoteAddr) and the clock.
func handlerWithClock(t *testing.T, clk *fakeClock) http.Handler {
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
	spa := fstest.MapFS{"index.html": {Data: []byte("x")}}
	h, err := New(st, ap, spa, func(s *Server) { s.now = clk.now })
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// call sends one JSON request from the given peer with extra headers.
func peerCall(h http.Handler, peer, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.RemoteAddr = peer
	req.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func signIn(h http.Handler, peer, user, pass string, hdr map[string]string) *httptest.ResponseRecorder {
	return peerCall(h, peer, "/api/auth/login", `{"username":"`+user+`","password":"`+pass+`"}`, hdr)
}

const (
	adminBody = `{"username":"admin","password":"correct horse"}`
	remote    = "203.0.113.7:50000"
	loopback  = "127.0.0.1:50000"
	loopback6 = "[::1]:50000"
)

func seedAdmin(t *testing.T, h http.Handler) {
	t.Helper()
	if rec := peerCall(h, loopback, "/api/setup", adminBody, nil); rec.Code != 201 {
		t.Fatalf("setup: %d %s", rec.Code, rec.Body)
	}
}

func cookieOf(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	cs := rec.Result().Cookies()
	if len(cs) != 1 || cs[0].Name != cookieName {
		t.Fatalf("want exactly the session cookie, got %v", cs)
	}
	return cs[0]
}

func TestSecureCookieFollowsTrustedProxy(t *testing.T) {
	for name, tc := range map[string]struct {
		peer   string
		hdr    map[string]string
		secure bool
	}{
		"plain http, loopback":                {loopback, nil, false},
		"https via loopback proxy":            {loopback, map[string]string{"X-Forwarded-Proto": "https"}, true},
		"https via loopback proxy (IPv6)":     {loopback6, map[string]string{"X-Forwarded-Proto": "https"}, true},
		"header value is case-insensitive":    {loopback, map[string]string{"X-Forwarded-Proto": "HTTPS"}, true},
		"http via loopback proxy":             {loopback, map[string]string{"X-Forwarded-Proto": "http"}, false},
		"https from a remote peer is ignored": {remote, map[string]string{"X-Forwarded-Proto": "https"}, false},
		"plain http, remote peer":             {remote, nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			clk := &fakeClock{t: time.Now()}
			h := handlerWithClock(t, clk)
			seedAdmin(t, h)
			rec := signIn(h, tc.peer, "admin", "correct horse", tc.hdr)
			if rec.Code != 200 {
				t.Fatalf("login: %d %s", rec.Code, rec.Body)
			}
			if got := cookieOf(t, rec).Secure; got != tc.secure {
				t.Errorf("Secure = %v, want %v", got, tc.secure)
			}
		})
	}
}

// The cookie that logout clears must carry the same Secure flag, or browsers
// may refuse to overwrite a Secure cookie from a non-Secure response.
func TestLogoutCookieSecureMatches(t *testing.T) {
	clk := &fakeClock{t: time.Now()}
	h := handlerWithClock(t, clk)
	seedAdmin(t, h)
	https := map[string]string{"X-Forwarded-Proto": "https"}
	if c := cookieOf(t, peerCall(h, loopback, "/api/auth/logout", "", https)); !c.Secure || c.MaxAge >= 0 {
		t.Errorf("logout via HTTPS proxy: %+v", c)
	}
	if c := cookieOf(t, peerCall(h, remote, "/api/auth/logout", "", https)); c.Secure {
		t.Errorf("logout from a remote peer must ignore the header: %+v", c)
	}
}

func TestSetupCookieSecureBehindProxy(t *testing.T) {
	h := handlerWithClock(t, &fakeClock{t: time.Now()})
	rec := peerCall(h, loopback, "/api/setup", adminBody, map[string]string{"X-Forwarded-Proto": "https"})
	if rec.Code != 201 || !cookieOf(t, rec).Secure {
		t.Fatalf("setup behind an HTTPS proxy must set a Secure cookie: %d %v", rec.Code, rec.Result().Cookies())
	}
}

func TestClientAddr(t *testing.T) {
	for name, tc := range map[string]struct {
		peer, xff, want string
	}{
		"direct":                            {remote, "", "203.0.113.7"},
		"remote peer, header ignored":       {remote, "198.51.100.1", "203.0.113.7"},
		"loopback, no header":               {loopback, "", "127.0.0.1"},
		"loopback proxy, header used":       {loopback, "198.51.100.1", "198.51.100.1"},
		"client-supplied prefix is ignored": {loopback, "1.2.3.4, 198.51.100.1", "198.51.100.1"},
		"three entries, last wins":          {loopback, "1.2.3.4, 5.6.7.8, 198.51.100.1", "198.51.100.1"},
		"IPv6 client":                       {loopback6, "2001:db8::5", "2001:db8::5"},
		"garbage falls back to the peer":    {loopback, "not-an-ip", "127.0.0.1"},
	} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/", nil)
			req.RemoteAddr = tc.peer
			if tc.xff != "" {
				req.Header.Set("X-Forwarded-For", tc.xff)
			}
			if got := clientAddr(req); got != tc.want {
				t.Errorf("clientAddr = %q, want %q", got, tc.want)
			}
		})
	}
}

func retryAfter(t *testing.T, rec *httptest.ResponseRecorder) int {
	t.Helper()
	n, err := strconv.Atoi(rec.Header().Get("Retry-After"))
	if err != nil || n < 1 {
		t.Fatalf("429 needs a positive Retry-After in seconds, got %q", rec.Header().Get("Retry-After"))
	}
	return n
}

func TestLoginLocksOutAfterFailures(t *testing.T) {
	clk := &fakeClock{t: time.Now()}
	h := handlerWithClock(t, clk)
	seedAdmin(t, h)
	for i := 0; i < maxFailsPerUser; i++ {
		if rec := signIn(h, remote, "admin", "wrong", nil); rec.Code != 401 {
			t.Fatalf("failure %d: %d", i+1, rec.Code)
		}
	}
	// Locked, and the right password does not get through either.
	rec := signIn(h, remote, "admin", "correct horse", nil)
	if rec.Code != 429 {
		t.Fatalf("after %d failures: %d, want 429", maxFailsPerUser, rec.Code)
	}
	if n := retryAfter(t, rec); n > int(lockoutFor.Seconds()) {
		t.Errorf("Retry-After %d exceeds the lockout", n)
	}
	if !strings.Contains(rec.Body.String(), `"error"`) {
		t.Errorf("429 must use the error shape: %s", rec.Body)
	}
	// The username is locked from every address, case-insensitively.
	if rec := signIn(h, "198.51.100.9:1", "ADMIN", "correct horse", nil); rec.Code != 429 {
		t.Errorf("another address, other case: %d, want 429", rec.Code)
	}
	// The countdown shrinks with time, and the lock ends.
	clk.advance(lockoutFor - time.Minute)
	if n := retryAfter(t, signIn(h, remote, "admin", "correct horse", nil)); n > 60 {
		t.Errorf("Retry-After %d after most of the lockout, want <= 60", n)
	}
	clk.advance(2 * time.Minute)
	if rec := signIn(h, remote, "admin", "correct horse", nil); rec.Code != 200 {
		t.Errorf("after the lockout: %d, want 200", rec.Code)
	}
}

func TestSuccessfulLoginResetsCounter(t *testing.T) {
	clk := &fakeClock{t: time.Now()}
	h := handlerWithClock(t, clk)
	seedAdmin(t, h)
	for round := 0; round < 3; round++ {
		for i := 0; i < maxFailsPerUser-1; i++ {
			signIn(h, loopback, "admin", "wrong", nil)
		}
		if rec := signIn(h, loopback, "admin", "correct horse", nil); rec.Code != 200 {
			t.Fatalf("round %d: sign-in below the limit: %d", round, rec.Code)
		}
	}
}

func TestFailuresAgeOut(t *testing.T) {
	clk := &fakeClock{t: time.Now()}
	h := handlerWithClock(t, clk)
	seedAdmin(t, h)
	for i := 0; i < maxFailsPerUser-1; i++ {
		signIn(h, remote, "admin", "wrong", nil)
	}
	clk.advance(failWindow + time.Second)
	signIn(h, remote, "admin", "wrong", nil) // would be the 5th without ageing
	if rec := signIn(h, remote, "admin", "correct horse", nil); rec.Code != 200 {
		t.Errorf("old failures must be forgotten: %d", rec.Code)
	}
}

// Unknown usernames are limited exactly like known ones, so a 429 does not
// reveal which usernames exist.
func TestUnknownUsernameIsLimitedToo(t *testing.T) {
	clk := &fakeClock{t: time.Now()}
	h := handlerWithClock(t, clk)
	seedAdmin(t, h)
	for i := 0; i < maxFailsPerUser; i++ {
		if rec := signIn(h, remote, "ghost", "x", nil); rec.Code != 401 {
			t.Fatalf("failure %d: %d", i+1, rec.Code)
		}
	}
	if rec := signIn(h, remote, "ghost", "x", nil); rec.Code != 429 {
		t.Errorf("unknown username after %d failures: %d, want 429", maxFailsPerUser, rec.Code)
	}
}

// Many usernames from one address are caught by the address limit.
func TestAddressLimit(t *testing.T) {
	clk := &fakeClock{t: time.Now()}
	h := handlerWithClock(t, clk)
	seedAdmin(t, h)
	for i := 0; i < maxFailsPerAddr; i++ {
		if rec := signIn(h, remote, "user"+strconv.Itoa(i), "x", nil); rec.Code != 401 {
			t.Fatalf("failure %d: %d", i+1, rec.Code)
		}
	}
	if rec := signIn(h, remote, "admin", "correct horse", nil); rec.Code != 429 {
		t.Errorf("address locked after %d failures: %d, want 429", maxFailsPerAddr, rec.Code)
	}
	// Another address is unaffected.
	if rec := signIn(h, "198.51.100.9:1", "admin", "correct horse", nil); rec.Code != 200 {
		t.Errorf("other address: %d, want 200", rec.Code)
	}
}

// Behind a local proxy the address is the client's (from X-Forwarded-For), so
// one client's failures do not lock out another client of the same proxy, and
// a client cannot dodge the limit by varying the header's earlier entries.
func TestAddressLimitUsesForwardedClient(t *testing.T) {
	clk := &fakeClock{t: time.Now()}
	h := handlerWithClock(t, clk)
	seedAdmin(t, h)
	attacker := func(prefix string) map[string]string {
		return map[string]string{"X-Forwarded-For": prefix + "198.51.100.1"}
	}
	for i := 0; i < maxFailsPerAddr; i++ {
		signIn(h, loopback, "user"+strconv.Itoa(i), "x", attacker(strconv.Itoa(i)+".0.0.1, "))
	}
	if rec := signIn(h, loopback, "admin", "correct horse", attacker("9.9.9.9, ")); rec.Code != 429 {
		t.Errorf("same client behind the proxy: %d, want 429", rec.Code)
	}
	other := map[string]string{"X-Forwarded-For": "198.51.100.2"}
	if rec := signIn(h, loopback, "admin", "correct horse", other); rec.Code != 200 {
		t.Errorf("a different client behind the proxy: %d, want 200", rec.Code)
	}
}

// From a remote peer X-Forwarded-For is ignored: changing it must not give
// fresh counters.
func TestForwardedForIgnoredFromRemotePeer(t *testing.T) {
	clk := &fakeClock{t: time.Now()}
	h := handlerWithClock(t, clk)
	seedAdmin(t, h)
	for i := 0; i < maxFailsPerAddr; i++ {
		signIn(h, remote, "user"+strconv.Itoa(i), "x", map[string]string{"X-Forwarded-For": "10.0." + strconv.Itoa(i) + ".1"})
	}
	spoof := map[string]string{"X-Forwarded-For": "192.0.2.99"}
	if rec := signIn(h, remote, "admin", "correct horse", spoof); rec.Code != 429 {
		t.Errorf("spoofed X-Forwarded-For from a remote peer: %d, want 429", rec.Code)
	}
}

func TestLimiterBoundsMemory(t *testing.T) {
	l := newLoginLimiter()
	now := time.Now()
	for i := 0; i < maxTracked+500; i++ {
		l.fail(now, "u"+strconv.Itoa(i), "a")
	}
	if n := len(l.m); n > maxTracked {
		t.Errorf("limiter holds %d entries, cap %d", n, maxTracked)
	}
}

// A successful sign-in clears the username's counter but not the address's,
// otherwise one valid account would give unlimited password spraying.
func TestSuccessKeepsAddressCounter(t *testing.T) {
	clk := &fakeClock{t: time.Now()}
	h := handlerWithClock(t, clk)
	seedAdmin(t, h)
	for i := 0; i < maxFailsPerAddr-1; i++ {
		signIn(h, remote, "user"+strconv.Itoa(i), "x", nil)
	}
	if rec := signIn(h, remote, "admin", "correct horse", nil); rec.Code != 200 {
		t.Fatalf("sign-in below the address limit: %d", rec.Code)
	}
	signIn(h, remote, "another", "x", nil) // the 20th failure from this address
	if rec := signIn(h, remote, "admin", "correct horse", nil); rec.Code != 429 {
		t.Errorf("address counter must survive a successful sign-in: %d, want 429", rec.Code)
	}
}
