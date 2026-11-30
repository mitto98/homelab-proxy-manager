package traefiktest

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

var hex64 = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Every supported architecture has a pinned hash for both applications, and the
// URLs and tar paths name the pinned version.
func TestPebblePinsAreComplete(t *testing.T) {
	for _, app := range []string{"pebble", "pebble-challtestsrv"} {
		for _, arch := range []string{"amd64", "arm64"} {
			if !hex64.MatchString(pebbleTarballSHA256[app][arch]) {
				t.Errorf("no sha256 pinned for %s %s", app, arch)
			}
		}
	}
	for _, s := range []pebbleSource{pebbleConfigSource, pebbleMinicaSource, pebbleCertSource, pebbleKeySource} {
		if !hex64.MatchString(s.sha256) || !strings.Contains(s.url(), "/v"+PebbleVersion+"/") {
			t.Errorf("source %s: sha %q url %q", s.path, s.sha256, s.url())
		}
	}
	if got, want := pebbleTarballURL("pebble", "amd64"), "https://github.com/letsencrypt/pebble/releases/download/v2.10.3/pebble-linux-amd64.tar.gz"; got != want {
		t.Errorf("tarball URL = %s, want %s", got, want)
	}
	if got, want := pebbleTarMember("pebble-challtestsrv", "arm64"), "pebble-challtestsrv-linux-arm64/linux/arm64/pebble-challtestsrv"; got != want {
		t.Errorf("tar member = %s, want %s", got, want)
	}
}

// A downloaded source file that differs from the pinned hash is refused and
// nothing is installed.
func TestPebbleEnsurePinnedFileRejectsAMismatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("not what was pinned"))
	}))
	defer srv.Close()
	dir := t.TempDir()
	// The URL is the server's, so the pinned file's own URL is bypassed by
	// pointing the default client's transport at the test server.
	client := &http.Client{Transport: rewriteTo(srv)}
	_, err := ensurePinnedFile(context.Background(), dir, pebbleMinicaSource, client)
	if err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("err = %v, want a sha256 mismatch", err)
	}
	if _, err := os.Stat(filepath.Join(dir, pebbleMinicaSource.file)); !os.IsNotExist(err) {
		t.Errorf("a file with the wrong content was installed: %v", err)
	}
}

type rewriter struct {
	base http.RoundTripper
	to   string
}

func (r rewriter) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.URL.Scheme, req.URL.Host = "http", r.to
	return r.base.RoundTrip(req)
}

func rewriteTo(srv *httptest.Server) http.RoundTripper {
	return rewriter{base: http.DefaultTransport, to: srv.Listener.Addr().String()}
}

// The run's config changes only addresses, paths and ports; everything else of
// the release's file survives.
func TestPebbleConfigOverridesOnlyWhatARunNeeds(t *testing.T) {
	base := `{"pebble":{"listenAddress":"0.0.0.0:14000","managementListenAddress":"0.0.0.0:15000",
	  "certificate":"x","privateKey":"y","httpPort":5002,"tlsPort":5001,
	  "domainBlocklist":["blocked-domain.example"],"retryAfter":{"authz":3,"order":5},"keyAlgorithm":"ecdsa",
	  "profiles":{"default":{"validityPeriod":7776000},"shortlived":{"validityPeriod":518400}}}}`
	out, err := pebbleConfig([]byte(base), pebbleFiles{cert: "/c.pem", key: "/k.pem"}, 1000, 1001, 2000, 2001)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]map[string]any
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	p := doc["pebble"]
	checks := map[string]any{
		"listenAddress": "127.0.0.1:1000", "managementListenAddress": "127.0.0.1:1001",
		"certificate": "/c.pem", "privateKey": "/k.pem", "httpPort": float64(2000), "tlsPort": float64(2001),
		"keyAlgorithm": "ecdsa",
	}
	for k, want := range checks {
		if p[k] != want {
			t.Errorf("%s = %v, want %v", k, p[k], want)
		}
	}
	if bl, _ := p["domainBlocklist"].([]any); len(bl) != 1 {
		t.Errorf("domainBlocklist = %v, want the release's value", p["domainBlocklist"])
	}
	// Pebble picks a random profile for an order that names none.
	profiles, _ := p["profiles"].(map[string]any)
	if _, ok := profiles["default"]; !ok || len(profiles) != 1 {
		t.Errorf("profiles = %v, want only \"default\"", profiles)
	}
	if _, err := pebbleConfig([]byte(`{}`), pebbleFiles{}, 1, 2, 3, 4); err == nil {
		t.Error("a config without a pebble object was accepted")
	}
}

// Pebble and its DNS mock start as plain processes: the ACME directory answers
// over TLS that chains to the minica root, any name resolves to 127.0.0.1 through
// the mock, and the issuing root can be read.
func TestPebbleStartsAndResolvesAnyName(t *testing.T) {
	ports := FreePorts(t, 2)
	p := StartPebble(t, ports[0], ports[1])

	r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: time.Second}).DialContext(ctx, network, p.DNSAddr)
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	addrs, err := r.LookupHost(ctx, "anything.pebble.test")
	if err != nil {
		t.Fatalf("lookup through the DNS mock: %v", err)
	}
	if len(addrs) != 1 || addrs[0] != "127.0.0.1" {
		t.Errorf("anything.pebble.test = %v, want [127.0.0.1] only (no ::1)", addrs)
	}

	if !strings.HasPrefix(p.ACMEURL, "https://localhost:") || !strings.HasSuffix(p.ACMEURL, "/dir") {
		t.Errorf("ACMEURL = %q", p.ACMEURL)
	}
	if p.HTTPPort != ports[0] || p.TLSPort != ports[1] {
		t.Errorf("validation ports = %d/%d, want %d/%d", p.HTTPPort, p.TLSPort, ports[0], ports[1])
	}
	if p.Roots(t) == nil {
		t.Error("no root")
	}
}
