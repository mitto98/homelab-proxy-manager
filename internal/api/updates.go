package api

import (
	"context"

	"github.com/mitto98/homelab-proxy-manager/internal/store"
	"github.com/mitto98/homelab-proxy-manager/internal/traefik"
	"github.com/mitto98/homelab-proxy-manager/internal/update"
	"github.com/mitto98/homelab-proxy-manager/internal/version"
)

// UpdateChecker is what the API needs from internal/update: the cached outcome
// (never a request) and a nudge when the setting changed. *update.Checker
// implements it.
type UpdateChecker interface {
	State() update.State
	Refresh()
}

// WithUpdateChecker sets the source of GET /system/updates. traefikBundled is
// whether Traefik ships with the Panel, as in the Docker image.
func WithUpdateChecker(c UpdateChecker, traefikBundled bool) Option {
	return func(s *Server) { s.updates, s.traefikBundled = c, traefikBundled }
}

func (s *Server) GetUpdates(ctx context.Context, _ GetUpdatesRequestObject) (GetUpdatesResponseObject, error) {
	settings, err := s.store.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	out := Updates{Enabled: settings.CheckUpdates, TraefikBundled: s.traefikBundled}
	var state update.State
	if s.updates != nil && settings.CheckUpdates {
		state = s.updates.State()
	}
	if !state.CheckedAt.IsZero() {
		at := state.CheckedAt.UTC()
		out.CheckedAt = &at
	}
	if state.Err != nil {
		out.Error = state.Err.Error()
	}
	// Unreachable leaves the version empty; the system banner already reports it.
	traefikVersion, _ := s.traefikClient(settings.APIPort).Version(ctx)
	out.Panel = componentVersion(version.Version, state.Panel, 0)
	out.Traefik = componentVersion(traefikVersion, state.Traefik, traefik.SupportedMajor)
	return GetUpdates200JSONResponse(out), nil
}

func componentVersion(current string, releases []update.Release, major int) ComponentVersion {
	v := ComponentVersion{Current: current}
	if r := update.Newest(current, releases, major); r != nil {
		v.Latest, v.Url = r.Version, r.URL
	}
	_, v.UpdateAvailable = offeredRelease(current, releases, major)
	return v
}

// offeredRelease is the release the daily check offers over current: the newest
// of the major, when it is newer. ok is false otherwise.
func offeredRelease(current string, releases []update.Release, major int) (r update.Release, ok bool) {
	best := update.Newest(current, releases, major)
	if best == nil || !update.IsNewer(best.Version, current) {
		return update.Release{}, false
	}
	return *best, true
}

func (s *Server) SetUpdateCheck(ctx context.Context, req SetUpdateCheckRequestObject) (SetUpdateCheckResponseObject, error) {
	res, err := s.applier.Apply(ctx, func(tx *store.Tx) error {
		cur, err := tx.GetSettings(ctx)
		if err != nil {
			return err
		}
		cur.CheckUpdates = req.Body.Enabled
		return tx.UpdateSettings(ctx, cur)
	})
	if err != nil {
		return nil, err
	}
	if s.updates != nil {
		s.updates.Refresh()
	}
	return SetUpdateCheck200JSONResponse{
		Body:    UpdateCheck{Enabled: req.Body.Enabled},
		Headers: SetUpdateCheck200ResponseHeaders{XTraefikRestarted: res.Restarted},
	}, nil
}
