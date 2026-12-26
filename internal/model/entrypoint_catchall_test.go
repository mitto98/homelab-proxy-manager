package model

import (
	"errors"
	"testing"
)

type catchAllFields struct {
	mode, scheme, host string
	port               int
	skip               bool
}

func catchAllOf(e Entrypoint) catchAllFields {
	return catchAllFields{e.CatchAll, e.CatchAllScheme, e.CatchAllHost, e.CatchAllPort, e.CatchAllSkipTLSVerify}
}

func forwardEntrypoint() Entrypoint {
	e := entrypoint()
	e.CatchAll, e.CatchAllScheme, e.CatchAllHost, e.CatchAllPort = CatchAllForward, "http", "nas.lan", 8080
	return e
}

func TestEntrypointNormalizeCatchAll(t *testing.T) {
	cleared := func(mode string) catchAllFields { return catchAllFields{mode: mode, scheme: "http"} }
	full := func(mode string) catchAllFields { return catchAllFields{mode, "https", "nas.lan", 8443, true} }
	for name, tc := range map[string]struct{ in, want catchAllFields }{
		"empty is none":          {catchAllFields{}, cleared(CatchAllNone)},
		"empty mode clears":      {full(""), cleared(CatchAllNone)},
		"none clears upstream":   {full(CatchAllNone), cleared(CatchAllNone)},
		"page clears upstream":   {full(CatchAllPage), cleared(CatchAllPage)},
		"forward keeps upstream": {full(CatchAllForward), full(CatchAllForward)},
		"forward trims and lowers": {
			catchAllFields{CatchAllForward, " HTTPS\t", "  NAS.Lan ", 8443, true}, full(CatchAllForward)},
		"forward defaults scheme": {
			catchAllFields{mode: CatchAllForward, host: "nas", port: 80},
			catchAllFields{mode: CatchAllForward, scheme: "http", host: "nas", port: 80}},
		"http clears skip": {
			catchAllFields{CatchAllForward, "http", "nas", 80, true},
			catchAllFields{CatchAllForward, "http", "nas", 80, false}},
	} {
		t.Run(name, func(t *testing.T) {
			e := entrypoint()
			e.CatchAll, e.CatchAllScheme, e.CatchAllHost = tc.in.mode, tc.in.scheme, tc.in.host
			e.CatchAllPort, e.CatchAllSkipTLSVerify = tc.in.port, tc.in.skip
			e.Normalize()
			if got := catchAllOf(e); got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestEntrypointValidateAcceptsCatchAll(t *testing.T) {
	for name, mutate := range map[string]func(*Entrypoint){
		"none":            func(e *Entrypoint) { *e = entrypoint(); e.CatchAll = CatchAllNone },
		"page":            func(e *Entrypoint) { *e = entrypoint(); e.CatchAll = CatchAllPage },
		"forward":         func(e *Entrypoint) {},
		"https and skip":  func(e *Entrypoint) { e.CatchAllScheme, e.CatchAllSkipTLSVerify = "https", true },
		"ipv4":            func(e *Entrypoint) { e.CatchAllHost = "192.168.1.20" },
		"ipv6":            func(e *Entrypoint) { e.CatchAllHost = "fd00::1" },
		"underscore name": func(e *Entrypoint) { e.CatchAllHost = "my_app" },
		"port 1":          func(e *Entrypoint) { e.CatchAllPort = 1 },
		"port 65535":      func(e *Entrypoint) { e.CatchAllPort = 65535 },
	} {
		t.Run(name, func(t *testing.T) {
			e := forwardEntrypoint()
			mutate(&e)
			e.Normalize()
			if err := e.Validate(); err != nil {
				t.Fatalf("want valid, got %v", err)
			}
		})
	}
}

func TestEntrypointValidateRejectsBadCatchAll(t *testing.T) {
	for name, tc := range map[string]struct {
		mutate func(*Entrypoint)
		field  string
	}{
		"unknown mode":   {func(e *Entrypoint) { e.CatchAll = "redirect" }, "catchAll"},
		"unknown scheme": {func(e *Entrypoint) { e.CatchAllScheme = "ftp" }, "catchAllScheme"},
		"no host":        {func(e *Entrypoint) { e.CatchAllHost = "  " }, "catchAllHost"},
		"url as host":    {func(e *Entrypoint) { e.CatchAllHost = "http://nas" }, "catchAllHost"},
		"host with port": {func(e *Entrypoint) { e.CatchAllHost = "nas:80" }, "catchAllHost"},
		"bracketed ipv6": {func(e *Entrypoint) { e.CatchAllHost = "[fd00::1]" }, "catchAllHost"},
		"zoned ipv6":     {func(e *Entrypoint) { e.CatchAllHost = "fe80::1%eth0" }, "catchAllHost"},
		"invalid ipv4":   {func(e *Entrypoint) { e.CatchAllHost = "999.1.1.1" }, "catchAllHost"},
		"no port":        {func(e *Entrypoint) { e.CatchAllPort = 0 }, "catchAllPort"},
		"negative port":  {func(e *Entrypoint) { e.CatchAllPort = -1 }, "catchAllPort"},
		"port 65536":     {func(e *Entrypoint) { e.CatchAllPort = 65536 }, "catchAllPort"},
	} {
		t.Run(name, func(t *testing.T) {
			e := forwardEntrypoint()
			tc.mutate(&e)
			e.Normalize()
			var ve *ValidationError
			if err := e.Validate(); !errors.As(err, &ve) || ve.Field != tc.field {
				t.Fatalf("got %v, want an error on field %q", err, tc.field)
			}
		})
	}
}
