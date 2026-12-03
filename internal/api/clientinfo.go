package api

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// The Panel is normally reached in one of two ways: directly over plain HTTP,
// or through Traefik (a Proxy Host that points at the Panel), which terminates
// TLS and forwards over a local connection. Two things depend on telling these
// apart: whether the session cookie is Secure, and which address a failed
// sign-in is counted against. Both read forwarding headers, and a header is
// only as honest as whoever sent it, so the rule is:
//
//	Forwarding headers (X-Forwarded-Proto, X-Forwarded-For) are believed only
//	when the TCP peer of the request is a loopback address (127.0.0.0/8 or
//	::1), i.e. a proxy on the same host as the Panel. From any other peer they
//	are ignored, as if absent.
//
// Loopback is the only trusted peer on purpose: it needs no configuration and
// cannot be spoofed from another machine (the kernel does not deliver a
// packet from 127.0.0.1 that arrived on a network interface). A proxy on
// another host or in another container (for example Traefik in a separate
// Docker container) connects from a non-loopback address, so its headers are
// not trusted: the cookie stays non-Secure and every user shares the proxy's
// address for the sign-in limit. That fails safe; it is documented in
// docs/user/security.md.

// peerHost returns the host part of the TCP peer address.
func peerHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// trustedPeer reports whether r came from a trusted local proxy.
func trustedPeer(r *http.Request) bool {
	ip, err := netip.ParseAddr(peerHost(r))
	return err == nil && ip.Unmap().IsLoopback()
}

// lastForwarded returns the last element of a (possibly repeated, possibly
// comma-separated) forwarding header: the one written by the proxy closest to
// the Panel, which is the one we trust. Earlier elements are whatever the
// client sent.
func lastForwarded(r *http.Request, name string) string {
	vals := r.Header.Values(name)
	if len(vals) == 0 {
		return ""
	}
	last := vals[len(vals)-1]
	if i := strings.LastIndex(last, ","); i >= 0 {
		last = last[i+1:]
	}
	return strings.TrimSpace(last)
}

// requestIsHTTPS reports whether the client's connection to the Panel's front
// door is TLS: the request itself is TLS, or a trusted local proxy says so.
func requestIsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return trustedPeer(r) && strings.EqualFold(lastForwarded(r, "X-Forwarded-Proto"), "https")
}

// clientAddr returns the address a request is attributed to for the sign-in
// limit: the TCP peer, or, from a trusted local proxy, the client address that
// proxy appended to X-Forwarded-For (an unparsable value falls back to the peer).
func clientAddr(r *http.Request) string {
	if trustedPeer(r) {
		if ip, err := netip.ParseAddr(lastForwarded(r, "X-Forwarded-For")); err == nil {
			return ip.Unmap().String()
		}
	}
	return peerHost(r)
}
