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
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	// YAML is marshalled by a library rather than formatted by hand: domains and
	// hostnames come from users and must be quoted correctly. go.yaml.in/yaml/v4
	// is the maintained successor of gopkg.in/yaml.v3 and was already in the
	// module graph through the OpenAPI tooling. Struct fields marshal in
	// declaration order and map keys sorted, which makes the output deterministic.
	"go.yaml.in/yaml/v4"

	"github.com/mitto98/homelab-proxy-manager/internal/fallback"
	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

// Names fixed by the design (docs/architecture.md section 7.3).
const (
	EntryPointAPI = "traefik"
	// SkipTLSVerifyTransport is the serversTransport for upstreams whose
	// certificate is not verified.
	SkipTLSVerifyTransport = "skip-tls-verify"
	// ProxyProtocolTransport is the TCP serversTransport for upstreams that get
	// the client's address with the PROXY protocol.
	ProxyProtocolTransport = "proxy-protocol"
	// TraefikLogFile and AccessLogFile are the names of the log files under
	// Input.LogsDir.
	TraefikLogFile = "traefik.log"
	AccessLogFile  = "access.log"
)

// Input is everything the renderer needs.
type Input struct {
	Settings model.Settings
	Hosts    []model.Host
	// Entrypoints are the extra listeners hosts may be served on, besides the
	// default web/websecure pair. Each one renders its own Traefik entrypoints
	// (see [entryPointName]).
	Entrypoints []model.Entrypoint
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
	// Certificates holds the content of the custom certificates hosts may use.
	// Only those an enabled host references are rendered.
	Certificates []Certificate
	// AccessLists are the lists hosts may reference. Only those an enabled host
	// uses are rendered, and a list with no users and no rules renders nothing.
	AccessLists []model.AccessList
	// CertsDir is the absolute path of the directory the certificate files are
	// written to, a sibling of DynamicDir (see [CertFileName]).
	CertsDir string
	// DNSProvider is the lego name of the instance's DNS challenge provider
	// (settings), "" when none is set. Every resolver with the dns challenge
	// names it as dnsChallenge.provider; the credentials travel in traefik.env.
	DNSProvider string
	// LogsDir is the absolute path of the directory Traefik writes its log files
	// to. Empty means Traefik logs to stdout.
	LogsDir string
	// PanelURL is where Traefik reaches the Panel's own HTTP server, such as
	// "http://127.0.0.1:81". Entrypoints whose catch-all is the fallback page
	// forward there.
	PanelURL string
}

// Certificate is a custom certificate as the renderer needs it. Combined is the
// certificate chain followed by the private key, as one PEM: the content of the
// file Traefik reads. The renderer never sees the encrypted key; decrypting is
// the apply pipeline's job. An empty Combined means the key could not be read
// (for example secret.key was replaced): the certificate is then left out and
// Traefik serves its default certificate for the host, instead of the Panel
// failing to publish anything.
type Certificate struct {
	ID       int64
	Combined []byte
}

// CertFile is a file the apply pipeline must write under CertsDir before it
// writes the dynamic file.
type CertFile struct {
	Name    string
	Content []byte
}

// CertFileName is the name of a custom certificate's file: its id and the first
// 8 hex digits of the sha256 of the content. Traefik reads certificate files
// only while it rebuilds its configuration, and only events in the dynamic
// directory trigger that, so a replaced certificate must change the text of
// panel.yml; the hash in the name does that (docs/architecture.md section 7.3).
func CertFileName(id int64, content []byte) string {
	sum := sha256.Sum256(content)
	return strconv.FormatInt(id, 10) + "-" + hex.EncodeToString(sum[:4]) + ".pem"
}

// Model is the rendered configuration as typed values, before it becomes YAML.
type Model struct {
	Dynamic Dynamic
	Static  Static
	// CertFiles are the certificate files Dynamic.TLS refers to, by name.
	CertFiles []CertFile

	// duplicateRouters records the router stems ("host-<id>") of host ids given
	// twice. The maps cannot hold both, so Build notes it here and Validate
	// reports it.
	duplicateRouters []string
	// missingLists records hosts that name an Access List the input lacks. The
	// host would load without its restriction, so Validate refuses it.
	missingLists []string
	// badRedirects records Redirection Hosts whose target the renderer refused
	// (the model validates targets before they are stored, so this is a
	// stored value that no longer parses).
	badRedirects []string
	// missingEntrypoints records hosts that name an extra entrypoint the input
	// lacks; the host would silently lose that listener.
	missingEntrypoints []string
	// missingCerts records custom certificate ids an enabled host references
	// that the input does not hold.
	missingCerts []int64
}

// Dynamic is the content of dynamic/panel.yml.
type Dynamic struct {
	HTTP HTTP `yaml:"http,omitempty"`
	// TCP is omitted unless an entrypoint passes TLS through.
	TCP TCP `yaml:"tcp,omitempty"`
	// TLS lists the custom certificates. Omitted when there are none, so a
	// Panel without custom certificates writes the same bytes as before.
	TLS *TLS `yaml:"tls,omitempty"`
}

// TLS is Traefik's "tls" section of the dynamic configuration.
type TLS struct {
	Certificates []TLSCertificate `yaml:"certificates"`
}

// TLSCertificate names the files of one certificate. CertFile and KeyFile are
// the same combined PEM: Traefik finds each block by type (spike 4.2).
type TLSCertificate struct {
	CertFile string `yaml:"certFile"`
	KeyFile  string `yaml:"keyFile"`
}

