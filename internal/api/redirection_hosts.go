package api

import (
	"context"
	"errors"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
)

func toRedirectionHost(h model.Host) RedirectionHost {
	return RedirectionHost{
		Id:                   h.ID,
		Kind:                 Redirect,
		Enabled:              h.Enabled,
		Domains:              h.Domains,
		RedirectTarget:       h.RedirectTarget,
		RedirectStatusCode:   RedirectionHostRedirectStatusCode(h.RedirectStatusCode),
		RedirectPreservePath: h.RedirectPreservePath,
		AcmeResolverId:       h.ACMEResolverID,
		CustomCertificateId:  h.CustomCertificateID,
		ForceHttps:           h.ForceHTTPS,
		DefaultEntrypoint:    h.DefaultEntrypoint,
		EntrypointIds:        h.EntrypointIDs,
		CreatedAt:            h.CreatedAt,
		UpdatedAt:            h.UpdatedAt,
	}
}

// redirectionHostFromInput builds a normalized, validated Redirection Host from
// a request body. Absent optional fields mean enabled, status 301, path
// preserved, no certificate and no forced HTTPS.
func redirectionHostFromInput(id int64, in RedirectionHostInput) (model.Host, error) {
	h := model.Host{
		ID:                   id,
		Kind:                 model.KindRedirect,
		Enabled:              true,
		Domains:              append([]string(nil), in.Domains...),
		RedirectTarget:       in.RedirectTarget,
		RedirectStatusCode:   model.RedirectPermanent,
		RedirectPreservePath: true,
		ACMEResolverID:       in.AcmeResolverId,
		CustomCertificateID:  in.CustomCertificateId,
		ForceHTTPS:           in.ForceHttps != nil && *in.ForceHttps,
		DefaultEntrypoint:    in.DefaultEntrypoint == nil || *in.DefaultEntrypoint,
		EntrypointIDs:        entrypointIDs(in.EntrypointIds),
	}
	if in.Enabled != nil {
		h.Enabled = *in.Enabled
	}
	if in.RedirectStatusCode != nil {
		h.RedirectStatusCode = int(*in.RedirectStatusCode)
	}
	if in.RedirectPreservePath != nil {
		h.RedirectPreservePath = *in.RedirectPreservePath
	}
	h.Normalize()
	return h, h.Validate()
}

func (s *Server) ListRedirectionHosts(ctx context.Context, _ ListRedirectionHostsRequestObject) (ListRedirectionHostsResponseObject, error) {
	hosts, err := s.store.ListHosts(ctx)
	if err != nil {
		return nil, err
	}
	out := make(ListRedirectionHosts200JSONResponse, 0, len(hosts))
	for _, h := range hosts {
		if h.Kind == model.KindRedirect {
			out = append(out, toRedirectionHost(h))
		}
	}
	return out, nil
}

func (s *Server) CreateRedirectionHost(ctx context.Context, req CreateRedirectionHostRequestObject) (CreateRedirectionHostResponseObject, error) {
	h, err := redirectionHostFromInput(0, *req.Body)
	if err != nil {
		return CreateRedirectionHost400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	var created model.Host
	res, err := s.applier.Apply(ctx, func(tx *store.Tx) (e error) {
		created, e = tx.CreateHost(ctx, h)
		return e
	})
	var taken *store.DomainTakenError
	var invalid *model.ValidationError // what only the database can know: a missing resolver, a redirect cycle
	if errors.As(err, &taken) {
		return CreateRedirectionHost409JSONResponse(invalidBody(err)), nil
	}
	if errors.As(err, &invalid) {
		return CreateRedirectionHost400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	if err != nil {
		return nil, err
	}
	return CreateRedirectionHost201JSONResponse{Body: toRedirectionHost(created),
		Headers: CreateRedirectionHost201ResponseHeaders{XTraefikRestarted: res.Restarted}}, nil
}

func (s *Server) GetRedirectionHost(ctx context.Context, req GetRedirectionHostRequestObject) (GetRedirectionHostResponseObject, error) {
	h, err := s.store.GetHost(ctx, req.Id)
	if err == nil && h.Kind != model.KindRedirect {
		err = store.ErrNotFound
	}
	if errors.Is(err, store.ErrNotFound) {
		return GetRedirectionHost404JSONResponse(hostNotFound), nil
	}
	if err != nil {
		return nil, err
	}
	return GetRedirectionHost200JSONResponse(toRedirectionHost(h)), nil
}

func (s *Server) UpdateRedirectionHost(ctx context.Context, req UpdateRedirectionHostRequestObject) (UpdateRedirectionHostResponseObject, error) {
	h, err := redirectionHostFromInput(req.Id, *req.Body)
	if err != nil {
		return UpdateRedirectionHost400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	var updated model.Host
	res, err := s.applier.Apply(ctx, func(tx *store.Tx) (e error) {
		updated, e = tx.UpdateHost(ctx, h)
		return e
	})
	var taken *store.DomainTakenError
	var invalid *model.ValidationError
	switch {
	case errors.As(err, &invalid):
		return UpdateRedirectionHost400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	case errors.Is(err, store.ErrNotFound):
		return UpdateRedirectionHost404JSONResponse(hostNotFound), nil
	case errors.As(err, &taken):
		return UpdateRedirectionHost409JSONResponse(invalidBody(err)), nil
	case err != nil:
		return nil, err
	}
	return UpdateRedirectionHost200JSONResponse{Body: toRedirectionHost(updated),
		Headers: UpdateRedirectionHost200ResponseHeaders{XTraefikRestarted: res.Restarted}}, nil
}

func (s *Server) DeleteRedirectionHost(ctx context.Context, req DeleteRedirectionHostRequestObject) (DeleteRedirectionHostResponseObject, error) {
	res, err := s.applier.Apply(ctx, func(tx *store.Tx) error {
		return deleteHostOfKind(ctx, tx, req.Id, model.KindRedirect)
	})
	if errors.Is(err, store.ErrNotFound) {
		return DeleteRedirectionHost404JSONResponse(hostNotFound), nil
	}
	if err != nil {
		return nil, err
	}
	return DeleteRedirectionHost204Response{Headers: DeleteRedirectionHost204ResponseHeaders{XTraefikRestarted: res.Restarted}}, nil
}
