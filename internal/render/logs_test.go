package render

import (
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

// Traefik writes its own log and the access log to files under LogsDir, which
// the Panel tails for the Logs page (docs/adr/0001-traefik-logs-to-files.md).
func TestStaticLogsGolden(t *testing.T) {
	debug := model.DefaultSettings()
	debug.TraefikLogLevel = model.LogLevelDebug
	debug.AccessLog = true
	for name, s := range map[string]model.Settings{
		"logs-default":      model.DefaultSettings(),
		"logs-debug-access": debug,
	} {
		t.Run(name, func(t *testing.T) {
			b, err := Build(Input{Entrypoints: defaultEPs(), Settings: s, DynamicDir: testDir, LogsDir: "/data/logs"}).StaticYAML()
			if err != nil {
				t.Fatal(err)
			}
			golden(t, "static-"+name, b)
		})
	}
}

// Settings built by hand (older callers and tests) have no level: Traefik's
// own default, ERROR, is written rather than an empty value.
func TestStaticLogLevelDefaultsToError(t *testing.T) {
	m := Build(Input{Entrypoints: defaultEPs(), Settings: model.Settings{APIPort: 8899}, DynamicDir: testDir})
	if m.Static.Log.Level != model.LogLevelError {
		t.Errorf("log level = %q, want %q", m.Static.Log.Level, model.LogLevelError)
	}
	if m.Static.AccessLog != nil {
		t.Errorf("access log rendered while off: %+v", m.Static.AccessLog)
	}
}
