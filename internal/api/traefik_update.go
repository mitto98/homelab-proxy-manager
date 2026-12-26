package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/mitto98/homelab-proxy-manager/internal/traefik"
	"github.com/mitto98/homelab-proxy-manager/internal/traefikupdate"
	"github.com/mitto98/homelab-proxy-manager/internal/update"
)

// TraefikUpdater is what the API needs from internal/traefikupdate.
// *traefikupdate.Updater implements it.
type TraefikUpdater interface {
	Status() traefikupdate.Status
	Update(ctx context.Context, version string) error
	Revert() error
}

// WithTraefikUpdater lets admins update Traefik. Without it the installation does
// not support that.
func WithTraefikUpdater(u TraefikUpdater) Option {
	return func(s *Server) { s.traefikUpdater = u }
}

// Messages for people, shown in the 409 answers.
const (
	msgNoUpdater   = "This installation cannot update Traefik from the Panel. Update Traefik with the package or the Docker image that installed it."
	msgChecksOff   = "Update checks are turned off, so the Panel offers no Traefik release. Turn them on in Settings to see one."
	msgNoOffer     = "No newer Traefik 3.x release is offered. The Panel checks once a day, so try again after the next check."
	msgUnreachable = "Traefik is not answering, so the Panel cannot tell which version to replace. Wait until Traefik is up and try again."
	msgBusy        = "A Traefik update is still running. Wait until it has finished."
	msgVersion     = "The Panel can only install a Traefik 3.x release that is newer than the one running."
	msgNothing     = "There is no previous Traefik to return to. A revert is possible after a successful update from the Panel."
	msgReplaced    = "Traefik was changed since the last update, so the Panel has no version to return to."
)

func (s *Server) GetTraefikUpdate(ctx context.Context, _ GetTraefikUpdateRequestObject) (GetTraefikUpdateResponseObject, error) {
	if s.traefikUpdater == nil {
		return GetTraefikUpdate200JSONResponse{Phase: UpdateIdle, Action: ActionUpdate}, nil
	}
	st := s.traefikUpdater.Status()
	running, answered, err := s.runningTraefik(ctx)
	if err != nil {
		return nil, err
	}
	out := traefikUpdateState(st)
	out.RevertTo = visibleRevertTo(st, running, answered)
	return GetTraefikUpdate200JSONResponse(out), nil
}

func (s *Server) StartTraefikUpdate(ctx context.Context, req StartTraefikUpdateRequestObject) (StartTraefikUpdateResponseObject, error) {
	if s.traefikUpdater == nil {
		return StartTraefikUpdate409JSONResponse{Error: msgNoUpdater}, nil
	}
	// Said first: while Traefik restarts, the checks below would blame something else.
	if s.traefikUpdater.Status().Phase.Running() {
		return StartTraefikUpdate409JSONResponse{Error: msgBusy}, nil
	}
	settings, err := s.store.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	// Without the check there is no offer, and the administrator must have seen one.
	if !settings.CheckUpdates {
		return StartTraefikUpdate409JSONResponse{Error: msgChecksOff}, nil
	}
	running, answered, err := s.runningTraefik(ctx)
	if err != nil {
		return nil, err
	}
	if !answered {
		return StartTraefikUpdate409JSONResponse{Error: msgUnreachable}, nil
	}
	var releases []update.Release
	if s.updates != nil {
		releases = s.updates.State().Traefik
	}
	offered, ok := offeredRelease(running, releases, traefik.SupportedMajor)
	if !ok {
		return StartTraefikUpdate409JSONResponse{Error: msgNoOffer}, nil
	}
	// The confirmed version must be the offered one, so that what is installed is
	// what the administrator saw in the dialog.
	if req.Body.Version != offered.Version {
		return StartTraefikUpdate409JSONResponse{Error: fmt.Sprintf(
			"Traefik %s is offered now, not %s. Reload the page to see the current offer.", offered.Version, req.Body.Version)}, nil
	}

	switch err := s.traefikUpdater.Update(ctx, req.Body.Version); {
	case errors.Is(err, traefikupdate.ErrBusy):
		return StartTraefikUpdate409JSONResponse{Error: msgBusy}, nil
	case errors.Is(err, traefikupdate.ErrVersion):
		return StartTraefikUpdate409JSONResponse{Error: msgVersion}, nil
	case errors.Is(err, traefikupdate.ErrUnreachable):
		return StartTraefikUpdate409JSONResponse{Error: msgUnreachable}, nil
	case err != nil:
		return nil, err
	}
	return StartTraefikUpdate202JSONResponse{
		Body:    traefikUpdateState(s.traefikUpdater.Status()),
		Headers: StartTraefikUpdate202ResponseHeaders{XTraefikRestarted: false},
	}, nil
}

