package traefiktest

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// TXTRelay is a tiny HTTP server that speaks lego's "httpreq" DNS provider
// protocol and publishes the records to the DNS mock next to Pebble, so Traefik
// can solve DNS-01 with no real DNS provider. Traefik is pointed at it with
// HTTPREQ_ENDPOINT=<URL>.
//
// httpreq rather than "exec": the Panel refuses exec (docs/architecture.md 7.6),
// and a test should configure Traefik the way a user can. The relay maps
//
//	POST /present {"fqdn","value"}  ->  challtestsrv POST /set-txt   (appends)
//	POST /cleanup {"fqdn","value"}  ->  challtestsrv POST /clear-txt (all values of the host)
//
// (docs/research/dns01-wildcard-ci.md, section 1). Because clear-txt drops every
// value of a name, one relay must serve one issuance at a time.
type TXTRelay struct {
	// URL is the endpoint for HTTPREQ_ENDPOINT.
	URL string

	mu    sync.Mutex
	calls []string
}

// Calls returns the requests handled so far as "present <fqdn> <value>" and
// "cleanup <fqdn>" lines, in order.
func (r *TXTRelay) Calls() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.calls...)
}

// StartTXTRelay starts the relay on a loopback port; it stops with the test.
func (p *Pebble) StartTXTRelay(t testing.TB) *TXTRelay {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for the TXT relay: %v", err)
	}
	r := &TXTRelay{URL: "http://" + ln.Addr().String()}
	// A direct client: the sandbox's HTTPS_PROXY must not see loopback traffic.
	direct := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil}}

	forward := func(path string, body map[string]string) error {
		b, _ := json.Marshal(body)
		resp, err := direct.Post("http://"+p.DNSMgmtAddr+path, "application/json", strings.NewReader(string(b)))
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<10))
			return fmt.Errorf("challtestsrv %s: %d %s", path, resp.StatusCode, msg)
		}
		return nil
	}
	mux := http.NewServeMux()
	handle := func(route, path, label string, withValue bool) {
		mux.HandleFunc("POST "+route, func(w http.ResponseWriter, req *http.Request) {
			var msg struct{ FQDN, Value string }
			if err := json.NewDecoder(io.LimitReader(req.Body, 1<<16)).Decode(&msg); err != nil || msg.FQDN == "" {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			// challtestsrv requires the trailing dot; lego sends it already.
			host := strings.TrimSuffix(msg.FQDN, ".") + "."
			body := map[string]string{"host": host}
			line := label + " " + host
			if withValue {
				body["value"] = msg.Value
				line += " " + msg.Value
			}
			r.mu.Lock()
			r.calls = append(r.calls, line)
			r.mu.Unlock()
			if err := forward(path, body); err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			w.WriteHeader(http.StatusOK)
		})
	}
	handle("/present", "/set-txt", "present", true)
	handle("/cleanup", "/clear-txt", "cleanup", false)

	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return r
}
