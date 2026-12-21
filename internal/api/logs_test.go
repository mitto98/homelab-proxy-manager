package api

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLogSettingsReachTraefikYml(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	ts, _ := newServerAt(t, data)
	c := signedIn(t, ts)

	res := do(t, c, "GET", ts.URL+"/api/settings/logs", "")
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 || strings.TrimSpace(string(b)) != `{"accessLog":false,"traefikLogLevel":"ERROR"}` {
		t.Fatalf("defaults: %d %s", res.StatusCode, b)
	}

	res = do(t, c, "PUT", ts.URL+"/api/settings/logs", `{"traefikLogLevel":"DEBUG","accessLog":true}`)
	b, _ = io.ReadAll(res.Body)
	if res.StatusCode != 200 {
		t.Fatalf("put: %d %s", res.StatusCode, b)
	}
	if got := res.Header.Get("X-Traefik-Restarted"); got != "true" {
		t.Errorf("X-Traefik-Restarted = %q, want true: the log settings are static config", got)
	}
	var got LogSettings
	if err := json.Unmarshal(b, &got); err != nil || got.TraefikLogLevel != "DEBUG" || !got.AccessLog {
		t.Fatalf("put body: %s (%v)", b, err)
	}
	yml, err := os.ReadFile(filepath.Join(data, "traefik.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(yml), "level: DEBUG") || !strings.Contains(string(yml), "accessLog:") {
		t.Errorf("traefik.yml does not carry the new settings:\n%s", yml)
	}

	// The ACME settings are untouched by a log settings change.
	res = do(t, c, "GET", ts.URL+"/api/settings", "")
	b, _ = io.ReadAll(res.Body)
	if !strings.Contains(string(b), `"defaultAcmeEmail":""`) {
		t.Errorf("settings changed: %s", b)
	}
}

func TestLogSettingsRejectUnknownLevel(t *testing.T) {
	ts := newServer(t)
	c := signedIn(t, ts)
	res := do(t, c, "PUT", ts.URL+"/api/settings/logs", `{"traefikLogLevel":"TRACE","accessLog":false}`)
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != 400 || !strings.Contains(string(b), `"field":"traefikLogLevel"`) {
		t.Fatalf("unknown level: %d %s, want 400 naming traefikLogLevel", res.StatusCode, b)
	}
}
