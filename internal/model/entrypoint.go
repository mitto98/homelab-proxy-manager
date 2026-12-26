package model

import (
	"net/netip"
	"strings"
	"time"
	"unicode/utf8"
)

// What an entrypoint answers for a domain no enabled host serves.
const (
	CatchAllNone    = "none"    // Traefik's plain 404
	CatchAllPage    = "page"    // the Panel's fallback page (internal/fallback)
	CatchAllForward = "forward" // the entrypoint's catch-all upstream
	// CatchAllPassthrough hands the TLS connection to the upstream undecrypted.
	CatchAllPassthrough = "passthrough"
)

// Entrypoint is an extra listening address, besides the default web/websecure
// pair from [Settings]. A host chooses which entrypoints serve it. PublicHTTPSPort
// is the port clients connect to when a router NATs it onto HTTPSPort; redirects
// send them there.
type Entrypoint struct {
	ID              int64
	Name            string
	BindIP          string
	HTTPPort        *int
	HTTPSPort       int
	PublicHTTPSPort int
	// CatchAll is what the entrypoint answers for a domain no enabled host
	// serves: CatchAllNone, CatchAllPage, CatchAllForward or
	// CatchAllPassthrough. The other CatchAll fields are the upstream of the
	// last two; CatchAllPassthrough uses only the host, the port and
	// CatchAllProxyProtocol.
	CatchAll              string
	CatchAllScheme        string
	CatchAllHost          string
	CatchAllPort          int
	CatchAllSkipTLSVerify bool
	CatchAllProxyProtocol bool
	CreatedAt             time.Time
	UpdatedAt             time.Time
}

// Normalize trims the text fields, defaults the catch-all to none, and clears
// the catch-all fields that mean nothing for the chosen answer.
func (e *Entrypoint) Normalize() {
	e.Name = strings.TrimSpace(e.Name)
	e.BindIP = strings.TrimSpace(e.BindIP)
	if e.CatchAll == "" {
		e.CatchAll = CatchAllNone
	}
	e.CatchAllScheme = strings.ToLower(strings.TrimSpace(e.CatchAllScheme))
	e.CatchAllHost = strings.ToLower(strings.TrimSpace(e.CatchAllHost))
	// Only passthrough speaks the PROXY protocol.
	if e.CatchAll != CatchAllPassthrough {
		e.CatchAllProxyProtocol = false
	}
	// Only forward and passthrough have an upstream. Clear the others so stale
	// values do not reach the database.
	if e.CatchAll == CatchAllNone || e.CatchAll == CatchAllPage {
		e.CatchAllScheme, e.CatchAllHost, e.CatchAllPort = SchemeHTTP, "", 0
		e.CatchAllSkipTLSVerify = false
		return
	}
	// The upstream does its own TLS, so there is nothing to choose.
	if e.CatchAll == CatchAllPassthrough {
		e.CatchAllScheme, e.CatchAllSkipTLSVerify = SchemeHTTP, false
		return
	}
	if e.CatchAllScheme == "" {
		e.CatchAllScheme = SchemeHTTP
	}
	// Skipping TLS checks only means something for an https upstream.
	if e.CatchAllScheme != SchemeHTTPS {
		e.CatchAllSkipTLSVerify = false
	}
}

// validateCatchAllUpstream checks the host and port of the catch-all upstream.
func (e *Entrypoint) validateCatchAllUpstream() error {
	// validateUpstreamHost returns a typed pointer, so check it before returning.
	if err := validateUpstreamHost(e.CatchAllHost); err != nil {
		err.Field = "catchAllHost"
		return err
	}
	if !validPort(e.CatchAllPort) {
		return invalid("catchAllPort", "catch-all port must be between 1 and 65535")
	}
	return nil
}

// Validate checks a normalized entrypoint. Name uniqueness is the store's job,
// since it needs the other rows.
func (e *Entrypoint) Validate() error {
	if n := utf8.RuneCountInString(e.Name); n < 1 || n > 64 {
		return invalid("name", "name must be between 1 and 64 characters")
	}
	// "" means every interface; anything else must be a plain address.
	if e.BindIP != "" {
		a, err := netip.ParseAddr(e.BindIP)
		if err != nil || a.Zone() != "" {
			return invalid("bindIp", "%q is not an IP address", e.BindIP)
		}
	}
	if e.HTTPPort != nil {
		if !validPort(*e.HTTPPort) {
			return invalid("httpPort", "HTTP port must be between 1 and 65535")
		}
		if *e.HTTPPort == e.HTTPSPort {
			return invalid("httpPort", "HTTP and HTTPS ports must differ")
		}
	}
	if !validPort(e.HTTPSPort) {
		return invalid("httpsPort", "HTTPS port must be between 1 and 65535")
	}
	// 0 means "same as the HTTPS port".
	if e.PublicHTTPSPort != 0 && !validPort(e.PublicHTTPSPort) {
		return invalid("publicHttpsPort", "public HTTPS port must be 0 or between 1 and 65535")
	}
	// "" is the same as none, for entrypoints built without the field.
	switch e.CatchAll {
	case "", CatchAllNone, CatchAllPage:
	case CatchAllForward:
		if e.CatchAllScheme != SchemeHTTP && e.CatchAllScheme != SchemeHTTPS {
			return invalid("catchAllScheme", "catch-all scheme must be %q or %q", SchemeHTTP, SchemeHTTPS)
		}
		return e.validateCatchAllUpstream()
	case CatchAllPassthrough:
		return e.validateCatchAllUpstream()
	default:
		return invalid("catchAll", "catch-all must be %q, %q, %q or %q",
			CatchAllNone, CatchAllPage, CatchAllForward, CatchAllPassthrough)
	}
	return nil
}

func validPort(p int) bool { return p >= 1 && p <= 65535 }

// Bind is a port on one address, or on every interface when IP is the zero
// netip.Addr. Two binds clash when they cannot both listen (see Clashes).
type Bind struct {
	IP   netip.Addr
	Port int
}

// Clashes reports whether b and o cannot both listen: they have the same port,
// and either one is on every interface or both are on the same address.
func (b Bind) Clashes(o Bind) bool {
	return b.Port == o.Port && (!b.IP.IsValid() || !o.IP.IsValid() || b.IP == o.IP)
}

// Binds returns the listeners of a validated entrypoint: its plain-HTTP one when
// it has an HTTP port, then its HTTPS one.
func (e Entrypoint) Binds() []Bind {
	ip, _ := netip.ParseAddr(e.BindIP) // "" is the zero Addr: every interface
	var out []Bind
	if e.HTTPPort != nil {
		out = append(out, Bind{IP: ip, Port: *e.HTTPPort})
	}
	return append(out, Bind{IP: ip, Port: e.HTTPSPort})
}

// ACMEHTTPPort is the port a CA connects to for the HTTP-01 challenge. RFC 8555
// fixes it; it is not configurable on the CA side.
const ACMEHTTPPort = 80

// HTTPChallengeEntrypoint picks the entrypoint Traefik answers HTTP-01 on:
// the first one listening on plain HTTP port 80, which is where the CA
// connects, otherwise the first one with any HTTP port (a router forwarding
// port 80 to it). ok is false when no entrypoint has an HTTP port. es is in
// id order.
func HTTPChallengeEntrypoint(es []Entrypoint) (e Entrypoint, ok bool) {
	for _, c := range es {
		if c.HTTPPort != nil && *c.HTTPPort == ACMEHTTPPort {
			return c, true
		}
	}
	for _, c := range es {
		if c.HTTPPort != nil {
			return c, true
		}
	}
	return Entrypoint{}, false
}
