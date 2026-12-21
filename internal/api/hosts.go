package api

import (
	"context"
	"errors"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
)

func toHost(h model.Host) Host {
	return Host{
		Id:                    h.ID,
		Kind:                  HostKind(h.Kind),
		Enabled:               h.Enabled,
		Domains:               h.Domains,
		UpstreamScheme:        HostUpstreamScheme(h.UpstreamScheme),
		UpstreamHost:          h.UpstreamHost,
		UpstreamPort:          h.UpstreamPort,
		UpstreamSkipTlsVerify: h.UpstreamSkipTLSVerify,
		AcmeResolverId:        h.ACMEResolverID,
		CustomCertificateId:   h.CustomCertificateID,
		AccessListId:          h.AccessListID,
		ForceHttps:            h.ForceHTTPS,
		HstsEnabled:           h.HSTSEnabled,
		HstsIncludeSubdomains: h.HSTSIncludeSubdomains,
		DefaultEntrypoint:     h.DefaultEntrypoint,
		EntrypointIds:         h.EntrypointIDs,
		CreatedAt:             h.CreatedAt,
		UpdatedAt:             h.UpdatedAt,
	}
}

// hostFromInput builds a normalized, validated Proxy Host from a request body.
// Optional booleans default to enabled = true and everything else false; an
// absent or null acmeResolverId means no certificate.
func hostFromInput(id int64, in HostInput) (model.Host, error) {
	h := model.Host{
		ID:                    id,
		Kind:                  model.KindProxy,
		Enabled:               true,
		Domains:               append([]string(nil), in.Domains...),
		UpstreamScheme:        string(in.UpstreamScheme),
		UpstreamHost:          in.UpstreamHost,
		UpstreamPort:          in.UpstreamPort,
		UpstreamSkipTLSVerify: in.UpstreamSkipTlsVerify != nil && *in.UpstreamSkipTlsVerify,
		ACMEResolverID:        in.AcmeResolverId,
		CustomCertificateID:   in.CustomCertificateId,
		AccessListID:          in.AccessListId,
		ForceHTTPS:            in.ForceHttps != nil && *in.ForceHttps,
		HSTSEnabled:           in.HstsEnabled != nil && *in.HstsEnabled,
		HSTSIncludeSubdomains: in.HstsIncludeSubdomains != nil && *in.HstsIncludeSubdomains,
		DefaultEntrypoint:     in.DefaultEntrypoint == nil || *in.DefaultEntrypoint,
		EntrypointIDs:         entrypointIDs(in.EntrypointIds),
	}
	if in.Enabled != nil {
		h.Enabled = *in.Enabled
	}
	h.Normalize()
	return h, h.Validate()
}

// invalidBody is the error body for a validation or conflict error: its message
// and, when known, the request field it is about.
func invalidBody(err error) Error {
	var ve *model.ValidationError
	if errors.As(err, &ve) {
		return Error{Error: ve.Message, Field: &ve.Field}
	}
	var taken *store.DomainTakenError
	if errors.As(err, &taken) {
		field := "domains"
		return Error{Error: taken.Error(), Field: &field}
	}
	var nameTaken *store.ResolverNameTakenError
	if errors.As(err, &nameTaken) {
		field := "name"
		return Error{Error: nameTaken.Error(), Field: &field}
	}
	return Error{Error: err.Error()}
}

var hostNotFound = Error{Error: "host not found"}

// deleteHostOfKind deletes a host only if it is of the given kind, so that the
// Proxy Hosts routes cannot remove a Redirection Host and the other way round
// (the id is "not found" there, as it is for reads and updates).
func deleteHostOfKind(ctx context.Context, tx *store.Tx, id int64, kind string) error {
	h, err := tx.GetHost(ctx, id)
	if err != nil {
		return err
	}
	if h.Kind != kind {
		return store.ErrNotFound
	}
	return tx.DeleteHost(ctx, id)
}

func (s *Server) ListHosts(ctx context.Context, _ ListHostsRequestObject) (ListHostsResponseObject, error) {
	hosts, err := s.store.ListHosts(ctx)
	if err != nil {
		return nil, err
	}
	out := make(ListHosts200JSONResponse, 0, len(hosts))
	for _, h := range hosts {
		if h.Kind == model.KindProxy { // Redirection Hosts have their own routes
			out = append(out, toHost(h))
		}
	}
	return out, nil
}

func (s *Server) CreateHost(ctx context.Context, req CreateHostRequestObject) (CreateHostResponseObject, error) {
	h, err := hostFromInput(0, *req.Body)
	if err != nil {
		return CreateHost400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	var created model.Host
	res, err := s.applier.Apply(ctx, func(tx *store.Tx) (e error) {
		created, e = tx.CreateHost(ctx, h)
		return e
	})
	var taken *store.DomainTakenError
	var invalid *model.ValidationError // what only the database can know, such as a missing resolver
	if errors.As(err, &taken) {
		return CreateHost409JSONResponse(invalidBody(err)), nil
	}
	if errors.As(err, &invalid) {
		return CreateHost400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	if err != nil {
		return nil, err
	}
	s.hostsChanged()
	return CreateHost201JSONResponse{Body: toHost(created),
		Headers: CreateHost201ResponseHeaders{XTraefikRestarted: res.Restarted}}, nil
}

func (s *Server) GetHost(ctx context.Context, req GetHostRequestObject) (GetHostResponseObject, error) {
	h, err := s.store.GetHost(ctx, req.Id)
	if err == nil && h.Kind != model.KindProxy {
		err = store.ErrNotFound
	}
	if errors.Is(err, store.ErrNotFound) {
		return GetHost404JSONResponse(hostNotFound), nil
	}
	if err != nil {
		return nil, err
	}
	return GetHost200JSONResponse(toHost(h)), nil
}

func (s *Server) UpdateHost(ctx context.Context, req UpdateHostRequestObject) (UpdateHostResponseObject, error) {
	h, err := hostFromInput(req.Id, *req.Body)
	if err != nil {
		return UpdateHost400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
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
		return UpdateHost400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	case errors.Is(err, store.ErrNotFound):
		return UpdateHost404JSONResponse(hostNotFound), nil
	case errors.As(err, &taken):
		return UpdateHost409JSONResponse(invalidBody(err)), nil
	case err != nil:
		return nil, err
	}
	s.hostsChanged()
	return UpdateHost200JSONResponse{Body: toHost(updated),
		Headers: UpdateHost200ResponseHeaders{XTraefikRestarted: res.Restarted}}, nil
}

func (s *Server) DeleteHost(ctx context.Context, req DeleteHostRequestObject) (DeleteHostResponseObject, error) {
	res, err := s.applier.Apply(ctx, func(tx *store.Tx) error { return deleteHostOfKind(ctx, tx, req.Id, model.KindProxy) })
	if errors.Is(err, store.ErrNotFound) {
		return DeleteHost404JSONResponse(hostNotFound), nil
	}
	if err != nil {
		return nil, err
	}
	s.hostsChanged()
	return DeleteHost204Response{Headers: DeleteHost204ResponseHeaders{XTraefikRestarted: res.Restarted}}, nil
}