// HTTP is Traefik's "http" section. Empty maps are omitted, and with no enabled
// host and no HTTP catch-all the whole section is, so the file is "{}". That form
// was checked against Traefik 3.7.19: an empty section ("http: {}", or
// "routers: {}") is rejected with "http cannot be a standalone element", which
// would freeze every other file in the watched directory.
type HTTP struct {
	Routers           map[string]Router     `yaml:"routers,omitempty"`
	Middlewares       map[string]Middleware `yaml:"middlewares,omitempty"`
	Services          map[string]Service    `yaml:"services,omitempty"`
	ServersTransports map[string]Transport  `yaml:"serversTransports,omitempty"`
}

// TCP is Traefik's "tcp" section. Like [HTTP], it must be omitted when empty.
type TCP struct {
	Routers           map[string]TCPRouter    `yaml:"routers,omitempty"`
	Services          map[string]TCPService   `yaml:"services,omitempty"`
	ServersTransports map[string]TCPTransport `yaml:"serversTransports,omitempty"`
}

// TCPRouter routes TLS connections matching Rule (by SNI) to Service.
type TCPRouter struct {
	Rule        string       `yaml:"rule"`
	EntryPoints []string     `yaml:"entryPoints"`
	Service     string       `yaml:"service"`
	TLS         TCPRouterTLS `yaml:"tls"`
}

// TCPRouterTLS with Passthrough leaves the connection encrypted.
type TCPRouterTLS struct {
	Passthrough bool `yaml:"passthrough"`
}

// TCPService is a TCP load balancer with one server.
type TCPService struct {
	LoadBalancer TCPLoadBalancer `yaml:"loadBalancer"`
}

// TCPLoadBalancer lists the upstream servers.
type TCPLoadBalancer struct {
	Servers          []TCPServer `yaml:"servers"`
	ServersTransport string      `yaml:"serversTransport,omitempty"`
}

// TCPServer is one upstream, as host:port.
type TCPServer struct {
	Address string `yaml:"address"`
}

// TCPTransport configures how Traefik connects to TCP upstreams.
type TCPTransport struct {
	ProxyProtocol ProxyProtocol `yaml:"proxyProtocol"`
}

// ProxyProtocol sends the client's address ahead of the connection's bytes.
type ProxyProtocol struct {
	Version int `yaml:"version"`
}

// Router routes requests matching Rule to Service.
type Router struct {
	Rule        string   `yaml:"rule"`
	EntryPoints []string `yaml:"entryPoints"`
	Service     string   `yaml:"service"`
	// Priority orders overlapping rules, higher first. 0 leaves Traefik's
	// default, the length of the rule.
	Priority    int        `yaml:"priority,omitempty"`
	Middlewares []string   `yaml:"middlewares,omitempty"`
	TLS         *RouterTLS `yaml:"tls,omitempty"`
}

// RouterTLS turns on TLS for a router. CertResolver names an entry of the
// static config's certificatesResolvers ([ResolverName]); it is empty for a
// router that uses a custom certificate, which Traefik picks by SNI from the
// certificates of the "tls" section ("tls: {}").
//
// Domains is set for a host with a wildcard domain: Traefik then requests the
// certificates named here instead of deriving names from the rule, and it is
// the only way to put a wildcard and its apex into one certificate. It sits in
// the router's tls block, not in a top-level "tls:" section (checked against a
// live Traefik by internal/api/wildcard_traefik_test.go).
type RouterTLS struct {
	CertResolver string      `yaml:"certResolver,omitempty"`
	Domains      []TLSDomain `yaml:"domains,omitempty"`
}

// TLSDomain is one certificate request: Main and its subject alternative names.
type TLSDomain struct {
	Main string   `yaml:"main"`
	SANs []string `yaml:"sans,omitempty"`
}

// Middleware is one middleware; exactly one field is set.
type Middleware struct {
	RedirectScheme *RedirectScheme `yaml:"redirectScheme,omitempty"`
	RedirectRegex  *RedirectRegex  `yaml:"redirectRegex,omitempty"`
	Headers        *Headers        `yaml:"headers,omitempty"`
	IPAllowList    *IPAllowList    `yaml:"ipAllowList,omitempty"`
	BasicAuth      *BasicAuth      `yaml:"basicAuth,omitempty"`
	ReplacePath    *ReplacePath    `yaml:"replacePath,omitempty"`
}

// ReplacePath replaces the whole request path.
type ReplacePath struct {
	Path string `yaml:"path"`
}

// IPAllowList lets only the listed networks through (allow-only: Traefik has
// no deny-list middleware).
type IPAllowList struct {
	SourceRange []string `yaml:"sourceRange"`
}

// BasicAuth asks for credentials. Users are "name:bcrypt-hash" strings, the
// htpasswd form Traefik reads.
type BasicAuth struct {
	Users []string `yaml:"users"`
}

// RedirectScheme redirects to another scheme (and port), keeping host and path.
// Port is a string in Traefik's schema.
type RedirectScheme struct {
	Scheme    string `yaml:"scheme"`
	Port      string `yaml:"port,omitempty"`
	Permanent bool   `yaml:"permanent"`
}

