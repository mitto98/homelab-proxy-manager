package store

import (
	"context"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

func TestLogSettingsRoundTrip(t *testing.T) {
	st, ctx := open(t), context.Background()
	want := model.DefaultSettings()
	want.TraefikLogLevel, want.AccessLog = model.LogLevelDebug, true
	if err := st.UpdateSettings(ctx, want); err != nil {
		t.Fatal(err)
	}
	if got, err := st.GetSettings(ctx); err != nil || got != want {
		t.Fatalf("GetSettings = %+v, %v; want %+v", got, err, want)
	}

	bad := want
	bad.TraefikLogLevel = "TRACE"
	if err := st.UpdateSettings(ctx, bad); err == nil {
		t.Error("UpdateSettings accepted an unknown log level")
	}
}
