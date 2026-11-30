package api

import (
	"context"
	"errors"
	"fmt"

	"github.com/mitto98/homelab-proxy-manager/internal/auth"
	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
)

var userNotFound = Error{Error: "user not found"}

// validationOf returns err when it is a validation error, so handlers can turn
// it into a 400 and pass anything else on as a server error.
func validationOf(err error) (*model.ValidationError, bool) {
	var ve *model.ValidationError
	return ve, errors.As(err, &ve)
}

// currentSession returns the token hash of the session making the request, so
// a password change can keep it.
func currentSession(ctx context.Context) string {
	if r := requestFrom(ctx); r != nil {
		if c, err := r.Cookie(cookieName); err == nil {
			return auth.HashToken(c.Value)
		}
	}
	return ""
}

// User changes never touch Traefik, so every mutation here reports
// X-Traefik-Restarted: false (the contract requires the header on all of them).

func (s *Server) ListUsers(ctx context.Context, _ ListUsersRequestObject) (ListUsersResponseObject, error) {
	us, err := s.store.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	out := make(ListUsers200JSONResponse, 0, len(us))
	for _, u := range us {
		out = append(out, toUser(u))
	}
	return out, nil
}

func (s *Server) GetUser(ctx context.Context, req GetUserRequestObject) (GetUserResponseObject, error) {
	u, err := s.store.GetUser(ctx, req.Id)
	if errors.Is(err, store.ErrNotFound) {
		return GetUser404JSONResponse(userNotFound), nil
	}
	if err != nil {
		return nil, err
	}
	return GetUser200JSONResponse(toUser(u)), nil
}

func (s *Server) CreateUser(ctx context.Context, req CreateUserRequestObject) (CreateUserResponseObject, error) {
	in := *req.Body
	username := model.NormalizeUsername(in.Username)
	err := model.ValidateUsername(username)
	if err == nil {
		err = model.ValidateRole(string(in.Role))
	}
	var hash string
	if err == nil {
		hash, err = auth.HashNewPassword("password", string(in.Password))
	}
	if _, ok := validationOf(err); ok {
		return CreateUser400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	if err != nil {
		return nil, err
	}
	u, err := s.store.CreateUser(ctx, username, hash, string(in.Role))
	if errors.Is(err, store.ErrConflict) {
		field := "username"
		return CreateUser409JSONResponse{Error: fmt.Sprintf("a user named %q already exists", username), Field: &field}, nil
	}
	if err != nil {
		return nil, err
	}
	return CreateUser201JSONResponse{Body: toUser(u), Headers: CreateUser201ResponseHeaders{XTraefikRestarted: false}}, nil
}

func (s *Server) UpdateUser(ctx context.Context, req UpdateUserRequestObject) (UpdateUserResponseObject, error) {
	in := *req.Body
	err := model.ValidateRole(string(in.Role))
	upd := store.UserUpdate{Role: string(in.Role)}
	if err == nil && in.Password != nil {
		upd.PasswordHash, err = auth.HashNewPassword("password", string(*in.Password))
	}
	if _, ok := validationOf(err); ok {
		return UpdateUser400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	if err != nil {
		return nil, err
	}
	// An admin who sets their own password here keeps the session they are
	// using; setting someone else's ends all of that user's sessions.
	if me, ok := ctx.Value(userKey{}).(store.User); ok && me.ID == req.Id {
		upd.KeepSession = currentSession(ctx)
	}
	u, err := s.store.UpdateUser(ctx, req.Id, upd)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return UpdateUser404JSONResponse(userNotFound), nil
	case errors.Is(err, store.ErrLastAdmin):
		field := "role"
		return UpdateUser409JSONResponse{Error: "the last admin cannot be demoted: make another user an admin first", Field: &field}, nil
	case err != nil:
		return nil, err
	}
	return UpdateUser200JSONResponse{Body: toUser(u), Headers: UpdateUser200ResponseHeaders{XTraefikRestarted: false}}, nil
}

func (s *Server) DeleteUser(ctx context.Context, req DeleteUserRequestObject) (DeleteUserResponseObject, error) {
	err := s.store.DeleteUser(ctx, req.Id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return DeleteUser404JSONResponse(userNotFound), nil
	case errors.Is(err, store.ErrLastAdmin):
		return DeleteUser409JSONResponse{Error: "the last admin cannot be deleted: make another user an admin first"}, nil
	case err != nil:
		return nil, err
	}
	return DeleteUser204Response{Headers: DeleteUser204ResponseHeaders{XTraefikRestarted: false}}, nil
}

func (s *Server) ChangeOwnPassword(ctx context.Context, req ChangeOwnPasswordRequestObject) (ChangeOwnPasswordResponseObject, error) {
	me, ok := ctx.Value(userKey{}).(store.User)
	if !ok {
		return nil, errUnauthorized
	}
	in := *req.Body
	// A wrong current password is a 400 on that field, not a 401: the client
	// treats 401 as "signed out".
	if !auth.CheckPassword(me.PasswordHash, in.CurrentPassword) {
		field := "currentPassword"
		return ChangeOwnPassword400JSONResponse{ErrorJSONResponse{Error: "the current password is not correct", Field: &field}}, nil
	}
	hash, err := auth.HashNewPassword("newPassword", string(in.NewPassword))
	if _, bad := validationOf(err); bad {
		return ChangeOwnPassword400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	if err != nil {
		return nil, err
	}
	// Other sessions end (someone who knew the old password may hold one);
	// the one making the request stays.
	err = s.store.WithTx(ctx, func(tx *store.Tx) error {
		return tx.SetPasswordHash(ctx, me.ID, hash, currentSession(ctx))
	})
	if err != nil {
		return nil, err
	}
	return ChangeOwnPassword204Response{Headers: ChangeOwnPassword204ResponseHeaders{XTraefikRestarted: false}}, nil
}
