package model

import (
	"errors"
	"strings"
	"testing"
)

type passthroughFields struct {
	catchAllFields
	proxy bool
}

func passthroughEntrypoint() Entrypoint {
	e := entrypoint()
	e.CatchAll, e.CatchAllScheme, e.CatchAllHost, e.CatchAllPort = CatchAllPassthrough, "http", "nas.lan", 443
	return e
}

func TestEntrypointNormalizePassthrough(t *testing.T) {
	full := func(mode string) passthroughFields {
		return passthroughFields{catchAllFields{mode, "https", "nas.lan", 8443, true}, true}
	}
	kept := passthroughFields{catchAllFields{CatchAllPassthrough, "http", "nas.lan", 8443, false}, true}
	cleared := func(mode string) passthroughFields {
		return passthroughFields{catchAllFields: catchAllFields{mode: mode, scheme: "http"}}
	}
	for name, tc := range map[string]struct{ in, want passthroughFields }{
		"keeps host, port and PROXY protocol": {full(CatchAllPassthrough), kept},
		"trims and lowers the host": {
			passthroughFields{catchAllFields{CatchAllPassthrough, " FTP ", "  NAS.Lan\t", 8443, true}, true}, kept},
		"PROXY protocol stays off": {
			passthroughFields{catchAllFields: catchAllFields{mode: CatchAllPassthrough, host: "nas", port: 443}},
			passthroughFields{catchAllFields: catchAllFields{CatchAllPassthrough, "http", "nas", 443, false}}},
		"empty mode clears": {full(""), cleared(CatchAllNone)},
		"none clears":       {full(CatchAllNone), cleared(CatchAllNone)},
		"page clears":       {full(CatchAllPage), cleared(CatchAllPage)},
		"forward clears only PROXY protocol": {full(CatchAllForward),
			passthroughFields{catchAllFields: catchAllFields{CatchAllForward, "https", "nas.lan", 8443, true}}},
	} {
		t.Run(name, func(t *testing.T) {
			e := entrypoint()
			e.CatchAll, e.CatchAllScheme, e.CatchAllHost = tc.in.mode, tc.in.scheme, tc.in.host
			e.CatchAllPort, e.CatchAllSkipTLSVerify, e.CatchAllProxyProtocol = tc.in.port, tc.in.skip, tc.in.proxy
			e.Normalize()
			if got := (passthroughFields{catchAllOf(e), e.CatchAllProxyProtocol}); got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestEntrypointValidateAcceptsPassthrough(t *testing.T) {
	for name, mutate := range map[string]func(*Entrypoint){
		"name":           func(e *Entrypoint) {},
		"ipv4":           func(e *Entrypoint) { e.CatchAllHost = "192.168.1.20" },
		"ipv6":           func(e *Entrypoint) { e.CatchAllHost = "fd00::1" },
		"port 1":         func(e *Entrypoint) { e.CatchAllPort = 1 },
		"port 65535":     func(e *Entrypoint) { e.CatchAllPort = 65535 },
		"PROXY protocol": func(e *Entrypoint) { e.CatchAllProxyProtocol = true },
		"no HTTP port":   func(e *Entrypoint) { e.HTTPPort = nil },
	} {
		t.Run(name, func(t *testing.T) {
			e := passthroughEntrypoint()
			mutate(&e)
			e.Normalize()
			if err := e.Validate(); err != nil {
				t.Fatalf("want valid, got %v", err)
			}
		})
	}
}

func TestEntrypointValidateRejectsBadPassthrough(t *testing.T) {
	for name, tc := range map[string]struct {
		host  string
		port  int
		field string
	}{
		"no host":        {"  ", 443, "catchAllHost"},
		"url as host":    {"https://nas", 443, "catchAllHost"},
		"host with port": {"nas:443", 443, "catchAllHost"},
		"bracketed ipv6": {"[fd00::1]", 443, "catchAllHost"},
		"no port":        {"nas", 0, "catchAllPort"},
		"negative port":  {"nas", -1, "catchAllPort"},
		"port 65536":     {"nas", 65536, "catchAllPort"},
	} {
		t.Run(name, func(t *testing.T) {
			e := passthroughEntrypoint()
			e.CatchAllHost, e.CatchAllPort = tc.host, tc.port
			e.Normalize()
			var ve *ValidationError
			if err := e.Validate(); !errors.As(err, &ve) || ve.Field != tc.field {
				t.Fatalf("got %v, want an error on field %q", err, tc.field)
			}
		})
	}
}

func TestEntrypointUnknownCatchAllNamesEveryAnswer(t *testing.T) {
	e := entrypoint()
	e.CatchAll = "redirect"
	err := e.Validate()
	if err == nil {
		t.Fatal("want an error")
	}
	for _, mode := range []string{CatchAllNone, CatchAllPage, CatchAllForward, CatchAllPassthrough} {
		if !strings.Contains(err.Error(), `"`+mode+`"`) {
			t.Errorf("error %q does not name %q", err, mode)
		}
	}
}
