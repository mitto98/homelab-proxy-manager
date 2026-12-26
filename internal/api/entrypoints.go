package api

import (
	"context"
	"errors"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
)

func toEntrypoint(e model.Entrypoint) Entrypoint {
	return Entrypoint{
		Id:                    e.ID,
		Name:                  e.Name,
		BindIp:                e.BindIP,
		HttpPort:              e.HTTPPort,
		HttpsPort:             e.HTTPSPort,
		PublicHttpsPort:       e.PublicHTTPSPort,
		CatchAll:              CatchAll(e.CatchAll),
		CatchAllScheme:        EntrypointCatchAllScheme(e.CatchAllScheme),
		CatchAllHost:          e.CatchAllHost,
		CatchAllPort:          e.CatchAllPort,
		CatchAllSkipTlsVerify: e.CatchAllSkipTLSVerify,
		CatchAllProxyProtocol: e.CatchAllProxyProtocol,
		CreatedAt:             e.CreatedAt,
		UpdatedAt:             e.UpdatedAt,
	}
}

// entrypointFromInput builds a normalized, validated entrypoint from a request
// body. An absent bindIp means every interface, an absent publicHttpsPort
// means the HTTPS port, and an absent catchAll means none. The body replaces
// the entrypoint, so the catch-all is never copied from the stored row.
func entrypointFromInput(id int64, in EntrypointInput) (model.Entrypoint, error) {
	e := model.Entrypoint{ID: id, Name: in.Name, HTTPPort: in.HttpPort, HTTPSPort: in.HttpsPort}
	if in.BindIp != nil {
		e.BindIP = *in.BindIp
	}
	if in.PublicHttpsPort != nil {
		e.PublicHTTPSPort = *in.PublicHttpsPort
	}
	if in.CatchAll != nil {
		e.CatchAll = string(*in.CatchAll)
	}
	if in.CatchAllScheme != nil {
		e.CatchAllScheme = string(*in.CatchAllScheme)
	}
	if in.CatchAllHost != nil {
		e.CatchAllHost = *in.CatchAllHost
	}
	if in.CatchAllPort != nil {
		e.CatchAllPort = *in.CatchAllPort
	}
	if in.CatchAllSkipTlsVerify != nil {
		e.CatchAllSkipTLSVerify = *in.CatchAllSkipTlsVerify
	}
	if in.CatchAllProxyProtocol != nil {
		e.CatchAllProxyProtocol = *in.CatchAllProxyProtocol
	}
	e.Normalize()
	return e, e.Validate()
}

var entrypointNotFound = Error{Error: "entrypoint not found"}

// entrypointIDs is the entrypoints a host request names; absent means none,
// which the host's validation refuses.
func entrypointIDs(in *[]int64) []int64 {
	if in == nil {
		return nil
	}
	return *in
}

func (s *Server) ListEntrypoints(ctx context.Context, _ ListEntrypointsRequestObject) (ListEntrypointsResponseObject, error) {
	es, err := s.store.ListEntrypoints(ctx)
	if err != nil {
		return nil, err
	}
	out := make(ListEntrypoints200JSONResponse, 0, len(es))
	for _, e := range es {
		out = append(out, toEntrypoint(e))
	}
	return out, nil
}

func (s *Server) CreateEntrypoint(ctx context.Context, req CreateEntrypointRequestObject) (CreateEntrypointResponseObject, error) {
	e, err := entrypointFromInput(0, *req.Body)
	if err != nil {
		return CreateEntrypoint400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	var created model.Entrypoint
	res, err := s.applier.Apply(ctx, func(tx *store.Tx) (e2 error) {
		created, e2 = tx.CreateEntrypoint(ctx, e)
		return e2
	})
	var invalid *model.ValidationError // a taken name or a clashing port, which only the store can know
	if errors.As(err, &invalid) {
		return CreateEntrypoint400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	if err != nil {
		return nil, err
	}
	return CreateEntrypoint201JSONResponse{Body: toEntrypoint(created),
		Headers: CreateEntrypoint201ResponseHeaders{XTraefikRestarted: res.Restarted}}, nil
}

func (s *Server) GetEntrypoint(ctx context.Context, req GetEntrypointRequestObject) (GetEntrypointResponseObject, error) {
	e, err := s.store.GetEntrypoint(ctx, req.Id)
	if errors.Is(err, store.ErrNotFound) {
		return GetEntrypoint404JSONResponse(entrypointNotFound), nil
	}
	if err != nil {
		return nil, err
	}
	return GetEntrypoint200JSONResponse(toEntrypoint(e)), nil
}

func (s *Server) UpdateEntrypoint(ctx context.Context, req UpdateEntrypointRequestObject) (UpdateEntrypointResponseObject, error) {
	e, err := entrypointFromInput(req.Id, *req.Body)
	if err != nil {
		return UpdateEntrypoint400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	var updated model.Entrypoint
	res, err := s.applier.Apply(ctx, func(tx *store.Tx) (e2 error) {
		updated, e2 = tx.UpdateEntrypoint(ctx, e)
		return e2
	})
	var invalid *model.ValidationError
	switch {
	case errors.Is(err, store.ErrNotFound):
		return UpdateEntrypoint404JSONResponse(entrypointNotFound), nil
	case errors.As(err, &invalid):
		return UpdateEntrypoint400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	case err != nil:
		return nil, err
	}
	return UpdateEntrypoint200JSONResponse{Body: toEntrypoint(updated),
		Headers: UpdateEntrypoint200ResponseHeaders{XTraefikRestarted: res.Restarted}}, nil
}

func (s *Server) DeleteEntrypoint(ctx context.Context, req DeleteEntrypointRequestObject) (DeleteEntrypointResponseObject, error) {
	res, err := s.applier.Apply(ctx, func(tx *store.Tx) error { return tx.DeleteEntrypoint(ctx, req.Id) })
	var inUse *store.EntrypointInUseError
	var challenge *store.HTTPChallengeListenerError
	switch {
	case errors.Is(err, store.ErrNotFound):
		return DeleteEntrypoint404JSONResponse(entrypointNotFound), nil
	case errors.As(err, &inUse):
		return DeleteEntrypoint409JSONResponse{Error: inUse.Error(), Domains: inUse.Domains}, nil
	case errors.As(err, &challenge):
		return DeleteEntrypoint409JSONResponse{Error: challenge.Error(), Domains: []string{}}, nil
	case err != nil:
		return nil, err
	}
	return DeleteEntrypoint204Response{Headers: DeleteEntrypoint204ResponseHeaders{XTraefikRestarted: res.Restarted}}, nil
}
