package traefik

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"
)

// fakeAPI serves handcrafted Traefik API responses. It records every request.
type fakeAPI struct {
	mu       sync.Mutex
	requests []string
	handler  http.HandlerFunc
}

func newFake(t *testing.T, h http.HandlerFunc) (*Client, *fakeAPI) {
	t.Helper()
	f := &fakeAPI{handler: h}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.requests = append(f.requests, r.URL.RequestURI())
		f.mu.Unlock()
		f.handler(w, r)
	}))
	t.Cleanup(srv.Close)
	return NewClient(srv.URL), f
}

// pagedRouters mimics Traefik's paging of n routers: honours per_page and page,
// answers X-Next-Page (wrapping to 1 on the last page) and 400 past the end.
// defaultPer is Traefik's default page size when per_page is not sent.
func pagedRouters(n int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		per, page := 100, 1
		if v := r.URL.Query().Get("per_page"); v != "" {
			per, _ = strconv.Atoi(v)
		}
		if v := r.URL.Query().Get("page"); v != "" {
			page, _ = strconv.Atoi(v)
		}
		start := (page - 1) * per
		if start >= n && !(n == 0 && page == 1) {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprintf(w, `{"message":"invalid request: page: %d, per_page: %d"}`, page, per)
			return
		}
		end := min(start+per, n)
		out := []Router{}
		for i := start; i < end; i++ {
			out = append(out, Router{Name: fmt.Sprintf("host-%d-http@file", i+1), Provider: "file", Status: "enabled"})
		}
		next := 1
		if end < n {
			next = page + 1
		}
		w.Header().Set("X-Next-Page", strconv.Itoa(next))
		json.NewEncoder(w).Encode(out)
	}
}

func TestRoutersAlwaysAskForALargePage(t *testing.T) {
	c, f := newFake(t, pagedRouters(3))
	if _, err := c.Routers(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(f.requests) != 1 || f.requests[0] != "/api/http/routers?per_page=1000&page=1" {
		t.Fatalf("requests = %v", f.requests)
	}
}

// 250 routers is more than Traefik's default page of 100: without per_page the
// listing would silently lose 150 hosts.
func TestRoutersAreNotTruncatedAtTheDefaultPageSize(t *testing.T) {
	c, _ := newFake(t, pagedRouters(250))
	got, err := c.Routers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 250 {
		t.Fatalf("got %d routers, want 250", len(got))
	}
}

// A server that caps the page below what was asked: the client must follow
// X-Next-Page, and must stop on the wrap to 1 instead of requesting a page past
// the end (which is a 400).
func TestRoutersFollowXNextPage(t *testing.T) {
	capped := func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		q.Set("per_page", "100") // ignore the requested size
		r.URL.RawQuery = q.Encode()
		pagedRouters(250)(w, r)
	}
	c, f := newFake(t, capped)
	got, err := c.Routers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 250 {
		t.Fatalf("got %d routers, want 250 (requests %v)", len(got), f.requests)
	}
	if len(f.requests) != 3 {
		t.Fatalf("requests = %v, want exactly 3 pages", f.requests)
	}
}

func TestPageSizeBoundaryDoesNotRequestAPastTheEnd(t *testing.T) {
	// Exactly one full page: the header wraps to 1 and the client stops.
	c, f := newFake(t, pagedRouters(1000))
	got, err := c.Routers(t.Context())
	if err != nil || len(got) != 1000 {
		t.Fatalf("got %d, %v", len(got), err)
	}
	if len(f.requests) != 1 {
		t.Fatalf("requests = %v", f.requests)
	}
}

func TestPagePastTheEndIsAStatusError(t *testing.T) {
	// A server that keeps announcing a next page that does not exist.
	c, _ := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") != "1" {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"message":"invalid request: page: 2, per_page: 1000"}`)
			return
		}
		w.Header().Set("X-Next-Page", "2")
		fmt.Fprint(w, `[]`)
	})
	_, err := c.Routers(t.Context())
	se, ok := err.(*StatusError)
	if !ok || se.Code != http.StatusBadRequest {
		t.Fatalf("err = %v, want *StatusError 400", err)
	}
	if IsUnreachable(err) {
		t.Error("a 400 is not unreachable")
	}
}

func TestListingNeverEndingIsStopped(t *testing.T) {
	calls := 0
	c, _ := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		w.Header().Set("X-Next-Page", strconv.Itoa(page+1))
		fmt.Fprint(w, `[]`)
	})
	if _, err := c.Routers(t.Context()); err == nil {
		t.Fatal("expected an error")
	}
	if calls != maxPages {
		t.Errorf("calls = %d, want %d", calls, maxPages)
	}
}

