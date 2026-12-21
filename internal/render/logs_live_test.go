package render_test

// A real Traefik accepts the generated log and accessLog sections and writes
// both files where the Panel's Logs page reads them (ADR 0001). Skips without
// the Traefik binary, fails with HPM_REQUIRE_TRAEFIK=1 (see internal/traefiktest).

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/render"
	"github.com/mitto98/homelab-proxy-manager/internal/traefiktest"
)

func TestTraefikWritesGeneratedLogFiles(t *testing.T) {
	logs := t.TempDir()
	tr := traefiktest.Start(t, traefiktest.WithStaticConfig(func(c traefiktest.Config) string {
		s := model.Settings{APIPort: c.APIPort, TraefikLogLevel: model.LogLevelDebug, AccessLog: true}
		httpPort := c.HTTPPort
		eps := []model.Entrypoint{{ID: 1, Name: "default", HTTPPort: &httpPort, HTTPSPort: c.HTTPSPort}}
		b, err := render.Build(render.Input{Settings: s, Entrypoints: eps, DynamicDir: c.DynamicDir, LogsDir: logs}).StaticYAML()
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}))

	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	t.Cleanup(up.Close)
	port, _ := strconv.Atoi(up.URL[strings.LastIndex(up.URL, ":")+1:])
	// Only the dynamic file is used: it names entrypoint 1's Traefik
	// entrypoints, not its ports.
	httpPort := 80
	b, err := render.Build(render.Input{Settings: model.DefaultSettings(), DynamicDir: tr.DynamicDir(),
		Entrypoints: []model.Entrypoint{{ID: 1, Name: "default", HTTPPort: &httpPort, HTTPSPort: 443}},
		Hosts: []model.Host{{ID: 1, Kind: model.KindProxy, Enabled: true, Domains: []string{"logs.test"},
			UpstreamScheme: "http", UpstreamHost: "127.0.0.1", UpstreamPort: port, EntrypointIDs: []int64{1}}}}).DynamicYAML()
	if err != nil {
		t.Fatal(err)
	}
	tr.WriteDynamic("panel", string(b))
	tr.WaitForRouter("host-1-ep-1-http@file", liveTimeout)

	deadline := time.Now().Add(liveTimeout)
	for {
		req, _ := http.NewRequest("GET", "http://"+tr.HTTPAddr()+"/", nil)
		req.Host = "logs.test"
		if res, err := http.DefaultClient.Do(req); err == nil {
			res.Body.Close()
		}
		access, _ := os.ReadFile(filepath.Join(logs, render.AccessLogFile))
		own, _ := os.ReadFile(filepath.Join(logs, render.TraefikLogFile))
		if strings.Contains(string(access), "host-1-ep-1-http@file") && strings.Contains(string(own), "DBG") {
			// The Logs page shows the text as is: no terminal colour codes.
			if strings.Contains(string(own), "\x1b[") {
				t.Errorf("traefik.log holds ANSI colour codes:\n%.500s", own)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(fmt.Sprintf("log files not written as expected.\naccess.log:\n%s\ntraefik.log:\n%s", access, own))
		}
		time.Sleep(200 * time.Millisecond)
	}
}
