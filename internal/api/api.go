// Package api implements the Panel's JSON HTTP API and serves the embedded SPA.
//
// The API contract is api/openapi.yaml. Go types, routing and the strict server
// interface are generated from it into api.gen.go; handlers live in handlers.go.
// Regenerate with scripts/generate.sh.
package api

//go:generate go tool oapi-codegen -config ../../api/oapi-codegen.yaml -o api.gen.go ../../api/openapi.yaml

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/mitto98/homelab-proxy-manager/internal/apply"
	"github.com/mitto98/homelab-proxy-manager/internal/auth"
	"github.com/mitto98/homelab-proxy-manager/internal/fallback"
	"github.com/mitto98/homelab-proxy-manager/internal/store"
)

const (
	cookieName = "hpm_session"
	sessionTTL = 14 * 24 * time.Hour
	maxBody    = 1 << 20
)

// errUnauthorized is returned by the session middleware and mapped to a 401.
var errUnauthorized = errors.New("not signed in")

// errForbidden is returned by the access middleware and mapped to a 403.
var errForbidden = errors.New("forbidden")

// Applier runs a change to the stored data through the apply pipeline: the
// change, rendering, validation and commit are atomic, and Traefik's files are
// written afterwards. *apply.Applier implements it. Every write to hosts goes
// through it so the generated files cannot drift from the database.
type Applier interface {
	Apply(ctx context.Context, change func(*store.Tx) error) (apply.Result, error)
	// LogsDir is the directory Traefik writes its log files into.
	LogsDir() string
}

// Server holds the API's dependencies and implements StrictServerInterface.
type Server struct {
	store   *store.Store
	applier Applier
	spa     fs.FS
	now     func() time.Time
	// traefikClient builds the client for Traefik's loopback API from the
	// api_port setting (see status.go).
	traefikClient ClientFactory
	// probe supplies cached upstream reachability (nil: hosts are not probed).
	probe UpstreamProbe
	// updates supplies the cached release check (nil: no check runs).
	updates UpdateChecker
	// traefikBundled is whether Traefik ships with the Panel (the Docker image).
	traefikBundled bool
	// traefikUpdater runs updates of Traefik (nil: this installation cannot update it).
	traefikUpdater TraefikUpdater
	// dummyHash is compared against when a username is unknown, so login timing
	// does not reveal which usernames exist.
	dummyHash string
	// logins limits failed sign-ins per username and per client address.
	logins *loginLimiter
}

// New builds the HTTP handler. Reads use st; changes to hosts go through ap.
// spa may be nil, in which case only /api is served.
func New(st *store.Store, ap Applier, spa fs.FS, opts ...Option) (http.Handler, error) {
	dummy, err := auth.HashPassword("dummy-password-for-timing")
	if err != nil {
		return nil, err
	}
	s := &Server{store: st, applier: ap, spa: spa, now: time.Now, dummyHash: dummy, logins: newLoginLimiter(), traefikClient: defaultClient}
	for _, o := range opts {
		o(s)
	}

	policies, err := loadPolicies()
	if err != nil {
		return nil, err
	}
	// Authentication and authorization are enforced here and only here, from
	// the contract: `security` requires a session, `x-role` a minimum role.
	strict := NewStrictHandlerWithOptions(s, []StrictMiddlewareFunc{s.withRequest, s.requireAccess(policies)},
		StrictHTTPServerOptions{
			RequestErrorHandlerFunc: func(w http.ResponseWriter, _ *http.Request, _ error) {
				writeError(w, http.StatusBadRequest, "invalid request body")
			},
			ResponseErrorHandlerFunc: responseError,
		})

	mux := http.NewServeMux()
	HandlerWithOptions(strict, StdHTTPServerOptions{
		BaseURL:    "/api",
		BaseRouter: mux,
		ErrorHandlerFunc: func(w http.ResponseWriter, _ *http.Request, err error) {
			writeError(w, http.StatusBadRequest, err.Error())
		},
	})
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})
	// Not under /api and no session: a request for an unknown domain must get
	// the page without logging in.
	mux.Handle(fallback.Path, fallback.Handler())
	if spa != nil {
		mux.HandleFunc("/", s.handleSPA)
	}
	return limitBody(requireJSON(mux)), nil
}

// limitBody caps request bodies on /api.
func limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") && r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		}
		next.ServeHTTP(w, r)
	})
}

// requireJSON rejects state-changing /api requests that are not JSON. Together
// with SameSite=Lax cookies this blocks cross-site form posts (a plain HTML form
// cannot send application/json without a CORS preflight). It applies even to
// operations without a request body, such as logout.
func requireJSON(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") &&
			r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions &&
			!strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			writeError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
			return
		}
		next.ServeHTTP(w, r)
	})
}

type (
	requestKey struct{}
	userKey    struct{}
)

// withRequest makes the HTTP request available to handlers, which otherwise
// only receive a context (they need it for TLS detection and the session cookie).
func (s *Server) withRequest(next StrictHandlerFunc, _ string) StrictHandlerFunc {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, in any) (any, error) {
		return next(context.WithValue(ctx, requestKey{}, r), w, r, in)
	}
}

// requireAccess enforces the contract's access policy for every operation:
// public operations pass through; every other operation needs a valid session
// (401 otherwise) whose user's role is at least the operation's x-role (403
// otherwise). It puts the signed-in user in the context. This is the only place
// roles are checked; handlers never look at them.
func (s *Server) requireAccess(policies map[string]operationPolicy) StrictMiddlewareFunc {
	return func(next StrictHandlerFunc, operationID string) StrictHandlerFunc {
		policy, ok := policies[operationID]
		if !ok {
			// Cannot happen when the spec and generated code come from the same
			// contract, but fail closed rather than open if it ever does.
			return func(context.Context, http.ResponseWriter, *http.Request, any) (any, error) {
				return nil, fmt.Errorf("operation %q has no access policy", operationID)
			}
		}
		if policy.public {
			return next
		}
		return func(ctx context.Context, w http.ResponseWriter, r *http.Request, in any) (any, error) {
			c, err := r.Cookie(cookieName)
			if err != nil {
				return nil, errUnauthorized
			}
			u, err := s.store.SessionUser(ctx, auth.HashToken(c.Value), s.now())
			if errors.Is(err, store.ErrNotFound) {
				return nil, errUnauthorized
			}
			if err != nil {
				return nil, err
			}
			if roleRank[u.Role] < roleRank[policy.role] {
				return nil, errForbidden
			}
			return next(context.WithValue(ctx, userKey{}, u), w, r, in)
		}
	}
}

// responseError maps errors returned by handlers and middleware to JSON errors.
func responseError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, errUnauthorized) {
		writeError(w, http.StatusUnauthorized, errUnauthorized.Error())
		return
	}
	if errors.Is(err, errForbidden) {
		writeError(w, http.StatusForbidden, errForbidden.Error())
		return
	}
	slog.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	writeError(w, http.StatusInternalServerError, "internal error")
}

// handleSPA serves embedded files, falling back to index.html so client-side
// routes work on reload.
func (s *Server) handleSPA(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" {
		name = "index.html"
	}
	if f, err := s.spa.Open(name); err == nil {
		st, serr := f.Stat()
		f.Close()
		if serr == nil && !st.IsDir() {
			http.ServeFileFS(w, r, s.spa, name)
			return
		}
	}
	if _, err := fs.Stat(s.spa, "index.html"); err != nil {
		http.Error(w, "web UI not built", http.StatusNotFound)
		return
	}
	http.ServeFileFS(w, r, s.spa, "index.html")
}
