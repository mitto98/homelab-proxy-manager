// Package fallback serves the page shown for domains no host is configured for,
// when an entrypoint's catch-all is model.CatchAllPage. Traefik cannot serve a
// page itself, so it forwards such requests to the Panel, replacing the path
// with [Path] so that nothing else of the Panel can be reached that way.
package fallback

import (
	_ "embed"
	"fmt"
	"net"
	"net/http"
	"strconv"
)

// Path is where the Panel serves the page. The renderer's replacePath
// middleware sends every request of a catch-all here.
const Path = "/fallback-page"

// page is embedded so the Panel needs no files on disk to serve it.
//
//go:embed page.html
var page []byte

// Handler answers every request, whatever its method, with the page.
func Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Type", "text/html; charset=utf-8")
		// Never cache it: a host may be added later and must work at once.
		h.Set("Cache-Control", "no-store")
		// The page needs no scripts, images or fonts, so block everything else.
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
		h.Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusNotFound)
		// HEAD gets the same headers, with no body.
		if r.Method != http.MethodHead {
			_, _ = w.Write(page)
		}
	})
}

// PanelURL is the URL a Traefik on the same machine reaches the Panel at, given
// the Panel's listen address (HPM_LISTEN): a listener on every interface is
// reached over loopback.
func PanelURL(listen string) (string, error) {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "", fmt.Errorf("listen address %q: %w", listen, err)
	}
	n, err := net.LookupPort("tcp", port)
	if err != nil {
		return "", fmt.Errorf("listen address %q: port: %w", listen, err)
	}
	if n < 1 || n > 65535 {
		return "", fmt.Errorf("listen address %q: port %d out of range", listen, n)
	}
	// An empty host or an unspecified address listens on every interface;
	// loopback reaches it too.
	if host == "" {
		host = "127.0.0.1"
	} else if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, strconv.Itoa(n)), nil
}
