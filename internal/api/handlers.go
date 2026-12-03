package api

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strings"

	"github.com/mitto98/homelab-proxy-manager/internal/auth"
	"github.com/mitto98/homelab-proxy-manager/internal/model"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
	"github.com/mitto98/homelab-proxy-manager/internal/version"
)

var _ StrictServerInterface = (*Server)(nil)

// toUser maps a stored user to the API type, which has no password hash.
func toUser(u store.User) User {
	return User{Id: u.ID, Username: u.Username, Role: UserRole(u.Role), CreatedAt: u.CreatedAt}
}

func errorBody(msg string) ErrorJSONResponse { return ErrorJSONResponse{Error: msg} }

func requestFrom(ctx context.Context) *http.Request {
	r, _ := ctx.Value(requestKey{}).(*http.Request)
	return r
}

func (s *Server) GetStatus(ctx context.Context, _ GetStatusRequestObject) (GetStatusResponseObject, error) {
	n, err := s.store.CountUsers(ctx)
	if err != nil {
		return nil, err
	}
	return GetStatus200JSONResponse{SetupRequired: n == 0, Version: version.Version}, nil
}

func (s *Server) Setup(ctx context.Context, req SetupRequestObject) (SetupResponseObject, error) {
	in := *req.Body
	in.Username = model.NormalizeUsername(in.Username)
	if err := model.ValidateUsername(in.Username); err != nil {
		return Setup400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	hash, err := auth.HashNewPassword("password", in.Password)
	var ve *model.ValidationError
	if errors.As(err, &ve) {
		return Setup400JSONResponse{ErrorJSONResponse(invalidBody(err))}, nil
	}
	if err != nil {
		return nil, err
	}
	u, err := s.store.CreateFirstUser(ctx, in.Username, hash)
	if errors.Is(err, store.ErrSetupDone) {
		return Setup409JSONResponse{Error: "setup already completed"}, nil
	}
	if err != nil {
		return nil, err
	}
	cookie, err := s.startSession(ctx, u)
	if err != nil {
		return nil, err
	}
	return Setup201JSONResponse{Body: toUser(u), Headers: Setup201ResponseHeaders{SetCookie: &cookie}}, nil
}

func (s *Server) Login(ctx context.Context, req LoginRequestObject) (LoginResponseObject, error) {
	in := *req.Body
	addr := clientAddr(requestFrom(ctx))
	now := s.now()
	// Checked before any password work, and for unknown usernames too, so a
	// lockout reveals nothing about which usernames exist.
	if wait := s.logins.blocked(now, in.Username, addr); wait > 0 {
		secs := int(math.Ceil(wait.Seconds()))
		return Login429JSONResponse{
			Body:    Error{Error: "too many failed sign-ins; try again later"},
			Headers: Login429ResponseHeaders{RetryAfter: &secs},
		}, nil
	}
	u, err := s.store.UserByUsername(ctx, strings.TrimSpace(in.Username))
	hash := s.dummyHash
	if err == nil {
		hash = u.PasswordHash
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if !auth.CheckPassword(hash, in.Password) || err != nil {
		s.logins.fail(now, in.Username, addr)
		return Login401JSONResponse{Error: "invalid username or password"}, nil
	}
	s.logins.succeed(in.Username)
	_ = s.store.DeleteExpiredSessions(ctx, s.now())
	cookie, err := s.startSession(ctx, u)
	if err != nil {
		return nil, err
	}
	return Login200JSONResponse{Body: toUser(u), Headers: Login200ResponseHeaders{SetCookie: &cookie}}, nil
}

func (s *Server) Logout(ctx context.Context, _ LogoutRequestObject) (LogoutResponseObject, error) {
	r := requestFrom(ctx)
	if c, err := r.Cookie(cookieName); err == nil {
		_ = s.store.DeleteSession(ctx, auth.HashToken(c.Value))
	}
	cleared := (&http.Cookie{
		Name: cookieName, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: requestIsHTTPS(r), SameSite: http.SameSiteLaxMode,
	}).String()
	return Logout204Response{Headers: Logout204ResponseHeaders{SetCookie: &cleared}}, nil
}

func (s *Server) GetMe(ctx context.Context, _ GetMeRequestObject) (GetMeResponseObject, error) {
	// requireSession has already authenticated the request and stored the user;
	// failing closed here keeps a missing middleware from becoming a panic.
	u, ok := ctx.Value(userKey{}).(store.User)
	if !ok {
		return nil, errUnauthorized
	}
	return GetMe200JSONResponse(toUser(u)), nil
}

// startSession creates a session for u and returns the Set-Cookie header value.
func (s *Server) startSession(ctx context.Context, u store.User) (string, error) {
	token, hash, err := auth.NewToken()
	if err != nil {
		return "", err
	}
	expires := s.now().Add(sessionTTL)
	if err := s.store.CreateSession(ctx, hash, u.ID, expires); err != nil {
		return "", err
	}
	return (&http.Cookie{
		Name: cookieName, Value: token, Path: "/", Expires: expires,
		HttpOnly: true, Secure: requestIsHTTPS(requestFrom(ctx)), SameSite: http.SameSiteLaxMode,
	}).String(), nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
