package api

import (
	"context"
	"errors"

	"github.com/mitto98/homelab-proxy-manager/internal/auth"
	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
)

// toAccessList maps a list to the API shape. Password hashes stay behind: the
// response carries usernames only.
func toAccessList(l model.AccessList) AccessList {
	users := make([]struct {
		Username string `json:"username"`
	}, len(l.Users))
	for i, u := range l.Users {
		users[i].Username = u.Username
	}
	return AccessList{Id: l.ID, Name: l.Name, Users: users, Rules: append([]string{}, l.Rules...), HostCount: l.HostCount}
}

// accessListFromInput builds a normalized, validated list from a request body.
// Passwords that were sent are hashed here, before the apply pipeline takes its
// lock, so bcrypt's cost is never paid while holding it; a user without one
// keeps an empty hash, which the store fills from the stored user (update) or
// refuses (create).
func accessListFromInput(id int64, in AccessListInput) (model.AccessList, error) {
	l := model.AccessList{ID: id, Name: in.Name, Rules: append([]string{}, in.Rules...)}
	for _, u := range in.Users {
		l.Users = append(l.Users, model.AccessListUser{Username: u.Username})
	}
	l.Normalize()
	if err := l.Validate(); err != nil {
		return l, err
	}
	for i, u := range in.Users {
		if u.Password == nil {
			continue
		}
		hash, err := auth.HashNewPassword("users", *u.Password)
		if err != nil {
			return l, err
		}
		l.Users[i].PasswordHash = hash
	}
	return l, nil
}

var accessListNotFound = Error{Error: "access list not found"}

// accessListConflict is the 409 body for a taken name, on field name.
func accessListConflict(err error) Error {
	field := "name"
	return Error{Error: err.Error(), Field: &field}
}

// requirePasswords refuses a create in which a user has no password: every user
// of a new list is new. (An update lets the store keep a stored hash.)
func requirePasswords(l model.AccessList) error {
	for _, u := range l.Users {
		if u.PasswordHash == "" {
			return &model.ValidationError{Field: "users", Message: "a password is required for the new user \"" + u.Username + "\""}
		}
	}
	return nil
}

func (s *Server) ListAccessLists(ctx context.Context, _ ListAccessListsRequestObject) (ListAccessListsResponseObject, error) {
	ls, err := s.store.ListAccessLists(ctx)
	if err != nil {
		return nil, err
	}
	out := make(ListAccessLists200JSONResponse, 0, len(ls))
	for _, l := range ls {
		out = append(out, toAccessList(l))
	}
	return out, nil
}

func (s *Server) CreateAccessList(ctx context.Context, req CreateAccessListRequestObject) (CreateAccessListResponseObject, error) {
	l, err := accessListFromInput(0, *req.Body)
	if err == nil {
		err = requirePasswords(l)
	}
	if err != nil {
		return CreateAccessList400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	var created model.AccessList
	res, err := s.applier.Apply(ctx, func(tx *store.Tx) (e error) {
		created, e = tx.CreateAccessList(ctx, l)
		return e
	})
	var taken *store.AccessListNameTakenError
	if errors.As(err, &taken) {
		return CreateAccessList409JSONResponse(accessListConflict(err)), nil
	}
	if err != nil {
		return nil, err
	}
	return CreateAccessList201JSONResponse{Body: toAccessList(created),
		Headers: CreateAccessList201ResponseHeaders{XTraefikRestarted: res.Restarted}}, nil
}

func (s *Server) GetAccessList(ctx context.Context, req GetAccessListRequestObject) (GetAccessListResponseObject, error) {
	l, err := s.store.GetAccessList(ctx, req.Id)
	if errors.Is(err, store.ErrNotFound) {
		return GetAccessList404JSONResponse(accessListNotFound), nil
	}
	if err != nil {
		return nil, err
	}
	return GetAccessList200JSONResponse(toAccessList(l)), nil
}

func (s *Server) UpdateAccessList(ctx context.Context, req UpdateAccessListRequestObject) (UpdateAccessListResponseObject, error) {
	l, err := accessListFromInput(req.Id, *req.Body)
	if err != nil {
		return UpdateAccessList400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	var updated model.AccessList
	res, err := s.applier.Apply(ctx, func(tx *store.Tx) (e error) {
		updated, e = tx.UpdateAccessList(ctx, l)
		return e
	})
	var taken *store.AccessListNameTakenError
	var invalid *model.ValidationError // a new user without a password
	switch {
	case errors.Is(err, store.ErrNotFound):
		return UpdateAccessList404JSONResponse(accessListNotFound), nil
	case errors.As(err, &taken):
		return UpdateAccessList409JSONResponse(accessListConflict(err)), nil
	case errors.As(err, &invalid):
		return UpdateAccessList400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	case err != nil:
		return nil, err
	}
	return UpdateAccessList200JSONResponse{Body: toAccessList(updated),
		Headers: UpdateAccessList200ResponseHeaders{XTraefikRestarted: res.Restarted}}, nil
}

func (s *Server) DeleteAccessList(ctx context.Context, req DeleteAccessListRequestObject) (DeleteAccessListResponseObject, error) {
	res, err := s.applier.Apply(ctx, func(tx *store.Tx) error { return tx.DeleteAccessList(ctx, req.Id) })
	var inUse *store.AccessListInUseError
	switch {
	case errors.Is(err, store.ErrNotFound):
		return DeleteAccessList404JSONResponse(accessListNotFound), nil
	case errors.As(err, &inUse):
		return DeleteAccessList409JSONResponse{Error: inUse.Error(), Domains: inUse.Domains}, nil
	case err != nil:
		return nil, err
	}
	return DeleteAccessList204Response{Headers: DeleteAccessList204ResponseHeaders{XTraefikRestarted: res.Restarted}}, nil
}
