package render

// The catch-all that passes TLS through: a TCP router for HTTPS and a temporary
// redirect for plain HTTP (docs/specs/catch-all-passthrough.md).

import (
	"slices"
	"strings"
	"testing"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

func passthroughEP(host string, port int, proxyProtocol bool) model.Entrypoint {
	e := defaultEP()
	e.CatchAll, e.CatchAllScheme = model.CatchAllPassthrough, "http"
	e.CatchAllHost, e.CatchAllPort, e.CatchAllProxyProtocol = host, port, proxyProtocol
	return e
}

func TestPassthroughGolden(t *testing.T) {
	secure := proxy(2, true, "10.0.0.2", 80, "secure.example.com")
	resolver := int64(2)
	secure.ACMEResolverID, secure.ForceHTTPS = &resolver, true
	second := passthroughEP("10.0.0.30", 443, true)
	second.ID, second.Name, second.HTTPPort, second.HTTPSPort = 2, "two", ptrInt(8080), 8443

	cases := []struct {
		name  string
		eps   []model.Entrypoint
		hosts []model.Host
	}{
		{"passthrough", []model.Entrypoint{passthroughEP("10.0.0.20", 8443, false)}, nil},
		{"passthrough-https-only", []model.Entrypoint{httpsOnly(passthroughEP("10.0.0.20", 8443, false))}, nil},
		{"passthrough-proxy-protocol", []model.Entrypoint{passthroughEP("nas.lan", 443, true)}, nil},
		{"passthrough-ipv6", []model.Entrypoint{passthroughEP("2001:db8::20", 8443, false)}, nil},
		{"passthrough-with-hosts", []model.Entrypoint{passthroughEP("10.0.0.20", 8443, false)}, []model.Host{
			proxy(1, true, "10.0.0.1", 80, "plain.example.com"),
			secure,
			proxy(3, false, "10.0.0.3", 80, "off.example.com"),
		}},
		{"passthrough-two-entrypoints", []model.Entrypoint{pageEP(), second}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, err := buildForCatchAll(t, tc.eps, tc.hosts...).DynamicYAML()
			if err != nil {
				t.Fatal(err)
			}
			golden(t, "dynamic-"+tc.name, b)
		})
	}
}

// The redirect goes to the public HTTPS port, or to the HTTPS port when there
// is none, and names no port for 443.
func TestPassthroughRedirectPort(t *testing.T) {
	for _, tc := range []struct {
		https, public int
		want          string
	}{
		{443, 0, ""},
		{8443, 0, "8443"},
		{8443, 443, ""},
		{443, 4443, "4443"},
	} {
		e := passthroughEP("10.0.0.20", 8443, false)
		e.HTTPSPort, e.PublicHTTPSPort = tc.https, tc.public
		m := buildForCatchAll(t, []model.Entrypoint{e})
		rs := m.Dynamic.HTTP.Middlewares["ep-1-catchall-redirect"].RedirectScheme
		if rs == nil || rs.Scheme != "https" || rs.Port != tc.want || rs.Permanent {
			t.Errorf("https %d, public %d: redirect %+v, want a temporary one to port %q", tc.https, tc.public, rs, tc.want)
		}
	}
}

// Entrypoints that send the PROXY protocol share one transport.
func TestPassthroughSharedTransport(t *testing.T) {
	a := passthroughEP("10.0.0.20", 443, true)
	b := a
	b.ID, b.Name, b.HTTPPort, b.HTTPSPort = 2, "two", ptrInt(8080), 8443
	m := buildForCatchAll(t, []model.Entrypoint{a, b})
	if len(m.Dynamic.TCP.ServersTransports) != 1 {
		t.Errorf("transports: %+v", m.Dynamic.TCP.ServersTransports)
	}
	for _, n := range []string{"ep-1-catchall", "ep-2-catchall"} {
		if got := m.Dynamic.TCP.Services[n].LoadBalancer.ServersTransport; got != ProxyProtocolTransport {
			t.Errorf("%s transport = %q", n, got)
		}
	}
}

// Validate is checked on a TCP section written by hand, so it does not depend
// on what Build renders.
func TestPassthroughValidate(t *testing.T) {
	const router, service = "ep-1-catchall-tls", "ep-1-catchall"
	cases := []struct {
		name   string
		break_ func(*TCP, *TCPRouter, *TCPService)
		want   string // part of the error, "" for a valid section
	}{
		{"valid", func(*TCP, *TCPRouter, *TCPService) {}, ""},
		{"empty rule", func(_ *TCP, r *TCPRouter, _ *TCPService) { r.Rule = " " }, router},
		{"no entrypoints", func(_ *TCP, r *TCPRouter, _ *TCPService) { r.EntryPoints = nil }, router},
		{"missing service", func(_ *TCP, r *TCPRouter, _ *TCPService) { r.Service = "gone" }, "gone"},
		{"no servers", func(_ *TCP, _ *TCPRouter, s *TCPService) { s.LoadBalancer.Servers = nil }, service},
		{"empty address", func(_ *TCP, _ *TCPRouter, s *TCPService) {
			s.LoadBalancer.Servers = slices.Clone(s.LoadBalancer.Servers)
			s.LoadBalancer.Servers[0].Address = " "
		}, service},
		{"missing transport", func(c *TCP, _ *TCPRouter, _ *TCPService) { c.ServersTransports = nil }, ProxyProtocolTransport},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := buildForCatchAll(t, []model.Entrypoint{defaultEP()})
			r := TCPRouter{Rule: "HostSNI(`*`)", EntryPoints: []string{"ep-1-websecure"}, Service: service,
				TLS: TCPRouterTLS{Passthrough: true}}
			s := TCPService{LoadBalancer: TCPLoadBalancer{Servers: []TCPServer{{Address: "10.0.0.20:443"}},
				ServersTransport: ProxyProtocolTransport}}
			c := TCP{ServersTransports: map[string]TCPTransport{ProxyProtocolTransport: {ProxyProtocol: ProxyProtocol{Version: 2}}}}
			tc.break_(&c, &r, &s)
			c.Routers = map[string]TCPRouter{router: r}
			c.Services = map[string]TCPService{service: s}
			m.Dynamic.TCP = c
			err := m.Validate()
			switch {
			case tc.want == "" && err != nil:
				t.Errorf("Validate: %v", err)
			case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
				t.Errorf("Validate = %v, want an error naming %q", err, tc.want)
			}
		})
	}
}
