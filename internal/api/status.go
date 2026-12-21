package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
	"github.com/mitto98/homelab-proxy-manager/internal/traefik"
)

// ClientFactory builds the Traefik API client for one request, given the API
// port from the settings. The port can change at runtime, so the client is not
// built once at startup.
type ClientFactory func(apiPort int) *traefik.Client

// Option customises the API server.
type Option func(*Server)

// WithTraefikClient replaces how the Traefik API client is built. Tests use it
// to point the Panel at a fake API.
func WithTraefikClient(f ClientFactory) Option { return func(s *Server) { s.traefikClient = f } }

// applyInfo is what the status endpoints need from the apply pipeline.
// *apply.Applier implements it; a test double need not.
type applyInfo interface {
	// LastApply is when files were last written, the zero time if never.
	LastApply() time.Time
	// DynamicDir is the directory Traefik's file provider watches.
	DynamicDir() string
}

func defaultClient(apiPort int) *traefik.Client {
	return traefik.NewClient(traefik.LoopbackURL(apiPort))
}

// snapshot reads Traefik once. It returns nil, and no error, when Traefik's
// API cannot be read: the host statuses are then "unknown" instead of the
// request failing, because "Traefik is down" is an answer, not an error.
func (s *Server) snapshot(ctx context.Context) (*traefik.Snapshot, error) {
	settings, err := s.store.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	snap, err := s.traefikClient(settings.APIPort).Snapshot(ctx)
	if err != nil {
		if !traefik.IsUnreachable(err) {
			slog.Warn("traefik API answered unexpectedly; host statuses are unknown", "error", err)
		}
		return nil, nil
	}
	return snap, nil
}

func (s *Server) lastApply() time.Time {
	if info, ok := s.applier.(applyInfo); ok {
		return info.LastApply()
	}
	return time.Time{}
}

// httpEntrypoints returns the ids of the entrypoints with an HTTP port.
func (s *Server) httpEntrypoints(ctx context.Context) (map[int64]bool, error) {
	es, err := s.store.ListEntrypoints(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]bool, len(es))
	for _, e := range es {
		if e.HTTPPort != nil {
			out[e.ID] = true
		}
	}
	return out, nil
}

// hostStatus computes one host's status from a snapshot (nil: unreachable).
// httpEPs is the set from httpEntrypoints.
func (s *Server) hostStatus(h model.Host, httpEPs map[int64]bool, snap *traefik.Snapshot, lastApply, now time.Time) HostStatus {
	noHTTP := true
	for _, id := range h.EntrypointIDs {
		if httpEPs[id] {
			noHTTP = false
		}
	}
	st := traefik.HostStatus(traefik.StatusInput{
		Host: h,
		// A host with an ACME resolver is also served by a "-https" router and
		// needs a certificate (internal/render). Upstream comes from the probe
		// cache; reading it never dials.
		HTTPS:            h.ACMEResolverID != nil,
		NoHTTP:           noHTTP,
		WantsCertificate: h.ACMEResolverID != nil,
		Snapshot:         snap,
		LastApply:        lastApply,
		Now:              now,
		Upstream:         s.upstreamHealth(h),
	})
	return HostStatus{HostId: h.ID, State: HostStatusState(st.State), Message: st.Message, Applying: st.Applying}
}

func (s *Server) ListHostStatuses(ctx context.Context, _ ListHostStatusesRequestObject) (ListHostStatusesResponseObject, error) {
	hosts, err := s.store.ListHosts(ctx)
	if err != nil {
		return nil, err
	}
	httpEPs, err := s.httpEntrypoints(ctx)
	if err != nil {
		return nil, err
	}
	snap, err := s.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	last, now := s.lastApply(), s.now()
	out := make(ListHostStatuses200JSONResponse, 0, len(hosts))
	for _, h := range hosts {
		out = append(out, s.hostStatus(h, httpEPs, snap, last, now))
	}
	return out, nil
}

func (s *Server) GetHostStatus(ctx context.Context, req GetHostStatusRequestObject) (GetHostStatusResponseObject, error) {
	h, err := s.store.GetHost(ctx, req.Id)
	if errors.Is(err, store.ErrNotFound) {
		return GetHostStatus404JSONResponse(hostNotFound), nil
	}
	if err != nil {
		return nil, err
	}
	httpEPs, err := s.httpEntrypoints(ctx)
	if err != nil {
		return nil, err
	}
	snap, err := s.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	return GetHostStatus200JSONResponse(s.hostStatus(h, httpEPs, snap, s.lastApply(), s.now())), nil
}

func (s *Server) GetSystemStatus(ctx context.Context, _ GetSystemStatusRequestObject) (GetSystemStatusResponseObject, error) {
	settings, err := s.store.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	var out SystemStatus
	out.Warnings = []SystemWarning{}

	version, verr := s.traefikClient(settings.APIPort).Version(ctx)
	if verr != nil {
		out.Warnings = append(out.Warnings, SystemWarning{Code: TraefikUnreachable,
			Message: "Traefik's API is not reachable on 127.0.0.1:" + fmt.Sprint(settings.APIPort) + ". Host statuses are unknown until it is back."})
	} else {
		out.Traefik.Reachable, out.Traefik.Version = true, version
		if !traefik.VersionSupported(version) {
			out.Warnings = append(out.Warnings, SystemWarning{Code: TraefikVersion,
				Message: fmt.Sprintf("Traefik %s is outside the supported range (%s); it may work, but is untested.", version, traefik.SupportedRange)})
		}
	}

	if info, ok := s.applier.(applyInfo); ok {
		stray, err := traefik.StrayFiles(info.DynamicDir())
		if err != nil {
			slog.Warn("cannot read the dynamic directory", "error", err)
		} else if len(stray) > 0 {
			out.Warnings = append(out.Warnings, SystemWarning{Code: StrayFiles,
				Message: fmt.Sprintf("Files the Panel does not own are in %s: %s. Traefik reads every file there, and one malformed YAML file stops later changes from being applied. Remove or fix them.",
					info.DynamicDir(), strings.Join(stray, ", "))})
		}
	}
	return GetSystemStatus200JSONResponse(out), nil
}

// UpstreamProbe is what the API needs from internal/probe: cached results (never
// a dial) and a nudge to re-probe soon. *probe.Prober implements it.
type UpstreamProbe interface {
	Health(model.Host) *traefik.UpstreamHealth
	Refresh()
}

// WithUpstreamProbe sets the probe whose cache feeds host statuses. Without
// one, hosts are simply not probed.
func WithUpstreamProbe(p UpstreamProbe) Option { return func(s *Server) { s.probe = p } }

func (s *Server) upstreamHealth(h model.Host) *traefik.UpstreamHealth {
	if s.probe == nil {
		return nil
	}
	return s.probe.Health(h)
}

// hostsChanged tells the probe the set of upstreams may have changed.
func (s *Server) hostsChanged() {
	if s.probe != nil {
		s.probe.Refresh()
	}
}
