// Package render turns the stored model into Traefik's files. Every function is
// pure: the same input gives the same bytes, nothing touches the disk, and no
// Traefik has to run, so golden files can pin the output down.
//
// The pipeline in internal/apply calls [Build], then [Model.Validate], then the
// YAML methods, so an inconsistent model is caught before any file is written.
// One invalid YAML file in Traefik's watched directory freezes every change
// (see internal/traefiktest), which is why validation is not optional.
package render

import (
	"fmt"
	"net"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	// YAML is marshalled by a library rather than formatted by hand: domains and
	// hostnames come from users and must be quoted correctly. go.yaml.in/yaml/v4
	// is the maintained successor of gopkg.in/yaml.v3 and was already in the
	// module graph through the OpenAPI tooling. Struct fields marshal in
	// declaration order and map keys sorted, which makes the output deterministic.
	"go.yaml.in/yaml/v4"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

// Names fixed by the design (docs/architecture.md section 7.3).
const (
	EntryPointWeb       = "web"
	EntryPointWebsecure = "websecure"
	EntryPointAPI       = "traefik"
	// SkipTLSVerifyTransport is the serversTransport for upstreams whose
	// certificate is not verified.
	SkipTLSVerifyTransport = "skip-tls-verify"
)

// Input is everything the renderer needs.
type Input struct {
	Settings model.Settings
	Hosts    []model.Host
	// Resolvers become the certificatesResolvers of the static config.
	Resolvers []model.Resolver
	// DynamicDir is the absolute path of the directory Traefik's file provider
	// watches. It is an input so the renderer stays free of I/O and of the
	// Panel's data directory layout.
	DynamicDir string
	// ACMEStorage is the absolute path of acme.json, where Traefik keeps issued
	// certificates. All resolvers share it: Traefik keys the entries by
	// resolver name inside the file.
	ACMEStorage string
}

// Model is the rendered configuration as typed values, before it becomes YAML.
type Model struct {
	Dynamic Dynamic
	Static  Static

	// duplicateRouters records router names produced twice. The maps cannot hold
	// both, so Build notes it here and Validate reports it.
	duplicateRouters []string
}

// Dynamic is the content of dynamic/panel.yml.
type Dynamic struct {
	HTTP HTTP `yaml:"http,omitempty"`
}

// HTTP is Traefik's "http" section. Empty maps are omitted, and with no enabled
// host the whole section is, so the file is "{}". That form was checked against
// Traefik 3.7.19: an empty section ("http: {}", or "routers: {}") is rejected with
// "http cannot be a standalone element", which would freeze every other file in
// the watched directory.
type HTTP struct {
	Routers           map[string]Router    `yaml:"routers,omitempty"`
	Services          map[string]Service   `yaml:"services,omitempty"`
	ServersTransports map[string]Transport `yaml:"serversTransports,omitempty"`
}

// Router routes requests matching Rule to Service.
type Router struct {
	Rule        string   `yaml:"rule"`
	EntryPoints []string `yaml:"entryPoints"`
	Service     string   `yaml:"service"`
}

// Service is a load balancer; v1 has exactly one server per service.
type Service struct {
	LoadBalancer LoadBalancer `yaml:"loadBalancer"`
}

// LoadBalancer lists the upstream servers.
type LoadBalancer struct {
	Servers          []Server `yaml:"servers"`
	ServersTransport string   `yaml:"serversTransport,omitempty"`
}

// Server is one upstream.
type Server struct {
	URL string `yaml:"url"`
}

// Transport configures how Traefik connects to upstreams.
type Transport struct {
	InsecureSkipVerify bool `yaml:"insecureSkipVerify"`
}

// Static is the content of traefik.yml.
type Static struct {
	Global      Global                `yaml:"global"`
	EntryPoints map[string]EntryPoint `yaml:"entryPoints"`
	Providers   Providers             `yaml:"providers"`
	API         API                   `yaml:"api"`
	// CertificatesResolvers is omitted when there are no resolvers, which keeps
	// the file identical to what earlier versions wrote (no needless restart).
	CertificatesResolvers map[string]CertificatesResolver `yaml:"certificatesResolvers,omitempty"`
}

// LetsEncryptStagingCA is the ACME directory of Let's Encrypt's staging
// environment. Without caServer Traefik uses production.
const LetsEncryptStagingCA = "https://acme-staging-v02.api.letsencrypt.org/directory"

// CertificatesResolver is one entry of Traefik's certificatesResolvers. Keys
// were checked against Traefik 3.7.19 (docs/research/pebble-acme-ci.md).
type CertificatesResolver struct {
	ACME ACME `yaml:"acme"`
}

// ACME configures one ACME resolver. Exactly one challenge is set.
type ACME struct {
	Email    string `yaml:"email"`
	CAServer string `yaml:"caServer,omitempty"`
	Storage  string `yaml:"storage"`
	// HTTPChallenge answers HTTP-01 on the named entrypoint. TLSChallenge
	// answers TLS-ALPN-01 and names no entrypoint: Traefik serves the
	// "acme-tls/1" protocol on any entrypoint with TLS. A non-nil pointer to
	// the empty struct renders as "tlsChallenge: {}", which is how Traefik
	// spells "enabled, no options".
	HTTPChallenge *HTTPChallenge `yaml:"httpChallenge,omitempty"`
	TLSChallenge  *struct{}      `yaml:"tlsChallenge,omitempty"`
}

// HTTPChallenge is the HTTP-01 challenge.
type HTTPChallenge struct {
	EntryPoint string `yaml:"entryPoint"`
}

// Global switches off Traefik's network calls home.
type Global struct {
	CheckNewVersion    bool `yaml:"checkNewVersion"`
	SendAnonymousUsage bool `yaml:"sendAnonymousUsage"`
}

// EntryPoint is a listening address.
type EntryPoint struct {
	Address string `yaml:"address"`
}

// Providers holds the file provider.
type Providers struct {
	File FileProvider `yaml:"file"`
}

// FileProvider watches a directory of dynamic config.
type FileProvider struct {
	Directory string `yaml:"directory"`
	Watch     bool   `yaml:"watch"`
}

// API is Traefik's API. The dashboard is off; the JSON API stays on the
// loopback-only entrypoint.
type API struct {
	Insecure  bool `yaml:"insecure"`
	Dashboard bool `yaml:"dashboard"`
}

// Names derived from IDs only, never from user input.
func routerName(id int64) string  { return "host-" + strconv.FormatInt(id, 10) + "-http" }
func serviceName(id int64) string { return "host-" + strconv.FormatInt(id, 10) }

// ResolverName is the name a resolver has in traefik.yml, and the one hosts
// refer to in tls.certResolver. Derived from the ID only, never from the
// user's name for it.
func ResolverName(id int64) string { return "resolver-" + strconv.FormatInt(id, 10) }

// certificatesResolvers maps resolvers to Traefik's entries.
func certificatesResolvers(in Input) map[string]CertificatesResolver {
	if len(in.Resolvers) == 0 {
		return nil
	}
	out := make(map[string]CertificatesResolver, len(in.Resolvers))
	for _, r := range in.Resolvers {
		a := ACME{Email: r.Email, Storage: in.ACMEStorage}
		if r.UseStaging {
			a.CAServer = LetsEncryptStagingCA
		}
		switch r.Challenge {
		case model.ChallengeHTTP:
			a.HTTPChallenge = &HTTPChallenge{EntryPoint: EntryPointWeb}
		case model.ChallengeTLS:
			a.TLSChallenge = &struct{}{}
		}
		out[ResolverName(r.ID)] = CertificatesResolver{ACME: a}
	}
	return out
}

// Build maps the model to Traefik's configuration. It does not validate; call
// [Model.Validate] before writing anything.
func Build(in Input) Model {
	hosts := slices.Clone(in.Hosts)
	slices.SortFunc(hosts, func(a, b model.Host) int {
		switch {
		case a.ID < b.ID:
			return -1
		case a.ID > b.ID:
			return 1
		}
		return 0
	})

	var http HTTP
	var dups []string
	for _, h := range hosts {
		// Disabled hosts are left out entirely; so are kinds the renderer does not
		// know yet (Redirection Hosts arrive in stage 5).
		if !h.Enabled || h.Kind != model.KindProxy {
			continue
		}
		if http.Routers == nil {
			http.Routers = map[string]Router{}
			http.Services = map[string]Service{}
		}
		rules := make([]string, len(h.Domains))
		for i, d := range h.Domains {
			rules[i] = "Host(`" + d + "`)"
		}
		if _, dup := http.Routers[routerName(h.ID)]; dup {
			dups = append(dups, routerName(h.ID))
		}
		http.Routers[routerName(h.ID)] = Router{
			Rule:        strings.Join(rules, " || "),
			EntryPoints: []string{EntryPointWeb},
			Service:     serviceName(h.ID),
		}
		lb := LoadBalancer{Servers: []Server{{URL: upstreamURL(h)}}}
		if h.UpstreamSkipTLSVerify {
			lb.ServersTransport = SkipTLSVerifyTransport
			if http.ServersTransports == nil {
				http.ServersTransports = map[string]Transport{}
			}
			http.ServersTransports[SkipTLSVerifyTransport] = Transport{InsecureSkipVerify: true}
		}
		http.Services[serviceName(h.ID)] = Service{LoadBalancer: lb}
	}

	return Model{
		duplicateRouters: dups,
		Dynamic:          Dynamic{HTTP: http},
		Static: Static{
			Global: Global{},
			EntryPoints: map[string]EntryPoint{
				EntryPointWeb:       {Address: ":" + strconv.Itoa(in.Settings.HTTPPort)},
				EntryPointWebsecure: {Address: ":" + strconv.Itoa(in.Settings.HTTPSPort)},
				// Loopback only. Without an explicit 127.0.0.1 here Traefik would
				// serve its unauthenticated API on every interface.
				EntryPointAPI: {Address: net.JoinHostPort("127.0.0.1", strconv.Itoa(in.Settings.APIPort))},
			},
			Providers: Providers{File: FileProvider{Directory: in.DynamicDir, Watch: true}},
			API:       API{Insecure: true, Dashboard: false},

			CertificatesResolvers: certificatesResolvers(in),
		},
	}
}

// upstreamURL joins scheme, host and port; JoinHostPort brackets IPv6 literals.
func upstreamURL(h model.Host) string {
	return h.UpstreamScheme + "://" + net.JoinHostPort(h.UpstreamHost, strconv.Itoa(h.UpstreamPort))
}

// Validate checks that the rendered model is consistent: router names are
// unique (they are map keys, so a duplicate can only come from two hosts with
// one ID, which Build flags here), every router has a rule and an existing
// service, every referenced serversTransport exists, and the static config
// points at an absolute directory. The first problem is returned.
func (m Model) Validate() error {
	h := m.Dynamic.HTTP
	if len(m.duplicateRouters) > 0 {
		return fmt.Errorf("router %q is defined more than once", m.duplicateRouters[0])
	}
	for _, name := range sortedKeys(h.Routers) {
		r := h.Routers[name]
		if strings.TrimSpace(r.Rule) == "" {
			return fmt.Errorf("router %q has an empty rule", name)
		}
		if _, ok := h.Services[r.Service]; !ok {
			return fmt.Errorf("router %q refers to service %q, which does not exist", name, r.Service)
		}
		if len(r.EntryPoints) == 0 {
			return fmt.Errorf("router %q has no entry points", name)
		}
	}
	for _, name := range sortedKeys(h.Services) {
		lb := h.Services[name].LoadBalancer
		if len(lb.Servers) == 0 {
			return fmt.Errorf("service %q has no servers", name)
		}
		if lb.ServersTransport != "" {
			if _, ok := h.ServersTransports[lb.ServersTransport]; !ok {
				return fmt.Errorf("service %q refers to serversTransport %q, which does not exist", name, lb.ServersTransport)
			}
		}
	}
	if !filepath.IsAbs(m.Static.Providers.File.Directory) {
		return fmt.Errorf("file provider directory %q is not an absolute path", m.Static.Providers.File.Directory)
	}
	for _, name := range sortedKeys(m.Static.CertificatesResolvers) {
		a := m.Static.CertificatesResolvers[name].ACME
		if strings.TrimSpace(a.Email) == "" {
			return fmt.Errorf("certificate resolver %q has no email", name)
		}
		if !filepath.IsAbs(a.Storage) {
			return fmt.Errorf("certificate resolver %q: storage %q is not an absolute path", name, a.Storage)
		}
		// Traefik refuses a resolver with no challenge ("ACME challenge not
		// specified"), which would stop it starting; with two it picks one
		// silently. Exactly one is what the Panel means.
		n := 0
		if a.HTTPChallenge != nil {
			n++
		}
		if a.TLSChallenge != nil {
			n++
		}
		if n != 1 {
			return fmt.Errorf("certificate resolver %q must have exactly one challenge, has %d", name, n)
		}
	}
	return nil
}

// DynamicYAML is the bytes of dynamic/panel.yml.
func (m Model) DynamicYAML() ([]byte, error) { return marshal(m.Dynamic) }

// StaticYAML is the bytes of traefik.yml.
func (m Model) StaticYAML() ([]byte, error) { return marshal(m.Static) }

func marshal(v any) ([]byte, error) {
	b, err := yaml.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("marshal config: %w", err)
	}
	return b, nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
