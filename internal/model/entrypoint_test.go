package model

import (
	"errors"
	"strings"
	"testing"
)

func intPtr(n int) *int { return &n }

func entrypoint() Entrypoint {
	return Entrypoint{Name: "external", BindIP: "192.168.1.5", HTTPSPort: 8443, PublicHTTPSPort: 443}
}

func TestEntrypointNormalize(t *testing.T) {
	e := Entrypoint{Name: "  external ", BindIP: " 192.168.1.5\t"}
	e.Normalize()
	if e.Name != "external" || e.BindIP != "192.168.1.5" {
		t.Errorf("normalized to name %q, bindIp %q", e.Name, e.BindIP)
	}
}

func TestEntrypointValidateAcceptsGoodEntrypoints(t *testing.T) {
	for name, mutate := range map[string]func(*Entrypoint){
		"plain":                        func(e *Entrypoint) {},
		"all interfaces":               func(e *Entrypoint) { e.BindIP = "" },
		"ipv6":                         func(e *Entrypoint) { e.BindIP = "fd00::1" },
		"http and https":               func(e *Entrypoint) { e.HTTPPort = intPtr(8080) },
		"public port is same as https": func(e *Entrypoint) { e.PublicHTTPSPort = 0 },
		"name of 64 characters":        func(e *Entrypoint) { e.Name = strings.Repeat("a", 64) },
		"ports 1 and 65535":            func(e *Entrypoint) { e.HTTPSPort = 1; e.HTTPPort = intPtr(65535) },
	} {
		t.Run(name, func(t *testing.T) {
			e := entrypoint()
			mutate(&e)
			if err := e.Validate(); err != nil {
				t.Fatalf("want valid, got %v", err)
			}
		})
	}
}

func TestEntrypointValidateRejectsBadEntrypoints(t *testing.T) {
	for name, tc := range map[string]struct {
		mutate func(*Entrypoint)
		field  string
	}{
		"empty name":            {func(e *Entrypoint) { e.Name = "" }, "name"},
		"name of 65 characters": {func(e *Entrypoint) { e.Name = strings.Repeat("a", 65) }, "name"},
		"hostname as bind ip":   {func(e *Entrypoint) { e.BindIP = "nas.lan" }, "bindIp"},
		"invalid ipv4":          {func(e *Entrypoint) { e.BindIP = "999.1.1.1" }, "bindIp"},
		"bracketed ipv6":        {func(e *Entrypoint) { e.BindIP = "[fd00::1]" }, "bindIp"},
		"ipv6 zone":             {func(e *Entrypoint) { e.BindIP = "fe80::1%eth0" }, "bindIp"},
		"http port 0":           {func(e *Entrypoint) { e.HTTPPort = intPtr(0) }, "httpPort"},
		"http port 65536":       {func(e *Entrypoint) { e.HTTPPort = intPtr(65536) }, "httpPort"},
		"https port 0":          {func(e *Entrypoint) { e.HTTPSPort = 0 }, "httpsPort"},
		"https port 70000":      {func(e *Entrypoint) { e.HTTPSPort = 70000 }, "httpsPort"},
		"public port -1":        {func(e *Entrypoint) { e.PublicHTTPSPort = -1 }, "publicHttpsPort"},
		"public port 65536":     {func(e *Entrypoint) { e.PublicHTTPSPort = 65536 }, "publicHttpsPort"},
		"http equals https":     {func(e *Entrypoint) { e.HTTPPort = intPtr(8443) }, "httpPort"},
	} {
		t.Run(name, func(t *testing.T) {
			e := entrypoint()
			tc.mutate(&e)
			var ve *ValidationError
			if err := e.Validate(); !errors.As(err, &ve) {
				t.Fatalf("want *ValidationError, got %v", err)
			} else if ve.Field != tc.field {
				t.Errorf("field %q, want %q (message %q)", ve.Field, tc.field, ve.Message)
			}
		})
	}
}