// Headers is the subset of Traefik's headers middleware used for HSTS.
// ForceSTSHeader makes Traefik send the header even on plain-HTTP requests
// (for example behind another proxy that terminates TLS); browsers ignore it
// there, so it is harmless and makes the behaviour independent of how the
// request arrived.
type Headers struct {
	STSSeconds           int  `yaml:"stsSeconds"`
	STSIncludeSubdomains bool `yaml:"stsIncludeSubdomains"`
	ForceSTSHeader       bool `yaml:"forceSTSHeader"`
}

// HSTSMaxAgeSeconds is one year, the lifetime browsers are told to remember
// HTTPS-only for.
const HSTSMaxAgeSeconds = 31536000

// NoopService is Traefik's internal service that answers 418 with an empty
// body. A redirecting router needs some service to load; the redirect answers
// before it is ever reached.
const NoopService = "noop@internal"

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
	Log         Log                   `yaml:"log"`
	AccessLog   *AccessLog            `yaml:"accessLog,omitempty"`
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
	// DNSChallenge answers DNS-01 through the instance's provider; the only
	// challenge that can issue a wildcard certificate.
	DNSChallenge *DNSChallenge `yaml:"dnsChallenge,omitempty"`
}

// DNSChallenge is the DNS-01 challenge. Provider is a lego provider name; its
// credentials are environment variables of the Traefik process (traefik.env).
type DNSChallenge struct {
	Provider string `yaml:"provider"`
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

// EntryPoint is a listening address. Build one with newEntryPoint.
type EntryPoint struct {
	Address string         `yaml:"address"`
	HTTP    EntryPointHTTP `yaml:"http"`
}

// EntryPointHTTP is an entrypoint's HTTP options.
type EntryPointHTTP struct {
	EncodedCharacters EncodedCharacters `yaml:"encodedCharacters"`
	// AliasHeadersStrategy is AliasHeadersDelete on every entrypoint.
	AliasHeadersStrategy string `yaml:"aliasHeadersStrategy"`
}

// AliasHeadersDelete makes Traefik drop every request header whose name holds
// a character other than a letter, digit or dash (X_Auth_User, X.Auth.User).
// PHP, CGI, WSGI and NGINX backends read such a name as the dashed header it
// aliases, so a client could spoof a header Traefik sets. No registered header
// uses those characters. Traefik 3.7.19 defaults to "keep" and logs a warning
// for each entrypoint left unset (docs/content/security/header-aliases.md).
const AliasHeadersDelete = "delete"

// EncodedCharacters says which percent-encoded characters Traefik accepts in a
// request path. Since Traefik 3.6.7 all of them default to allowed, and Traefik
// logs a startup warning unless some entrypoint denies at least one
// (cmd/traefik/traefik.go in 3.7.19). Only %00 is denied: a NUL byte has no
// place in a URL path, while encoded slashes, percents, semicolons, '?' and '#'
// are used by real backends (Nextcloud, GitLab, WebDAV file names) and stay
// allowed.
type EncodedCharacters struct {
	AllowEncodedNullCharacter bool `yaml:"allowEncodedNullCharacter"`
}

// newEntryPoint is a listener at address. Its zero EncodedCharacters denies %00.
func newEntryPoint(address string) EntryPoint {
	return EntryPoint{Address: address, HTTP: EntryPointHTTP{AliasHeadersStrategy: AliasHeadersDelete}}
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

// entryPointName is the Traefik entrypoint of an extra entrypoint's HTTP
// ("web") or HTTPS ("websecure") listener. Derived from the ID only.
func entryPointName(id int64, kind string) string {
	return "ep-" + strconv.FormatInt(id, 10) + "-" + kind
}

// listenAddress is the static address of a listener: every interface when the
// entrypoint has no bind address.
func listenAddress(bindIP string, port int) string {
	if bindIP == "" {
		return ":" + strconv.Itoa(port)
	}
	return net.JoinHostPort(bindIP, strconv.Itoa(port))
}

// Log is Traefik's own log. With no FilePath it goes to stdout.
type Log struct {
	Level      string `yaml:"level"`
	FilePath   string `yaml:"filePath,omitempty"`
	MaxSize    int    `yaml:"maxSize,omitempty"`
	MaxBackups int    `yaml:"maxBackups,omitempty"`
}

// AccessLog is Traefik's access log. Traefik never rotates it itself; the Panel
// caps its size (internal/logtail).
type AccessLog struct {
	FilePath string `yaml:"filePath,omitempty"`
}

// Names derived from IDs only, never from user input.
func serviceName(id int64) string    { return "host-" + strconv.FormatInt(id, 10) }
func accessIPName(id int64) string   { return "access-list-" + strconv.FormatInt(id, 10) + "-ip" }
func accessAuthName(id int64) string { return "access-list-" + strconv.FormatInt(id, 10) + "-auth" }
func hstsName(id int64) string       { return "host-" + strconv.FormatInt(id, 10) + "-hsts" }

// targetRedirectName is a Redirection Host's redirect to its target, not to be
// confused with an entrypoint's redirect from HTTP to HTTPS.
func targetRedirectName(id int64) string { return "host-" + strconv.FormatInt(id, 10) + "-redirect" }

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
			// No entrypoint with an HTTP port leaves the challenge without an
			// entrypoint, which Validate reports; the store refuses that state.
			ch := &HTTPChallenge{}
			if e, ok := model.HTTPChallengeEntrypoint(in.Entrypoints); ok {
				ch.EntryPoint = entryPointName(e.ID, "web")
			}
			a.HTTPChallenge = ch
		case model.ChallengeTLS:
			a.TLSChallenge = &struct{}{}
		case model.ChallengeDNS:
			// An empty provider is caught by Validate: the store refuses the
			// state, but a hand-edited database must not reach Traefik.
			a.DNSChallenge = &DNSChallenge{Provider: in.DNSProvider}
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
	var dups, badTargets []string
	usedCerts := map[int64]bool{}
	lists := make(map[int64]model.AccessList, len(in.AccessLists))
	for _, l := range in.AccessLists {
		lists[l.ID] = l
	}
	var missingLists []string
	eps := make(map[int64]model.Entrypoint, len(in.Entrypoints))
	for _, e := range in.Entrypoints {
		eps[e.ID] = e
	}
	var missingEntrypoints []string
	seen := map[int64]bool{}
	for _, h := range hosts {
		// Disabled hosts are left out entirely, and so are kinds the renderer
		// does not know.
		if !h.Enabled || (h.Kind != model.KindProxy && h.Kind != model.KindRedirect) {
			continue
		}
		if http.Routers == nil {
			http.Routers = map[string]Router{}
			http.Services = map[string]Service{}
		}
		// Two hosts with one id would share router names, and the maps can hold
		// only one of each.
		if seen[h.ID] {
			dups = append(dups, serviceName(h.ID))
		}
		seen[h.ID] = true
		ls := hostListeners(h, eps, &missingEntrypoints)
		if h.Kind == model.KindRedirect {
			buildRedirect(&http, ls, h, usedCerts, &badTargets)
			continue
		}
		// The Access List middlewares come first, so a request is refused
		// before anything else (HSTS headers, the upstream) happens.
		var access []string
		if h.AccessListID != nil {
			l, ok := lists[*h.AccessListID]
			if !ok {
				missingLists = append(missingLists, fmt.Sprintf("host %d refers to access list %d, which does not exist", h.ID, *h.AccessListID))
			} else {
				access = accessMiddlewares(&http, l)
			}
		}
		plain, secure := slices.Clone(access), slices.Clone(access)
		tls := hostTLS(h, usedCerts)
		if tls != nil && h.HSTSEnabled {
			if http.Middlewares == nil {
				http.Middlewares = map[string]Middleware{}
			}
			http.Middlewares[hstsName(h.ID)] = Middleware{Headers: &Headers{
				STSSeconds: HSTSMaxAgeSeconds, STSIncludeSubdomains: h.HSTSIncludeSubdomains, ForceSTSHeader: true,
			}}
			secure = append(secure, hstsName(h.ID))
		}
		for _, l := range ls {
			addHostRouters(&http, l, h.Domains, serviceName(h.ID), plain, secure, tls, h.ForceHTTPS)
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

	var tcp TCP
	addCatchAll(&http, &tcp, in)

	tlsSection, certFiles, missing := customCertificates(in, usedCerts)

	// Every web listener is an entrypoint row; with none, Traefik has only
	// the API.
	entryPoints := map[string]EntryPoint{
		// Loopback only. Without an explicit 127.0.0.1 here Traefik would
		// serve its unauthenticated API on every interface.
		EntryPointAPI: newEntryPoint(net.JoinHostPort("127.0.0.1", strconv.Itoa(in.Settings.APIPort))),
	}
	for _, e := range in.Entrypoints {
		// No HTTP port, no plain-HTTP listener: the entrypoint is HTTPS only.
		if e.HTTPPort != nil {
			entryPoints[entryPointName(e.ID, "web")] = newEntryPoint(listenAddress(e.BindIP, *e.HTTPPort))
		}
		entryPoints[entryPointName(e.ID, "websecure")] = newEntryPoint(listenAddress(e.BindIP, e.HTTPSPort))
	}

	return Model{
		duplicateRouters:   dups,
		badRedirects:       badTargets,
		missingCerts:       missing,
		missingLists:       missingLists,
		missingEntrypoints: missingEntrypoints,
		CertFiles:          certFiles,
		Dynamic:            Dynamic{HTTP: http, TCP: tcp, TLS: tlsSection},
		Static: Static{
			Global:      Global{},
			EntryPoints: entryPoints,
			Providers:   Providers{File: FileProvider{Directory: in.DynamicDir, Watch: true}},
			API:         API{Insecure: true, Dashboard: false},
			Log:         traefikLog(in),
			AccessLog:   accessLog(in),

			CertificatesResolvers: certificatesResolvers(in),
		},
	}
}

// listener is one entrypoint a host is served on: its plain-HTTP and HTTPS
// Traefik entrypoints. Router names, entrypoints and the HTTP-to-HTTPS redirect
// come from it, and every one goes through [addRouters].
type listener struct {
	stem            string // router name stem: "host-7-ep-2" for host 7 on entrypoint 2
	web             string // plain-HTTP entrypoint, "" when there is none
	websecure       string // HTTPS entrypoint
	redirect        string // middleware sending HTTP to HTTPS
	publicHTTPSPort int    // the port the redirect sends the client to
}

// hostListeners returns where a host is served: its entrypoints, and nothing
// else. An unknown entrypoint id is recorded in missing and skipped.
func hostListeners(h model.Host, eps map[int64]model.Entrypoint, missing *[]string) []listener {
	stem := "host-" + strconv.FormatInt(h.ID, 10)
	var ls []listener
	for _, id := range h.EntrypointIDs {
		e, ok := eps[id]
		if !ok {
			*missing = append(*missing, fmt.Sprintf("host %d refers to entrypoint %d, which does not exist", h.ID, id))
			continue
		}
		l := listener{
			stem:      stem + "-ep-" + strconv.FormatInt(e.ID, 10),
			websecure: entryPointName(e.ID, "websecure"),
			// The redirect is shared by every host on this entrypoint.
			redirect:        entryPointName(e.ID, "redirect-https"),
			publicHTTPSPort: e.HTTPSPort,
		}
		if e.HTTPPort != nil {
			l.web = entryPointName(e.ID, "web")
		}
		if e.PublicHTTPSPort != 0 {
			l.publicHTTPSPort = e.PublicHTTPSPort
		}
		ls = append(ls, l)
	}
	return ls
}

// hostTLS is the TLS block of a host's HTTPS routers, nil for a host without a
// certificate. A custom certificate is recorded in used so the tls section
// carries it.
func hostTLS(h model.Host, used map[int64]bool) *RouterTLS {
	if !h.HasCertificate() {
		return nil
	}
	tls := &RouterTLS{}
	if h.ACMEResolverID != nil {
		tls.CertResolver = ResolverName(*h.ACMEResolverID)
		tls.Domains = tlsDomains(h.Domains)
	} else {
		used[*h.CustomCertificateID] = true
	}
	return tls
}

// Router priorities. The higher one wins. Exact routers set none, and
// Traefik then uses the length of the rule, which is always at least 9: above
// the wildcards, which in turn are above the catch-all.
const (
	wildcardPriority = 2
	catchAllPriority = 1
)

// addHostRouters adds the routers of one host on one listener. A host with
// both exact and wildcard domains gets two routers per listener: the exact ones
// under the listener's stem, the wildcard ones under stem+"-wildcard" with a
// lower priority, so an exact name always wins. Both share everything else,
// including the one certificate request in tls.
func addHostRouters(http *HTTP, l listener, domains []string, service string, plain, secure []string, tls *RouterTLS, force bool) {
	var exact, wild []string
	for _, d := range domains {
		if model.IsWildcard(d) {
			wild = append(wild, d)
		} else {
			exact = append(exact, d)
		}
	}
	switch {
	case len(wild) == 0:
		addRouters(http, l, hostRule(exact), service, plain, secure, tls, force, 0)
	case len(exact) == 0:
		addRouters(http, l, hostRule(wild), service, plain, secure, tls, force, wildcardPriority)
	default:
		addRouters(http, l, hostRule(exact), service, plain, secure, tls, force, 0)
		// l is a copy, so the suffix does not leak into the other hosts.
		l.stem += "-wildcard"
		addRouters(http, l, hostRule(wild), service, plain, secure, tls, force, wildcardPriority)
	}
}

// addRouters adds the routers of one host on one listener: an HTTP router when
// the listener has a plain-HTTP entrypoint, and an HTTPS router when the host has
// a certificate (tls non-nil). Proxy and Redirection Hosts both use it, with plain
// and secure carrying their middlewares and service their service. With force the
// HTTP router only redirects, through the listener's redirect middleware, and so
// needs no service. priority is 0 for the default.
func addRouters(http *HTTP, l listener, rule, service string, plain, secure []string, tls *RouterTLS, force bool, priority int) {
	if l.web != "" {
		r := Router{Rule: rule, EntryPoints: []string{l.web}, Service: service, Priority: priority, Middlewares: slices.Clone(plain)}
		// Only with a certificate: forcing HTTPS without one has nowhere to go.
		if force && tls != nil {
			if http.Middlewares == nil {
				http.Middlewares = map[string]Middleware{}
			}
			http.Middlewares[l.redirect] = redirectToHTTPS(l.publicHTTPSPort)
			r.Middlewares = []string{l.redirect}
			r.Service = NoopService
		}
		http.Routers[l.stem+"-http"] = r
	}
	if tls != nil {
		http.Routers[l.stem+"-https"] = Router{Rule: rule, EntryPoints: []string{l.websecure}, Service: service,
			Priority: priority, TLS: tls, Middlewares: slices.Clone(secure)}
	}
}

// fallbackPageName names the service and middleware of the Panel's fallback
// page. Every entrypoint whose catch-all is the page shares them.
const fallbackPageName = "fallback-page"

// addCatchAll adds the routers that answer for domains no enabled host serves
// on an entrypoint. Traefik routes by rule and priority, so these routers never
// take a request a host router matches. An entrypoint with CatchAllNone adds
// nothing, and the maps stay nil so the file keeps its "{}" form. A passthrough
// catch-all adds its TCP router and service to tcp instead.
func addCatchAll(http *HTTP, tcp *TCP, in Input) {
	for _, e := range in.Entrypoints {
		var service string
		var middlewares []string
		switch e.CatchAll {
		case model.CatchAllPage:
			service = fallbackPageName
			middlewares = []string{fallbackPageName}
			if http.Services == nil {
				http.Services = map[string]Service{}
			}
			http.Services[fallbackPageName] = Service{LoadBalancer: LoadBalancer{Servers: []Server{{URL: in.PanelURL}}}}
			if http.Middlewares == nil {
				http.Middlewares = map[string]Middleware{}
			}
			// The path is replaced so nothing else of the Panel can be reached
			// through the catch-all.
			http.Middlewares[fallbackPageName] = Middleware{ReplacePath: &ReplacePath{Path: fallback.Path}}
		case model.CatchAllForward:
			service = catchAllServiceName(e.ID)
			if http.Services == nil {
				http.Services = map[string]Service{}
			}
			upstream := e.CatchAllScheme + "://" + net.JoinHostPort(e.CatchAllHost, strconv.Itoa(e.CatchAllPort))
			lb := LoadBalancer{Servers: []Server{{URL: upstream}}}
			if e.CatchAllSkipTLSVerify {
				lb.ServersTransport = SkipTLSVerifyTransport
				if http.ServersTransports == nil {
					http.ServersTransports = map[string]Transport{}
				}
				http.ServersTransports[SkipTLSVerifyTransport] = Transport{InsecureSkipVerify: true}
			}
			http.Services[service] = Service{LoadBalancer: lb}
		case model.CatchAllPassthrough:
			addPassthrough(http, tcp, e)
			// No HTTP router on HTTPS: Traefik would prefer it over the TCP one.
			continue
		default:
			continue
		}
		if http.Routers == nil {
			http.Routers = map[string]Router{}
		}
		// The HTTPS router has no certificate resolver, so Traefik never asks
		// for a certificate. The empty block still turns TLS on.
		stem := "ep-" + strconv.FormatInt(e.ID, 10) + "-catchall"
		if e.HTTPPort != nil {
			http.Routers[stem+"-http"] = Router{Rule: catchAllRule, EntryPoints: []string{entryPointName(e.ID, "web")},
				Service: service, Priority: catchAllPriority, Middlewares: slices.Clone(middlewares)}
		}
		http.Routers[stem+"-https"] = Router{Rule: catchAllRule, EntryPoints: []string{entryPointName(e.ID, "websecure")},
			Service: service, Priority: catchAllPriority, Middlewares: slices.Clone(middlewares), TLS: &RouterTLS{}}
	}
}

// addPassthrough hands TLS connections no host claims to the entrypoint's
// upstream, and redirects unknown domains on plain HTTP to HTTPS.
func addPassthrough(http *HTTP, tcp *TCP, e model.Entrypoint) {
	name := catchAllServiceName(e.ID)
	if tcp.Routers == nil {
		tcp.Routers = map[string]TCPRouter{}
		tcp.Services = map[string]TCPService{}
	}
	tcp.Routers[name+"-tls"] = TCPRouter{Rule: "HostSNI(`*`)", EntryPoints: []string{entryPointName(e.ID, "websecure")},
		Service: name, TLS: TCPRouterTLS{Passthrough: true}}
	lb := TCPLoadBalancer{Servers: []TCPServer{{Address: net.JoinHostPort(e.CatchAllHost, strconv.Itoa(e.CatchAllPort))}}}
	if e.CatchAllProxyProtocol {
		lb.ServersTransport = ProxyProtocolTransport
		if tcp.ServersTransports == nil {
			tcp.ServersTransports = map[string]TCPTransport{}
		}
		tcp.ServersTransports[ProxyProtocolTransport] = TCPTransport{ProxyProtocol: ProxyProtocol{Version: 2}}
	}
	tcp.Services[name] = TCPService{LoadBalancer: lb}
	if e.HTTPPort == nil {
		return
	}
	port := e.HTTPSPort
	if e.PublicHTTPSPort != 0 {
		port = e.PublicHTTPSPort
	}
	redirect := redirectToHTTPS(port)
	// Temporary, so a browser forgets it once a host is added.
	redirect.RedirectScheme.Permanent = false
	if http.Routers == nil {
		http.Routers = map[string]Router{}
	}
	if http.Middlewares == nil {
		http.Middlewares = map[string]Middleware{}
	}
	http.Middlewares[name+"-redirect"] = redirect
	http.Routers[name+"-http"] = Router{Rule: catchAllRule, EntryPoints: []string{entryPointName(e.ID, "web")},
		Service: NoopService, Priority: catchAllPriority, Middlewares: []string{name + "-redirect"}}
}

// catchAllRule matches every request path on the entrypoint.
const catchAllRule = "PathPrefix(`/`)"

// catchAllServiceName names the forward service of an entrypoint's catch-all.
func catchAllServiceName(id int64) string { return "ep-" + strconv.FormatInt(id, 10) + "-catchall" }

// redirectToHTTPS sends plain HTTP to HTTPS. Traefik drops the port when none is
// configured, and also when it is 443; send the user to the real port otherwise.
func redirectToHTTPS(httpsPort int) Middleware {
	rs := &RedirectScheme{Scheme: "https", Permanent: true}
	if httpsPort != 443 {
		rs.Port = strconv.Itoa(httpsPort)
	}
	return Middleware{RedirectScheme: rs}
}

// traefikLog is Traefik's own log section. Traefik rotates this file itself.
func traefikLog(in Input) Log {
	l := Log{Level: in.Settings.TraefikLogLevel}
	if l.Level == "" {
		l.Level = model.LogLevelError
	}
	if in.LogsDir != "" {
		l.FilePath = filepath.Join(in.LogsDir, TraefikLogFile)
		l.MaxSize = 10
		l.MaxBackups = 1
	}
	return l
}

// accessLog is nil when the access log is off. Traefik never rotates it, so the
// Panel caps its size (internal/logtail).
func accessLog(in Input) *AccessLog {
	if !in.Settings.AccessLog {
		return nil
	}
	a := &AccessLog{}
	if in.LogsDir != "" {
		a.FilePath = filepath.Join(in.LogsDir, AccessLogFile)
	}
	return a
}

// customCertificates renders the "tls" section for the certificates in use, in
// id order, and the files it refers to. A used id the input does not hold is
// returned in missing; one with no content is skipped (see [Certificate]).
func customCertificates(in Input, used map[int64]bool) (*TLS, []CertFile, []int64) {
	if len(used) == 0 {
		return nil, nil, nil
	}
	byID := make(map[int64]Certificate, len(in.Certificates))
	for _, c := range in.Certificates {
		byID[c.ID] = c
	}
	ids := make([]int64, 0, len(used))
	for id := range used {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var t TLS
	var files []CertFile
	var missing []int64
	for _, id := range ids {
		c, ok := byID[id]
		if !ok {
			missing = append(missing, id)
			continue
		}
		if len(c.Combined) == 0 {
			continue
		}
		name := CertFileName(id, c.Combined)
		path := filepath.Join(in.CertsDir, name)
		t.Certificates = append(t.Certificates, TLSCertificate{CertFile: path, KeyFile: path})
		files = append(files, CertFile{Name: name, Content: c.Combined})
	}
	if len(t.Certificates) == 0 {
		return nil, nil, missing
	}
	return &t, files, missing
}

// accessMiddlewares adds the middlewares of an Access List to http (once, however
// many hosts share it) and returns their names in the order they must run: the
// address check, then the credentials. A list with no rules has no ip
// middleware, one with no users no auth middleware, an empty list neither.
func accessMiddlewares(http *HTTP, l model.AccessList) []string {
	var names []string
	add := func(name string, m Middleware) {
		if http.Middlewares == nil {
			http.Middlewares = map[string]Middleware{}
		}
		http.Middlewares[name] = m
		names = append(names, name)
	}
	if len(l.Rules) > 0 {
		add(accessIPName(l.ID), Middleware{IPAllowList: &IPAllowList{SourceRange: slices.Clone(l.Rules)}})
	}
	if len(l.Users) > 0 {
		users := make([]string, len(l.Users))
		for i, u := range l.Users {
			users[i] = u.Username + ":" + u.PasswordHash
		}
		add(accessAuthName(l.ID), Middleware{BasicAuth: &BasicAuth{Users: users}})
	}
	return names
}

// tlsDomains is the explicit certificate request of a host with a wildcard
// domain, nil for a host without one (Traefik then derives the names from the
// rule). Once "domains" is set Traefik stops deriving, so every domain has to be
// covered here:
//   - a wildcard "*.x" is a request with main "*.x", and the apex "x" as its SAN
//     when the host lists it too, which gives one certificate for both;
//   - a plain domain that no wildcard of the host covers is a request of its own
//     ("a.x" is covered by "*.x" and needs none).
//
// The order follows the host's domains, so the output is stable.
func tlsDomains(domains []string) []TLSDomain {
	has := make(map[string]bool, len(domains))
	wildcards := false
	for _, d := range domains {
		has[d] = true
		wildcards = wildcards || model.IsWildcard(d)
	}
	if !wildcards {
		return nil
	}
	apexTaken := map[string]bool{}
	var out []TLSDomain
	for _, d := range domains {
		if !model.IsWildcard(d) {
			continue
		}
		req := TLSDomain{Main: d}
		if base := model.WildcardBase(d); has[base] {
			apexTaken[base] = true
			req.SANs = []string{base}
		}
		out = append(out, req)
	}
	for _, d := range domains {
		if model.IsWildcard(d) || apexTaken[d] || coveredByWildcard(d, has) {
			continue
		}
		out = append(out, TLSDomain{Main: d})
	}
	return out
}

// coveredByWildcard reports whether d without its first label, behind "*.", is a
// domain of the host: "a.example.com" is covered by "*.example.com".
func coveredByWildcard(d string, has map[string]bool) bool {
	_, rest, ok := strings.Cut(d, ".")
	return ok && has["*."+rest]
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
		return fmt.Errorf("routers %q are defined more than once (two hosts share an id)", m.duplicateRouters[0])
	}
	if len(m.badRedirects) > 0 {
		return fmt.Errorf("redirection host %s has a redirect target that is not valid", m.badRedirects[0])
	}
	if len(m.missingCerts) > 0 {
		return fmt.Errorf("a host refers to custom certificate %d, which does not exist", m.missingCerts[0])
	}
	if m.Dynamic.TLS != nil && !filepath.IsAbs(m.Dynamic.TLS.Certificates[0].CertFile) {
		return fmt.Errorf("custom certificate file %q is not an absolute path", m.Dynamic.TLS.Certificates[0].CertFile)
	}
	if len(m.missingLists) > 0 {
		return errors.New(m.missingLists[0])
	}
	if len(m.missingEntrypoints) > 0 {
		return errors.New(m.missingEntrypoints[0])
	}
	if err := checkListeners(m.Static.EntryPoints); err != nil {
		return err
	}
	for _, name := range sortedKeys(h.Routers) {
		r := h.Routers[name]
		if strings.TrimSpace(r.Rule) == "" {
			return fmt.Errorf("router %q has an empty rule", name)
		}
		if _, ok := h.Services[r.Service]; !ok && r.Service != NoopService {
			return fmt.Errorf("router %q refers to service %q, which does not exist", name, r.Service)
		}
		for _, mw := range r.Middlewares {
			if _, ok := h.Middlewares[mw]; !ok {
				return fmt.Errorf("router %q refers to middleware %q, which does not exist", name, mw)
			}
		}
		if r.TLS != nil && r.TLS.CertResolver != "" {
			// A router naming a resolver that is not in traefik.yml would load
			// and then never get a certificate.
			if _, ok := m.Static.CertificatesResolvers[r.TLS.CertResolver]; !ok {
				return fmt.Errorf("router %q refers to certificate resolver %q, which does not exist", name, r.TLS.CertResolver)
			}
		}
		if len(r.EntryPoints) == 0 {
			return fmt.Errorf("router %q has no entry points", name)
		}
	}
	for _, name := range sortedKeys(h.Middlewares) {
		if rr := h.Middlewares[name].RedirectRegex; rr != nil {
			// An empty regex matches everywhere and produces a garbage Location;
			// one that does not compile disables the middleware and every router
			// using it (host answers 404).
			if strings.TrimSpace(rr.Regex) == "" || strings.TrimSpace(rr.Replacement) == "" {
				return fmt.Errorf("middleware %q has an empty regex or replacement", name)
			}
			if _, err := regexp.Compile(rr.Regex); err != nil {
				return fmt.Errorf("middleware %q has an invalid regex: %w", name, err)
			}
		}
	}
	for _, name := range sortedKeys(h.Services) {
		lb := h.Services[name].LoadBalancer
		if len(lb.Servers) == 0 {
			return fmt.Errorf("service %q has no servers", name)
		}
		for _, s := range lb.Servers {
			// An empty URL would make Traefik reject the file and freeze the
			// other files in the watched directory.
			if strings.TrimSpace(s.URL) == "" {
				return fmt.Errorf("service %q has a server with no URL", name)
			}
		}
		if lb.ServersTransport != "" {
			if _, ok := h.ServersTransports[lb.ServersTransport]; !ok {
				return fmt.Errorf("service %q refers to serversTransport %q, which does not exist", name, lb.ServersTransport)
			}
		}
	}
	if err := m.Dynamic.TCP.validate(); err != nil {
		return err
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
			if _, ok := m.Static.EntryPoints[a.HTTPChallenge.EntryPoint]; !ok || a.HTTPChallenge.EntryPoint == "" {
				return fmt.Errorf("certificate resolver %q uses the HTTP challenge but no entrypoint has an HTTP port", name)
			}
		}
		if a.TLSChallenge != nil {
			n++
		}
		if a.DNSChallenge != nil {
			n++
			if strings.TrimSpace(a.DNSChallenge.Provider) == "" {
				return fmt.Errorf("certificate resolver %q uses the DNS challenge but no DNS provider is set", name)
			}
		}
		if n != 1 {
			return fmt.Errorf("certificate resolver %q must have exactly one challenge, has %d", name, n)
		}
	}
	return nil
}

// validate checks the "tcp" section the way Validate checks the "http" one.
func (c TCP) validate() error {
	for _, name := range sortedKeys(c.Routers) {
		r := c.Routers[name]
		if strings.TrimSpace(r.Rule) == "" {
			return fmt.Errorf("TCP router %q has an empty rule", name)
		}
		if _, ok := c.Services[r.Service]; !ok {
			return fmt.Errorf("TCP router %q refers to service %q, which does not exist", name, r.Service)
		}
		if len(r.EntryPoints) == 0 {
			return fmt.Errorf("TCP router %q has no entry points", name)
		}
	}
	for _, name := range sortedKeys(c.Services) {
		lb := c.Services[name].LoadBalancer
		if len(lb.Servers) == 0 {
			return fmt.Errorf("TCP service %q has no servers", name)
		}
		for _, s := range lb.Servers {
			if strings.TrimSpace(s.Address) == "" {
				return fmt.Errorf("TCP service %q has a server with no address", name)
			}
		}
		if lb.ServersTransport != "" {
			if _, ok := c.ServersTransports[lb.ServersTransport]; !ok {
				return fmt.Errorf("TCP service %q refers to serversTransport %q, which does not exist", name, lb.ServersTransport)
			}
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

// checkListeners refuses two entrypoints that would bind one port on an address
// they share: the same IP, or either one on every interface (an empty IP). The
// second listener could never serve, and Traefik may refuse to start.
func checkListeners(eps map[string]EntryPoint) error {
	type bind struct {
		name string
		b    model.Bind
	}
	names := sortedKeys(eps)
	binds := make([]bind, 0, len(names))
	for _, n := range names {
		host, port, err := net.SplitHostPort(eps[n].Address)
		if err != nil {
			return fmt.Errorf("entrypoint %q has an address %q that is not host:port", n, eps[n].Address)
		}
		var ip netip.Addr
		if host != "" {
			if ip, err = netip.ParseAddr(host); err != nil {
				return fmt.Errorf("entrypoint %q has an address %q that is not an IP", n, eps[n].Address)
			}
		}
		p, err := strconv.Atoi(port)
		if err != nil {
			return fmt.Errorf("entrypoint %q has an address %q whose port is not a number", n, eps[n].Address)
		}
		binds = append(binds, bind{n, model.Bind{IP: ip, Port: p}})
	}
	for i, a := range binds {
		for _, b := range binds[i+1:] {
			if a.b.Clashes(b.b) {
				return fmt.Errorf("entrypoints %q and %q both listen on port %d", a.name, b.name, a.b.Port)
			}
		}
	}
	return nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
