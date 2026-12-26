package traefik

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
)

// State is a host's status as the UI shows it (docs/architecture.md section 7.7).
type State string

// The five states. Traefik itself never says "failed": it reports a router
// "disabled" with errors, which the Panel maps to [StateFailed].
const (
	// StateActive: the router is enabled and, if the host needs a certificate,
	// one is loaded. It means "loaded by Traefik", not "the upstream answers".
	StateActive State = "active"
	// StateWarning: the router works but something is off: Traefik's own
	// router warning, a certificate not issued yet, or a failed upstream probe.
	StateWarning State = "warning"
	// StateFailed: Traefik did not install the router (its real error is the
	// message), or the expected router never loaded.
	StateFailed State = "failed"
	// StateDisabled: the user switched the host off; no router is generated.
	StateDisabled State = "disabled"
	// StateUnknown: Traefik's API is unreachable, so nothing can be said. Hosts
	// are deliberately not all shown as failed.
	StateUnknown State = "unknown"
)

// ApplyWindow is how long after the last apply a missing router counts as "still
// loading". Traefik takes about 2 s to reload after a file changes
// (internal/traefiktest); 15 s leaves room for a busy machine.
const ApplyWindow = 15 * time.Second

// Messages the status model produces itself (as opposed to Traefik's own
// error strings).
const (
	MsgRouterNotLoaded    = "router not loaded"
	MsgApplying           = "Applying changes"
	MsgCertificatePending = "Certificate not issued yet; ACME failure reasons appear only in Traefik's logs"
	MsgUnknown            = "Traefik's API is unreachable"
	MsgDisabled           = "Switched off"
	// MsgUpstreamUnreachable starts the message of a failed upstream probe; the
	// probe appends ": <dial error>".
	MsgUpstreamUnreachable = "upstream not reachable"
)

// Status is the computed status of one host.
type Status struct {
	State State
	// Message explains a non-active state. For StateFailed from Traefik it is
	// Traefik's own error strings, one per line, unchanged. Empty when active
	// and nothing is worth saying.
	Message string
	// Applying is true while the expected router is missing but the last apply
	// is less than [ApplyWindow] old. The State is then [StateActive] (not
	// failed, since Traefik is probably still reloading); the flag lets the UI
	// show a spinner instead of a green dot.
	Applying bool
}

// Snapshot is what one pass over Traefik's API returned: everything the status
// of every host needs, fetched once (two calls however many hosts exist).
type Snapshot struct {
	Routers      []Router
	Certificates []Certificate
	// CertificatesKnown is false when /api/certificates could not be read (an
	// answer other than 200). Certificate checks are then skipped rather than
	// reporting every host as pending.
	CertificatesKnown bool

	once   sync.Once
	byHost map[int64][]hostRouter
}

// NewSnapshot builds a Snapshot from already fetched listings.
func NewSnapshot(routers []Router, certs []Certificate, certsKnown bool) *Snapshot {
	return &Snapshot{Routers: routers, Certificates: certs, CertificatesKnown: certsKnown}
}

// Snapshot reads the routers and certificates in one pass. An unreachable API
// is an error satisfying [IsUnreachable]. A certificate listing that Traefik
// answers with an error does not fail the snapshot (see CertificatesKnown).
func (c *Client) Snapshot(ctx context.Context) (*Snapshot, error) {
	routers, err := c.Routers(ctx)
	if err != nil {
		return nil, err
	}
	certs, err := c.Certificates(ctx)
	if err != nil {
		if IsUnreachable(err) {
			return nil, err
		}
		return NewSnapshot(routers, nil, false), nil
	}
	return NewSnapshot(routers, certs, true), nil
}

// hostRouter is a router recognised as one the renderer generated.
type hostRouter struct {
	Router
	Kind string // "http" or "https"
}

// routerNameRE matches the names the renderer gives routers, as listed by the
// file provider: host-<id>-ep-<entrypoint id>-http@file and
// host-<id>-ep-<entrypoint id>-https@file, one pair per entrypoint the host is
// served on. A host with both exact and wildcard domains also has
// host-<id>-ep-<entrypoint id>-wildcard-http@file and -wildcard-https@file.
// Names without the -ep-<id> part, which older versions gave the
// default pair's routers, are still accepted. Traefik renames
// a router to <entrypoint>-conflicted-<name> when TLS options conflict
// (docs/research/traefik-api-status.md, section 2), so that prefix is accepted.
var routerNameRE = regexp.MustCompile(`^(?:[A-Za-z0-9_-]+-conflicted-)?host-([0-9]+)(?:-ep-[0-9]+(?:-wildcard)?)?-(http|https)@file$`)

// ParseRouterName returns the host id and kind ("http" or "https") of a router
// the renderer generated, tolerating the conflicted prefix.
func ParseRouterName(name string) (id int64, kind string, ok bool) {
	m := routerNameRE.FindStringSubmatch(name)
	if m == nil {
		return 0, "", false
	}
	id, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return 0, "", false
	}
	return id, m[2], true
}

// index groups the file-provider routers by host id, once.
func (s *Snapshot) index() map[int64][]hostRouter {
	s.once.Do(func() {
		s.byHost = map[int64][]hostRouter{}
		for _, r := range s.Routers {
			if id, kind, ok := ParseRouterName(r.Name); ok {
				s.byHost[id] = append(s.byHost[id], hostRouter{Router: r, Kind: kind})
			}
		}
	})
	return s.byHost
}

