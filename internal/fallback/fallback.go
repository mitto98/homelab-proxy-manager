// Package fallback serves the page shown for domains no host is configured for,
// when an entrypoint's catch-all is model.CatchAllPage. Traefik cannot serve a
// page itself, so it forwards such requests to the Panel, replacing the path
// with [Path] so that nothing else of the Panel can be reached that way.
package fallback

import "net/http"

// Path is where the Panel serves the page. The renderer's replacePath
// middleware sends every request of a catch-all here.
const Path = "/fallback-page"

// Handler answers every request, whatever its method, with the page.
func Handler() http.Handler {
	return http.NotFoundHandler() // TODO: the page
}

// PanelURL is the URL a Traefik on the same machine reaches the Panel at, given
// the Panel's listen address (HPM_LISTEN): a listener on every interface is
// reached over loopback.
func PanelURL(listen string) (string, error) {
	return "", nil // TODO
}
