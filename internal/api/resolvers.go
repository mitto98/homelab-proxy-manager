package api

import (
	"context"
	"errors"

	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
)

func toResolver(r model.Resolver) AcmeResolver {
	return AcmeResolver{
		Id:         r.ID,
		Name:       r.Name,
		Email:      r.Email,
		Challenge:  AcmeResolverChallenge(r.Challenge),
		UseStaging: r.UseStaging,
		CreatedAt:  r.CreatedAt,
		UpdatedAt:  r.UpdatedAt,
	}
}

// resolverFromInput builds a normalized, validated resolver from a request
// body. useStaging defaults to false.
func resolverFromInput(id int64, in AcmeResolverInput) (model.Resolver, error) {
	r := model.Resolver{
		ID:         id,
		Name:       in.Name,
		Email:      in.Email,
		Challenge:  string(in.Challenge),
		UseStaging: in.UseStaging != nil && *in.UseStaging,
	}
	r.Normalize()
	return r, r.Validate()
}

var resolverNotFound = Error{Error: "resolver not found"}

func (s *Server) ListAcmeResolvers(ctx context.Context, _ ListAcmeResolversRequestObject) (ListAcmeResolversResponseObject, error) {
	rs, err := s.store.ListResolvers(ctx)
	if err != nil {
		return nil, err
	}
	out := make(ListAcmeResolvers200JSONResponse, 0, len(rs))
	for _, r := range rs {
		out = append(out, toResolver(r))
	}
	return out, nil
}

func (s *Server) CreateAcmeResolver(ctx context.Context, req CreateAcmeResolverRequestObject) (CreateAcmeResolverResponseObject, error) {
	r, err := resolverFromInput(0, *req.Body)
	if err != nil {
		return CreateAcmeResolver400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	var created model.Resolver
	res, err := s.applier.Apply(ctx, func(tx *store.Tx) (e error) {
		created, e = tx.CreateResolver(ctx, r)
		return e
	})
	var taken *store.ResolverNameTakenError
	var invalid *model.ValidationError // what only the database can know: the DNS challenge needs a provider
	if errors.As(err, &taken) {
		return CreateAcmeResolver409JSONResponse(invalidBody(err)), nil
	}
	if errors.As(err, &invalid) {
		return CreateAcmeResolver400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	if err != nil {
		return nil, err
	}
	return CreateAcmeResolver201JSONResponse{Body: toResolver(created),
		Headers: CreateAcmeResolver201ResponseHeaders{XTraefikRestarted: res.Restarted}}, nil
}

func (s *Server) GetAcmeResolver(ctx context.Context, req GetAcmeResolverRequestObject) (GetAcmeResolverResponseObject, error) {
	r, err := s.store.GetResolver(ctx, req.Id)
	if errors.Is(err, store.ErrNotFound) {
		return GetAcmeResolver404JSONResponse(resolverNotFound), nil
	}
	if err != nil {
		return nil, err
	}
	return GetAcmeResolver200JSONResponse(toResolver(r)), nil
}

func (s *Server) UpdateAcmeResolver(ctx context.Context, req UpdateAcmeResolverRequestObject) (UpdateAcmeResolverResponseObject, error) {
	r, err := resolverFromInput(req.Id, *req.Body)
	if err != nil {
		return UpdateAcmeResolver400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	var updated model.Resolver
	res, err := s.applier.Apply(ctx, func(tx *store.Tx) (e error) {
		updated, e = tx.UpdateResolver(ctx, r)
		return e
	})
	var taken *store.ResolverNameTakenError
	var locked *store.ResolverChallengeLockedError
	var invalid *model.ValidationError
	switch {
	case errors.Is(err, store.ErrNotFound):
		return UpdateAcmeResolver404JSONResponse(resolverNotFound), nil
	case errors.As(err, &invalid):
		return UpdateAcmeResolver400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	case errors.As(err, &taken):
		return UpdateAcmeResolver409JSONResponse(invalidBody(err)), nil
	case errors.As(err, &locked):
		field := "challenge"
		return UpdateAcmeResolver409JSONResponse(Error{Error: locked.Error(), Field: &field}), nil
	case err != nil:
		return nil, err
	}
	return UpdateAcmeResolver200JSONResponse{Body: toResolver(updated),
		Headers: UpdateAcmeResolver200ResponseHeaders{XTraefikRestarted: res.Restarted}}, nil
}

func (s *Server) DeleteAcmeResolver(ctx context.Context, req DeleteAcmeResolverRequestObject) (DeleteAcmeResolverResponseObject, error) {
	res, err := s.applier.Apply(ctx, func(tx *store.Tx) error { return tx.DeleteResolver(ctx, req.Id) })
	var inUse *store.ResolverInUseError
	switch {
	case errors.Is(err, store.ErrNotFound):
		return DeleteAcmeResolver404JSONResponse(resolverNotFound), nil
	case errors.As(err, &inUse):
		return DeleteAcmeResolver409JSONResponse{Error: inUse.Error(), Domains: inUse.Domains}, nil
	case err != nil:
		return nil, err
	}
	return DeleteAcmeResolver204Response{Headers: DeleteAcmeResolver204ResponseHeaders{XTraefikRestarted: res.Restarted}}, nil
}

func toSettings(s model.Settings) Settings {
	return Settings{DefaultAcmeEmail: s.DefaultACMEEmail, DefaultResolverId: s.DefaultResolverID}
}

func (s *Server) GetSettings(ctx context.Context, _ GetSettingsRequestObject) (GetSettingsResponseObject, error) {
	v, err := s.store.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	return GetSettings200JSONResponse(toSettings(v)), nil
}

func (s *Server) UpdateSettings(ctx context.Context, req UpdateSettingsRequestObject) (UpdateSettingsResponseObject, error) {
	in := model.Settings{DefaultACMEEmail: req.Body.DefaultAcmeEmail, DefaultResolverID: req.Body.DefaultResolverId}
	in.Normalize()
	if err := in.ValidateACME(); err != nil {
		return UpdateSettings400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	var stored model.Settings
	res, err := s.applier.Apply(ctx, func(tx *store.Tx) error {
		// Read-modify-write: only the stage 3 fields are editable here, the
		// ports keep their stored values.
		cur, err := tx.GetSettings(ctx)
		if err != nil {
			return err
		}
		cur.DefaultACMEEmail, cur.DefaultResolverID = in.DefaultACMEEmail, in.DefaultResolverID
		if err := tx.UpdateSettings(ctx, cur); err != nil {
			return err
		}
		stored = cur
		return nil
	})
	var ve *model.ValidationError
	if errors.As(err, &ve) {
		return UpdateSettings400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	if err != nil {
		return nil, err
	}
	return UpdateSettings200JSONResponse{Body: toSettings(stored),
		Headers: UpdateSettings200ResponseHeaders{XTraefikRestarted: res.Restarted}}, nil
}