func (s *Server) RevertTraefikUpdate(ctx context.Context, _ RevertTraefikUpdateRequestObject) (RevertTraefikUpdateResponseObject, error) {
	if s.traefikUpdater == nil {
		return RevertTraefikUpdate409JSONResponse{Error: msgNoUpdater}, nil
	}
	st := s.traefikUpdater.Status()
	// There is no target to show while a job runs, which is not the same as none.
	if st.Phase.Running() {
		return RevertTraefikUpdate409JSONResponse{Error: msgBusy}, nil
	}
	running, answered, err := s.runningTraefik(ctx)
	if err != nil {
		return nil, err
	}
	// The same target GET shows: a revert the page cannot offer is refused too.
	target := visibleRevertTo(st, running, answered)
	if target == "" {
		msg := msgNothing
		if st.RevertTo != "" {
			msg = msgReplaced
		}
		return RevertTraefikUpdate409JSONResponse{Error: msg}, nil
	}

	switch err := s.traefikUpdater.Revert(); {
	case errors.Is(err, traefikupdate.ErrBusy):
		return RevertTraefikUpdate409JSONResponse{Error: msgBusy}, nil
	case errors.Is(err, traefikupdate.ErrNothingToRevert):
		return RevertTraefikUpdate409JSONResponse{Error: msgNothing}, nil
	case err != nil:
		return nil, err
	}
	return RevertTraefikUpdate202JSONResponse{
		Body:    traefikUpdateState(s.traefikUpdater.Status()),
		Headers: RevertTraefikUpdate202ResponseHeaders{XTraefikRestarted: false},
	}, nil
}

// traefikUpdateState is the part of the answer the engine's status fills in.
func traefikUpdateState(st traefikupdate.Status) TraefikUpdate {
	return TraefikUpdate{
		Supported: true,
		Phase:     TraefikUpdatePhase(st.Phase),
		Action:    TraefikUpdateAction(st.Action),
		From:      st.From,
		To:        st.To,
		Error:     st.Error,
	}
}

// runningTraefik asks Traefik for its version. answered is false when its API
// does not answer, which is normal while Traefik restarts; err is only for the
// settings, which the Panel needs for the API's port.
func (s *Server) runningTraefik(ctx context.Context) (version string, answered bool, err error) {
	settings, err := s.store.GetSettings(ctx)
	if err != nil {
		return "", false, err
	}
	version, err = s.traefikClient(settings.APIPort).Version(ctx)
	if err != nil {
		if !traefik.IsUnreachable(err) {
			slog.Warn("traefik API answered unexpectedly; its version is unknown", "error", err)
		}
		return "", false, nil
	}
	return version, true, nil
}

// visibleRevertTo is the version a revert returns to, or empty when Traefik
// answers with another version than the one the update left: the administrator
// may have installed another Traefik since. While Traefik is unreachable the
// target stays, so that the page can still offer it.
func visibleRevertTo(st traefikupdate.Status, running string, answered bool) string {
	if answered && running != st.RevertFrom {
		return ""
	}
	return st.RevertTo
}
