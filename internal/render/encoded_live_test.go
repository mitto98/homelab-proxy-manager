package render_test

// A real Traefik refuses a path with an encoded NUL byte, still passes the other
// encoded characters through, and no longer logs its startup warning about
// encodedCharacters. Skips without the Traefik binary, fails with
// HPM_REQUIRE_TRAEFIK=1 (see internal/traefiktest).

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/render"
	"github.com/mitto98/homelab-proxy-manager/internal/traefiktest"
)

func TestTraefikDeniesOnlyEncodedNul(t *testing.T) {
	tr := traefiktest.Start(t, traefiktest.WithStaticConfig(func(c traefiktest.Config) string {
		// WARN, so the encodedCharacters warning would show if it were logged.
		s := model.Settings{HTTPPort: c.HTTPPort, HTTPSPort: c.HTTPSPort, APIPort: c.APIPort,
			TraefikLogLevel: model.LogLevelWarn}
		b, err := render.Build(render.Input{Settings: s, DynamicDir: c.DynamicDir}).StaticYAML()
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}))

	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	t.Cleanup(up.Close)
	port, _ := strconv.Atoi(up.URL[strings.LastIndex(up.URL, ":")+1:])
	b, err := render.Build(render.Input{Settings: model.DefaultSettings(), DynamicDir: tr.DynamicDir(),
		Hosts: []model.Host{{ID: 1, Kind: model.KindProxy, Enabled: true, Domains: []string{"enc.test"},
			UpstreamScheme: "http", UpstreamHost: "127.0.0.1", UpstreamPort: port}}}).DynamicYAML()
	if err != nil {
		t.Fatal(err)
	}
	tr.WriteDynamic("panel", string(b))
	tr.WaitForRouter("host-1-http@file", liveTimeout)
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

	if out := tr.Output(); strings.Contains(out, "encoded characters") {
		t.Errorf("Traefik still warns about encoded characters:\n%s", out)
	}
}
