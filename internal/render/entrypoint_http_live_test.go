package render_test

// A real Traefik applies the generated entrypoint HTTP options: it refuses a path
// with an encoded NUL byte but passes the other encoded characters through, drops
// request headers with aliasing names, and logs neither startup warning about
// these options. Skips without the Traefik binary, fails with
// HPM_REQUIRE_TRAEFIK=1 (see internal/traefiktest).

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/render"
	"github.com/mitto98/homelab-proxy-manager/internal/traefiktest"
)

func TestTraefikEntrypointHTTPOptions(t *testing.T) {
	tr := traefiktest.Start(t, traefiktest.WithStaticConfig(func(c traefiktest.Config) string {
		// WARN, so the warnings would show if they were logged.
		s := model.Settings{APIPort: c.APIPort, TraefikLogLevel: model.LogLevelWarn}
		httpPort := c.HTTPPort
		eps := []model.Entrypoint{{ID: 1, Name: "default", HTTPPort: &httpPort, HTTPSPort: c.HTTPSPort}}
		b, err := render.Build(render.Input{Settings: s, Entrypoints: eps, DynamicDir: c.DynamicDir}).StaticYAML()
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}))

	// The upstream echoes the auth header names it received.
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for name := range r.Header {
			if strings.Contains(strings.ToLower(name), "auth") {
				fmt.Fprintln(w, name)
			}
		}
	}))
	t.Cleanup(up.Close)
	port, _ := strconv.Atoi(up.URL[strings.LastIndex(up.URL, ":")+1:])
	httpPort := 80
	b, err := render.Build(render.Input{Settings: model.DefaultSettings(), DynamicDir: tr.DynamicDir(),
		Entrypoints: []model.Entrypoint{{ID: 1, Name: "default", HTTPPort: &httpPort, HTTPSPort: 443}},
		Hosts: []model.Host{{ID: 1, Kind: model.KindProxy, Enabled: true, Domains: []string{"enc.test"},
			UpstreamScheme: "http", UpstreamHost: "127.0.0.1", UpstreamPort: port, EntrypointIDs: []int64{1}}}}).DynamicYAML()
	if err != nil {
		t.Fatal(err)
	}
	tr.WriteDynamic("panel", string(b))
	tr.WaitForRouter("host-1-ep-1-http@file", liveTimeout)
	tr.WaitForStatus("enc.test", "/", http.StatusOK, liveTimeout)

	for path, want := range map[string]int{
		"/a%00b":   http.StatusBadRequest,
		"/a%2Fb":   http.StatusOK,
		"/a%5Cb":   http.StatusOK,
		"/a%25b":   http.StatusOK,
		"/a%3Bb":   http.StatusOK,
		"/a%3Fb":   http.StatusOK,
		"/a%23b":   http.StatusOK,
		"/plain/b": http.StatusOK,
	} {
		got, _, err := tr.Get("enc.test", path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		if got != want {
			t.Errorf("GET %s: %d, want %d", path, got, want)
		}
	}

	req, _ := http.NewRequest(http.MethodGet, "http://"+tr.HTTPAddr()+"/", nil)
	req.Host = "enc.test"
	req.Header["X_Auth_User"] = []string{"spoofed"}
	req.Header["X.Auth.User"] = []string{"spoofed"}
	req.Header.Set("X-Auth-User", "kept")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != "X-Auth-User" {
		t.Errorf("aliasing headers: status %d, upstream got headers %q, want 200 and only X-Auth-User", res.StatusCode, body)
	}

	out := tr.Output()
	for _, warning := range []string{"encoded characters", "aliasHeadersStrategy"} {
		if strings.Contains(out, warning) {
			t.Errorf("Traefik still warns about %s:\n%s", warning, out)
		}
	}
}
