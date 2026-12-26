package traefik

import (
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

var now = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

func host(id int64, enabled bool, domains ...string) model.Host {
	return model.Host{ID: id, Kind: model.KindProxy, Enabled: enabled, Domains: domains}
}

func router(name, status string, errs ...string) Router {
	return Router{Name: name, Provider: "file", Status: status, Errors: errs}
}

func snap(certs []Certificate, routers ...Router) *Snapshot {
	return NewSnapshot(routers, certs, true)
}

func cert(sans ...string) Certificate { return Certificate{Name: "c", SANs: sans, Status: "enabled"} }

func TestParseRouterName(t *testing.T) {
	cases := []struct {
		name string
		id   int64
		kind string
		ok   bool
	}{
		{"host-1-http@file", 1, "http", true},
		{"host-42-https@file", 42, "https", true},
		{"websecure-conflicted-host-7-https@file", 7, "https", true},
		{"web-conflicted-host-7-http@file", 7, "http", true},
		{"host-7-ep-2-http@file", 7, "http", true},
		{"host-7-ep-12-https@file", 7, "https", true},
		{"ep-2-websecure-conflicted-host-7-ep-2-https@file", 7, "https", true},
		{"host-7-ep-2-wildcard-http@file", 7, "http", true},
		{"host-7-ep-12-wildcard-https@file", 7, "https", true},
		{"ep-2-websecure-conflicted-host-7-ep-2-wildcard-https@file", 7, "https", true},
		{"host-7-ep-2-wildcard@file", 0, "", false},
		{"host-7-ep-2-other-http@file", 0, "", false},
		// Catch-all routers belong to no host.
		{"ep-1-catchall-http@file", 0, "", false},
		{"ep-1-catchall-https@file", 0, "", false},
		{"host-7-ep-x-http@file", 0, "", false},
		{"host-1-http@internal", 0, "", false},
		{"host-1-http", 0, "", false}, // always listed with a provider
		{"host-1@file", 0, "", false}, // the service name
		{"host-x-http@file", 0, "", false},
		{"other-host-1-http@file", 0, "", false},
		{"api@internal", 0, "", false},
	}
	for _, c := range cases {
		id, kind, ok := ParseRouterName(c.name)
		if id != c.id || kind != c.kind || ok != c.ok {
			t.Errorf("ParseRouterName(%q) = %d, %q, %v; want %d, %q, %v", c.name, id, kind, ok, c.id, c.kind, c.ok)
		}
	}
}

func TestHostStatus(t *testing.T) {
	old := now.Add(-time.Minute)
	recent := now.Add(-5 * time.Second)
	healthy := snap(nil, router("host-1-http@file", "enabled"), router("host-1-https@file", "enabled"))

	cases := []struct {
		name         string
		in           StatusInput
		wantState    State
		wantMsg      string // exact when non-empty
		wantContains string
		applying     bool
	}{
		{
			name:      "disabled by the user",
			in:        StatusInput{Host: host(1, false, "a.test"), Snapshot: healthy},
			wantState: StateDisabled, wantMsg: MsgDisabled,
		},
		{
			name:      "disabled stays disabled when the API is down",
			in:        StatusInput{Host: host(1, false, "a.test"), Snapshot: nil},
			wantState: StateDisabled, wantMsg: MsgDisabled,
		},
		{
			name:      "unreachable API is unknown, not failed",
			in:        StatusInput{Host: host(1, true, "a.test"), Snapshot: nil, LastApply: old, Now: now},
			wantState: StateUnknown, wantMsg: MsgUnknown,
		},
		{
			name:      "healthy http only",
			in:        StatusInput{Host: host(1, true, "a.test"), Snapshot: snap(nil, router("host-1-http@file", "enabled")), Now: now},
			wantState: StateActive,
		},
		{
			name:      "healthy http and https",
			in:        StatusInput{Host: host(1, true, "a.test"), HTTPS: true, Snapshot: healthy, Now: now},
			wantState: StateActive,
		},
		{
			name: "https only: no entrypoint of the host has an HTTP port",
			in: StatusInput{Host: host(1, true, "a.test"), HTTPS: true, NoHTTP: true, Now: now,
				Snapshot: snap(nil, router("host-1-ep-2-https@file", "enabled"))},
			wantState: StateActive,
		},
		{
			name: "https only, its router missing",
			in: StatusInput{Host: host(1, true, "a.test"), HTTPS: true, NoHTTP: true, LastApply: old, Now: now,
				Snapshot: snap(nil)},
			wantState: StateFailed, wantMsg: MsgRouterNotLoaded,
		},
		{
			name: "router disabled with Traefik's real error",
			in: StatusInput{Host: host(1, true, "a.test"), Now: now,
				Snapshot: snap(nil, router("host-1-http@file", "disabled", `middleware "nope@file" does not exist`))},
			wantState: StateFailed, wantMsg: `middleware "nope@file" does not exist`,
		},
		{
			name: "several errors, deduplicated across routers, one per line",
			in: StatusInput{Host: host(1, true, "a.test"), HTTPS: true, Now: now, Snapshot: snap(nil,
				router("host-1-http@file", "disabled", `the service "x@file" does not exist`, "second"),
				router("host-1-https@file", "disabled", `the service "x@file" does not exist`))},
			wantState: StateFailed, wantMsg: "the service \"x@file\" does not exist\nsecond",
		},
		{
			name: "a failure beats a missing router inside the applying window",
			in: StatusInput{Host: host(1, true, "a.test"), HTTPS: true, Now: now, LastApply: recent, Snapshot: snap(nil,
				router("host-1-http@file", "disabled", "bad rule"))},
			wantState: StateFailed, wantMsg: "bad rule",
		},
		{
			name: "disabled router without any error text still fails",
			in: StatusInput{Host: host(1, true, "a.test"), Now: now,
				Snapshot: snap(nil, router("host-1-http@file", "disabled"))},
			wantState: StateFailed, wantContains: "host-1-http@file is disabled",
		},
		{
			name:      "missing router after the window is failed",
			in:        StatusInput{Host: host(1, true, "a.test"), Now: now, LastApply: old, Snapshot: snap(nil)},
			wantState: StateFailed, wantMsg: MsgRouterNotLoaded,
		},
		{
			name:      "missing router, never applied in this run, is failed",
			in:        StatusInput{Host: host(1, true, "a.test"), Now: now, Snapshot: snap(nil)},
			wantState: StateFailed, wantMsg: MsgRouterNotLoaded,
		},
		{
			name:      "missing router inside the window is applying",
			in:        StatusInput{Host: host(1, true, "a.test"), Now: now, LastApply: recent, Snapshot: snap(nil)},
			wantState: StateActive, wantMsg: MsgApplying, applying: true,
		},
		{
			name:      "window edge: exactly 15 s is over",
			in:        StatusInput{Host: host(1, true, "a.test"), Now: now, LastApply: now.Add(-ApplyWindow), Snapshot: snap(nil)},
			wantState: StateFailed, wantMsg: MsgRouterNotLoaded,
		},
		{
			name:      "window edge: just under 15 s is applying",
			in:        StatusInput{Host: host(1, true, "a.test"), Now: now, LastApply: now.Add(-ApplyWindow + time.Millisecond), Snapshot: snap(nil)},
			wantState: StateActive, wantMsg: MsgApplying, applying: true,
		},
		{
			name: "https router missing after the window while http loaded",
			in: StatusInput{Host: host(1, true, "a.test"), HTTPS: true, Now: now, LastApply: old,
				Snapshot: snap(nil, router("host-1-http@file", "enabled"))},
			wantState: StateFailed, wantMsg: MsgRouterNotLoaded,
		},
		{
			name: "https router missing inside the window while http loaded",
			in: StatusInput{Host: host(1, true, "a.test"), HTTPS: true, Now: now, LastApply: recent,
				Snapshot: snap(nil, router("host-1-http@file", "enabled"))},
			wantState: StateActive, wantMsg: MsgApplying, applying: true,
		},
		{
			name: "only another host's router is listed",
			in: StatusInput{Host: host(1, true, "a.test"), Now: now, LastApply: old,
				Snapshot: snap(nil, router("host-2-http@file", "enabled"))},
			wantState: StateFailed, wantMsg: MsgRouterNotLoaded,
		},
		{
			name: "conflicted prefix still matches (TLS options conflict is a warning)",
			in: StatusInput{Host: host(1, true, "a.test"), HTTPS: true, Now: now, Snapshot: snap(nil,
				router("host-1-http@file", "enabled"),
				router("websecure-conflicted-host-1-https@file", "warning", "router's TLSOptions configuration is conflicting with other routers"))},
			wantState: StateWarning, wantContains: "TLSOptions configuration is conflicting",
		},
		{
			name: "conflicted prefix and enabled",
			in: StatusInput{Host: host(1, true, "a.test"), HTTPS: true, Now: now, Snapshot: snap(nil,
				router("host-1-http@file", "enabled"), router("websecure-conflicted-host-1-https@file", "enabled"))},
			wantState: StateActive,
		},
		{
			name: "wants a certificate, none loaded",
			in: StatusInput{Host: host(1, true, "a.test"), WantsCertificate: true, Now: now,
				Snapshot: snap(nil, router("host-1-http@file", "enabled"))},
			wantState: StateWarning, wantMsg: MsgCertificatePending,
		},
		{
			name: "wants a certificate, one is loaded for the domain",
			in: StatusInput{Host: host(1, true, "a.test"), WantsCertificate: true, Now: now,
				Snapshot: snap([]Certificate{cert("a.test")}, router("host-1-http@file", "enabled"))},
			wantState: StateActive,
		},
		{
			name: "wants a certificate, SAN case differs",
			in: StatusInput{Host: host(1, true, "a.test"), WantsCertificate: true, Now: now,
				Snapshot: snap([]Certificate{cert("A.Test")}, router("host-1-http@file", "enabled"))},
			wantState: StateActive,
		},
		{
			name: "wants a certificate, a wildcard SAN covers the subdomain",
			in: StatusInput{Host: host(1, true, "app.example.com"), WantsCertificate: true, Now: now,
				Snapshot: snap([]Certificate{cert("*.example.com")}, router("host-1-http@file", "enabled"))},
			wantState: StateActive,
		},
		{
			name: "wildcard domain is covered only by the same wildcard",
			in: StatusInput{Host: host(1, true, "*.example.com"), WantsCertificate: true, Now: now,
				Snapshot: snap([]Certificate{cert("example.com", "app.example.com")}, router("host-1-http@file", "enabled"))},
			wantState: StateWarning, wantMsg: MsgCertificatePending,
		},
		{
			name: "wildcard domain with its wildcard SAN",
			in: StatusInput{Host: host(1, true, "*.example.com", "example.com"), WantsCertificate: true, Now: now,
				Snapshot: snap([]Certificate{cert("*.example.com", "example.com")}, router("host-1-http@file", "enabled"))},
			wantState: StateActive,
		},
		{
			name: "a wildcard does not cover two labels",
			in: StatusInput{Host: host(1, true, "a.b.example.com"), WantsCertificate: true, Now: now,
				Snapshot: snap([]Certificate{cert("*.example.com")}, router("host-1-http@file", "enabled"))},
			wantState: StateWarning, wantMsg: MsgCertificatePending,
		},
		{
			name: "the wildcard does not cover the apex",
			in: StatusInput{Host: host(1, true, "example.com"), WantsCertificate: true, Now: now,
				Snapshot: snap([]Certificate{cert("*.example.com")}, router("host-1-http@file", "enabled"))},
			wantState: StateWarning, wantMsg: MsgCertificatePending,
		},
		{
			name: "every domain needs a certificate, not just one",
			in: StatusInput{Host: host(1, true, "a.test", "b.test"), WantsCertificate: true, Now: now,
				Snapshot: snap([]Certificate{cert("a.test")}, router("host-1-http@file", "enabled"))},
			wantState: StateWarning, wantMsg: MsgCertificatePending,
		},
		{
			name: "host without a resolver never warns about certificates",
			in: StatusInput{Host: host(1, true, "a.test"), WantsCertificate: false, Now: now,
				Snapshot: snap(nil, router("host-1-http@file", "enabled"))},
			wantState: StateActive,
		},
		{
			name: "certificate list unreadable: no certificate warning",
			in: StatusInput{Host: host(1, true, "a.test"), WantsCertificate: true, Now: now,
				Snapshot: NewSnapshot([]Router{router("host-1-http@file", "enabled")}, nil, false)},
			wantState: StateActive,
		},
		{
			name: "certificate pending while applying is still applying",
			in: StatusInput{Host: host(1, true, "a.test"), WantsCertificate: true, Now: now, LastApply: recent,
				Snapshot: snap(nil)},
			wantState: StateActive, wantMsg: MsgApplying, applying: true,
		},
		{
			name: "upstream probe seam: unreachable upstream warns",
			in: StatusInput{Host: host(1, true, "a.test"), Now: now, Upstream: &UpstreamHealth{Message: "connection refused"},
				Snapshot: snap(nil, router("host-1-http@file", "enabled"))},
			wantState: StateWarning, wantMsg: "connection refused",
		},
		{
			name: "upstream probe seam: reachable upstream is active",
			in: StatusInput{Host: host(1, true, "a.test"), Now: now, Upstream: &UpstreamHealth{Reachable: true},
				Snapshot: snap(nil, router("host-1-http@file", "enabled"))},
			wantState: StateActive,
		},
		{
			name: "warnings combine",
			in: StatusInput{Host: host(1, true, "a.test"), WantsCertificate: true, Now: now, Upstream: &UpstreamHealth{Message: "connection refused"},
				Snapshot: snap(nil, router("host-1-http@file", "enabled"))},
			wantState: StateWarning, wantMsg: MsgCertificatePending + "\nconnection refused",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := HostStatus(c.in)
			if got.State != c.wantState || got.Applying != c.applying {
				t.Fatalf("got %+v, want state %s applying %v", got, c.wantState, c.applying)
			}
			if c.wantMsg != "" && got.Message != c.wantMsg {
				t.Errorf("message = %q, want %q", got.Message, c.wantMsg)
			}
			if c.wantContains != "" && !strings.Contains(got.Message, c.wantContains) {
				t.Errorf("message = %q, want it to contain %q", got.Message, c.wantContains)
			}
			if c.wantState == StateActive && !c.applying && got.Message != "" {
				t.Errorf("an active host has no message, got %q", got.Message)
			}
		})
	}
}

