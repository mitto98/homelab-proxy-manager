package apply

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
)

// Traefik writes its logs under <data>/logs, which the Panel creates so the
// Logs page has a place to read from (docs/adr/0001-traefik-logs-to-files.md).
func TestStaticConfigPointsLogsAtTheDataDirectory(t *testing.T) {
	e := setup(t)
	if err := e.a.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	logs := filepath.Join(e.data, LogsDir)
	if fi, err := os.Stat(logs); err != nil || !fi.IsDir() {
		t.Fatalf("logs directory %s: %v", logs, err)
	}
	if s := e.read(t, e.staticPath()); !strings.Contains(s, "filePath: "+filepath.Join(logs, "traefik.log")) {
		t.Errorf("traefik.yml does not send Traefik's log to %s:\n%s", logs, s)
	}
}

// The log level and the access log are static config: Traefik reads them once,
// so a change must restart it, and saving the same values again must not.
func TestLogSettingsChangeRestartsTraefik(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	if err := e.a.Start(ctx); err != nil {
		t.Fatal(err)
	}
	set := func(level string, access bool) bool {
		t.Helper()
		res, err := e.a.Apply(ctx, func(tx *store.Tx) error {
			s, err := tx.GetSettings(ctx)
			if err != nil {
				return err
			}
			s.TraefikLogLevel, s.AccessLog = level, access
			return tx.UpdateSettings(ctx, s)
		})
		if err != nil {
			t.Fatal(err)
		}
		return res.Restarted
	}
	if !set(model.LogLevelInfo, true) {
		t.Error("changing the log level and access log did not restart Traefik")
	}
	if s := e.read(t, e.staticPath()); !strings.Contains(s, "level: INFO") || !strings.Contains(s, "accessLog:") {
		t.Errorf("traefik.yml lacks the new log settings:\n%s", s)
	}
	if set(model.LogLevelInfo, true) {
		t.Error("saving unchanged log settings restarted Traefik")
	}
}