func TestRouterFieldsDecode(t *testing.T) {
	c, _ := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[
{"name":"host-1-http@file","provider":"file","status":"enabled","error":null,"rule":"Host(`+"`a.test`"+`)","service":"host-1","using":["web"]},
{"name":"host-2-http@file","provider":"file","status":"disabled","error":["middleware \"nope@file\" does not exist"]},
{"name":"api@internal","provider":"internal","status":"enabled"}]`)
	})
	got, err := c.Routers(t.Context())
	if err != nil || len(got) != 3 {
		t.Fatalf("%v %v", got, err)
	}
	if got[0].Errors != nil || got[0].Service != "host-1" || got[0].Using[0] != "web" {
		t.Errorf("healthy router = %+v", got[0])
	}
	if got[1].Status != "disabled" || got[1].Errors[0] != `middleware "nope@file" does not exist` {
		t.Errorf("disabled router = %+v", got[1])
	}
}

func TestVersionStripsAPrefix(t *testing.T) {
	for in, want := range map[string]string{"3.7.19": "3.7.19", "v3.7.19": "3.7.19", "3.8.0-rc.1": "3.8.0-rc.1"} {
		c, _ := newFake(t, func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"Version":%q,"Codename":"langres","startDate":"2026-11-22T12:30:12Z"}`, in)
		})
		got, err := c.Version(t.Context())
		if err != nil || got != want {
			t.Errorf("Version(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestOtherEndpoints(t *testing.T) {
	c, _ := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/overview":
			fmt.Fprint(w, `{"http":{"routers":{"total":5,"warnings":1,"errors":2}},"certificates":{"total":1,"warnings":0,"errors":0},"providers":["File"]}`)
		case "/api/certificates":
			fmt.Fprint(w, `[{"name":"abc","sans":["a.test","*.b.test"],"notAfter":"2027-01-02T03:04:05Z","status":"enabled"}]`)
		case "/api/http/services":
			fmt.Fprint(w, `[{"name":"host-1@file","status":"enabled","serverStatus":{"http://x:1":"UP"},"usedBy":["host-1-http@file"]}]`)
		case "/api/http/middlewares":
			fmt.Fprint(w, `[]`)
		case "/api/entrypoints":
			fmt.Fprint(w, `[{"name":"traefik","address":"127.0.0.1:8899"}]`)
		default:
			http.NotFound(w, r)
		}
	})
	ov, err := c.Overview(t.Context())
	if err != nil || ov.HTTP.Routers.Errors != 2 || ov.Providers[0] != "File" {
		t.Errorf("overview = %+v, %v", ov, err)
	}
	certs, err := c.Certificates(t.Context())
	if err != nil || len(certs) != 1 || certs[0].SANs[1] != "*.b.test" {
		t.Errorf("certs = %+v, %v", certs, err)
	}
	svcs, err := c.Services(t.Context())
	if err != nil || svcs[0].ServerStatus["http://x:1"] != "UP" {
		t.Errorf("services = %+v, %v", svcs, err)
	}
	mws, err := c.Middlewares(t.Context())
	if err != nil || len(mws) != 0 {
		t.Errorf("middlewares = %+v, %v", mws, err)
	}
	eps, err := c.Entrypoints(t.Context())
	if err != nil || eps[0].Address != "127.0.0.1:8899" {
		t.Errorf("entrypoints = %+v, %v", eps, err)
	}
}

func TestAPIDownIsUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close() // nothing listens there any more
	c := NewClient(url)
	_, err := c.Version(t.Context())
	if !IsUnreachable(err) {
		t.Fatalf("err = %v, want unreachable", err)
	}
	if _, err := c.Snapshot(t.Context()); !IsUnreachable(err) {
		t.Fatalf("snapshot err = %v, want unreachable", err)
	}
}

func TestTimeoutIsUnreachable(t *testing.T) {
	release := make(chan struct{})
	c, _ := newFake(t, func(w http.ResponseWriter, r *http.Request) { <-release })
	t.Cleanup(func() { close(release) })
	c.hc.Timeout = 50 * time.Millisecond
	start := time.Now()
	_, err := c.Version(t.Context())
	if !IsUnreachable(err) {
		t.Fatalf("err = %v, want unreachable", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Errorf("took %v", time.Since(start))
	}
}

func TestCancelledContextIsUnreachable(t *testing.T) {
	c, _ := newFake(t, pagedRouters(1))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.Routers(ctx); !IsUnreachable(err) {
		t.Fatalf("err = %v", err)
	}
}

func TestErrorTypes(t *testing.T) {
	c, _ := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/version":
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, "boom")
		default:
			fmt.Fprint(w, "not json")
		}
	})
	_, err := c.Version(t.Context())
	if se, ok := err.(*StatusError); !ok || se.Code != 500 || se.Body != "boom" || IsUnreachable(err) {
		t.Errorf("version err = %#v", err)
	}
	_, err = c.Overview(t.Context())
	if _, ok := err.(*DecodeError); !ok || IsUnreachable(err) {
		t.Errorf("overview err = %#v", err)
	}
}

func TestSnapshotSurvivesAFailingCertificateEndpoint(t *testing.T) {
	c, _ := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/certificates" {
			http.NotFound(w, r)
			return
		}
		pagedRouters(2)(w, r)
	})
	s, err := c.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Routers) != 2 || s.CertificatesKnown {
		t.Errorf("snapshot = %+v", s)
	}
}

func TestSnapshotIsOnePass(t *testing.T) {
	c, f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/certificates" {
			fmt.Fprint(w, `[]`)
			return
		}
		pagedRouters(300)(w, r)
	})
	s, err := c.Snapshot(t.Context())
	if err != nil || len(s.Routers) != 300 || !s.CertificatesKnown {
		t.Fatalf("%v %v", s, err)
	}
	if len(f.requests) != 2 {
		t.Errorf("requests = %v, want one routers page and one certificates page", f.requests)
	}
}

func TestLoopbackURL(t *testing.T) {
	if got := LoopbackURL(8899); got != "http://127.0.0.1:8899" {
		t.Error(got)
	}
}