// A wildcard host's routers, and the second pair of a host with both exact and
// wildcard domains, count as the host's.
func TestHostStatusWildcardRouters(t *testing.T) {
	h := host(1, true, "a.test", "*.a.test")
	all := func(wildHTTPS Router) *Snapshot {
		return snap(nil, router("host-1-ep-1-http@file", "enabled"), router("host-1-ep-1-https@file", "enabled"),
			router("host-1-ep-1-wildcard-http@file", "enabled"), wildHTTPS,
			router("ep-1-catchall-https@file", "disabled", "catch-all error"))
	}
	for name, tc := range map[string]struct {
		snapshot *Snapshot
		want     Status
	}{
		"all enabled": {all(router("host-1-ep-1-wildcard-https@file", "enabled")), Status{State: StateActive}},
		"wildcard router disabled": {all(router("host-1-ep-1-wildcard-https@file", "disabled", "bad wildcard")),
			Status{State: StateFailed, Message: "bad wildcard"}},
		"wildcard router warning": {all(router("host-1-ep-1-wildcard-https@file", "warning", "odd wildcard")),
			Status{State: StateWarning, Message: "odd wildcard"}},
		"conflicted wildcard router": {all(router("ep-1-websecure-conflicted-host-1-ep-1-wildcard-https@file", "warning", "conflict")),
			Status{State: StateWarning, Message: "conflict"}},
	} {
		t.Run(name, func(t *testing.T) {
			got := HostStatus(StatusInput{Host: h, HTTPS: true, Snapshot: tc.snapshot, Now: now})
			if got != tc.want {
				t.Errorf("status = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// The five states are the documented set.
func TestStateValues(t *testing.T) {
	for s, want := range map[State]string{StateActive: "active", StateWarning: "warning", StateFailed: "failed", StateDisabled: "disabled", StateUnknown: "unknown"} {
		if string(s) != want {
			t.Errorf("%q != %q", s, want)
		}
	}
}

func TestVersionSupported(t *testing.T) {
	for v, want := range map[string]bool{
		"3.7.19": true, "v3.0.0": true, "3.8.0-rc.1": true, "3": true, " 3.1.0 ": true,
		"2.11.0": false, "4.0.0": false, "": false, "dev": false, "30.1.0": false, "v": false,
	} {
		if got := VersionSupported(v); got != want {
			t.Errorf("VersionSupported(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestStrayFiles(t *testing.T) {
	dir := t.TempDir()
	if got, err := StrayFiles(filepath.Join(dir, "missing")); err != nil || got != nil {
		t.Errorf("missing dir: %v %v", got, err)
	}
	write := func(name string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("panel.yml")
	if got, _ := StrayFiles(dir); len(got) != 0 {
		t.Errorf("only panel.yml: %v", got)
	}
	os.Mkdir(filepath.Join(dir, "certs"), 0o750)
	write(".panel.yml.123.tmp")
	write("z-extra.yml")
	write("a-manual.yaml")
	got, err := StrayFiles(dir)
	if err != nil || strings.Join(got, ",") != "a-manual.yaml,z-extra.yml" {
		t.Errorf("stray = %v, %v", got, err)
	}
}

func TestCheckVersionNeverBlocksAndLogs(t *testing.T) {
	var buf strings.Builder
	log := slog.New(slog.NewTextHandler(&buf, nil))

	c, _ := newFake(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"Version":"2.11.0"}`)) })
	CheckVersion(t.Context(), c, log, 3, time.Millisecond)
	if !strings.Contains(buf.String(), "level=WARN") || !strings.Contains(buf.String(), "2.11.0") {
		t.Errorf("log = %q", buf.String())
	}

	buf.Reset()
	c, _ = newFake(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"Version":"3.7.19"}`)) })
	CheckVersion(t.Context(), c, log, 3, time.Millisecond)
	if strings.Contains(buf.String(), "WARN") {
		t.Errorf("supported version warned: %q", buf.String())
	}

	buf.Reset()
	down := NewClient("http://127.0.0.1:1")
	start := time.Now()
	CheckVersion(t.Context(), down, log, 3, time.Millisecond)
	if time.Since(start) > 3*time.Second || strings.Contains(buf.String(), "WARN") {
		t.Errorf("unreachable: %v %q", time.Since(start), buf.String())
	}
}