// UpstreamHealth is the result of the Panel's own upstream reachability probe.
// Slice 6.2 produces it; without a probe Traefik reports a dead upstream as
// enabled and UP (docs/research/traefik-api-status.md, section 3, case e).
type UpstreamHealth struct {
	Reachable bool
	// Message says why not, for example "connection refused".
	Message string
}

// StatusInput is everything the status of one host depends on.
type StatusInput struct {
	// Host is the host as stored.
	Host model.Host
	// HTTPS is true when the renderer generates a "-https" router for the host
	// besides the "-http" one. Slice 3.2 sets it; until then no host has one.
	HTTPS bool
	// NoHTTP is true when none of the host's entrypoints has an HTTP port, so
	// the renderer generates no "-http" router for it.
	NoHTTP bool
	// WantsCertificate is true when the host has a certificate resolver, so one
	// must show up in /api/certificates. EXTENSION POINT: slice 3.2 adds the
	// acme_resolver_id column and sets this to Host.ACMEResolverID != nil.
	WantsCertificate bool
	// Snapshot is Traefik's state, or nil when its API is unreachable.
	Snapshot *Snapshot
	// LastApply is when the Panel last changed Traefik's files; the zero time
	// means not in this run, which leaves no applying window.
	LastApply time.Time
	// Now is the current time.
	Now time.Time
	// Upstream is the upstream probe result (internal/probe), nil when not
	// probed. An unreachable upstream on an otherwise active host becomes
	// StateWarning with its Message.
	Upstream *UpstreamHealth
}

// HostStatus computes the status of one host. It is pure: it does no I/O.
//
// Order of precedence: disabled by the user, then unknown (API unreachable),
// then failed (a router Traefik disabled, or an expected router missing after
// the applying window), then applying (a router missing inside the window),
// then warnings (Traefik's router warnings, a pending certificate, a failed
// upstream probe, joined), then active.
func HostStatus(in StatusInput) Status {
	if !in.Host.Enabled {
		return Status{State: StateDisabled, Message: MsgDisabled}
	}
	if in.Snapshot == nil {
		return Status{State: StateUnknown, Message: MsgUnknown}
	}

	routers := in.Snapshot.index()[in.Host.ID]
	var expected []string
	if !in.NoHTTP {
		expected = append(expected, "http")
	}
	if in.HTTPS {
		expected = append(expected, "https")
	}

	// Traefik's own errors on routers that did load decide first: they say why.
	var failures, warnings []string
	have := map[string]bool{}
	for _, r := range routers {
		have[r.Kind] = true
		switch r.Status {
		case "disabled":
			failures = appendUnique(failures, r.Errors...)
			if len(r.Errors) == 0 {
				failures = appendUnique(failures, "router "+r.Name+" is disabled")
			}
		case "warning":
			warnings = appendUnique(warnings, r.Errors...)
		}
	}
	if len(failures) > 0 {
		return Status{State: StateFailed, Message: strings.Join(failures, "\n")}
	}

	var missing bool
	for _, k := range expected {
		if !have[k] {
			missing = true
		}
	}
	if missing {
		if !in.LastApply.IsZero() && in.Now.Sub(in.LastApply) < ApplyWindow {
			return Status{State: StateActive, Message: MsgApplying, Applying: true}
		}
		return Status{State: StateFailed, Message: MsgRouterNotLoaded}
	}

	if in.WantsCertificate && in.Snapshot.CertificatesKnown && !certificatesCover(in.Snapshot.Certificates, in.Host.Domains) {
		warnings = appendUnique(warnings, MsgCertificatePending)
	}
	if in.Upstream != nil && !in.Upstream.Reachable {
		msg := in.Upstream.Message
		if msg == "" {
			msg = MsgUpstreamUnreachable
		}
		warnings = appendUnique(warnings, msg)
	}
	if len(warnings) > 0 {
		return Status{State: StateWarning, Message: strings.Join(warnings, "\n")}
	}
	return Status{State: StateActive}
}

func appendUnique(list []string, add ...string) []string {
	for _, a := range add {
		dup := false
		for _, l := range list {
			if l == a {
				dup = true
				break
			}
		}
		if !dup {
			list = append(list, a)
		}
	}
	return list
}

// certificatesCover reports whether every domain is covered by some loaded
// certificate's SAN.
func certificatesCover(certs []Certificate, domains []string) bool {
	for _, d := range domains {
		covered := false
		for _, c := range certs {
			for _, san := range c.SANs {
				if sanCovers(san, d) {
					covered = true
					break
				}
			}
			if covered {
				break
			}
		}
		if !covered {
			return false
		}
	}
	return true
}

// sanCovers reports whether a certificate name covers a host domain. A
// wildcard domain ("*.example.com") needs a certificate with that same
// wildcard: a wildcard covers exactly one label, so a certificate for the
// apex or for one subdomain does not. A plain domain is covered by the same
// name or by a wildcard for its parent.
func sanCovers(san, domain string) bool {
	san, domain = strings.ToLower(san), strings.ToLower(domain)
	if san == domain {
		return true
	}
	if strings.HasPrefix(san, "*.") && !strings.HasPrefix(domain, "*.") {
		i := strings.Index(domain, ".")
		return i > 0 && domain[i:] == san[1:]
	}
	return false
}
