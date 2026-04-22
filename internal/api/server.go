// Package api implements the wacli HTTP server — a thin REST facade that
// reuses the same internal/ packages the CLI uses. Every route is bearer-
// authenticated against internal/apikeys and scope-checked against
// scopes.go.
package api

import (
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/steipete/wacli/internal/app"
	"github.com/steipete/wacli/internal/apikeys"
	"github.com/steipete/wacli/internal/store"
)

// Deps bundles the dependencies every handler may need. Callers construct
// a *Server once per process (handlers hold no state of their own).
type Deps struct {
	App       *app.App
	Store     *store.DB
	APIKeys   apikeys.Store
	StoreDir  string
	Version   string
	Logger    *slog.Logger
	NowFunc   func() time.Time // injected for tests
}

// Server is the HTTP facade. Call Handler() to get the mux; the caller is
// responsible for running it under http.Server (see cmd/wacli/serve.go).
type Server struct {
	deps    Deps
	handler http.Handler
}

// New constructs a Server and wires every route defined in scopes.go. It
// returns an error if any configured dep is missing.
func New(deps Deps) (*Server, error) {
	if deps.App == nil || deps.Store == nil || deps.APIKeys == nil {
		return nil, errors.New("api: app, store, and apikeys dependencies are required")
	}
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	if deps.NowFunc == nil {
		deps.NowFunc = func() time.Time { return time.Now().UTC() }
	}

	s := &Server{deps: deps}
	s.handler = s.buildHandler()
	return s, nil
}

// Handler returns the configured http.Handler. Safe to pass directly to
// http.Server.
func (s *Server) Handler() http.Handler { return s.handler }

func (s *Server) buildHandler() http.Handler {
	mux := http.NewServeMux()

	// System routes — no scope gate beyond "valid, non-revoked key".
	mux.Handle("GET /v1/health", s.route("", http.HandlerFunc(s.handleHealth)))
	mux.Handle("GET /v1/me", s.route("", http.HandlerFunc(s.handleMe)))

	// Messages
	mux.Handle("GET /v1/messages", s.route("read:messages", http.HandlerFunc(s.handleListMessages)))
	mux.Handle("GET /v1/messages/{id}", s.route("read:messages", http.HandlerFunc(s.handleGetMessage)))
	mux.Handle("GET /v1/messages/{id}/media", s.route("read:media", http.HandlerFunc(s.handleGetMedia)))
	mux.Handle("POST /v1/messages", s.route("write:messages", http.HandlerFunc(s.handleSendMessage)))

	// Chats
	mux.Handle("GET /v1/chats", s.route("read:messages", http.HandlerFunc(s.handleListChats)))
	mux.Handle("GET /v1/chats/{jid}", s.route("read:messages", http.HandlerFunc(s.handleGetChat)))

	// Contacts
	mux.Handle("GET /v1/contacts", s.route("read:contacts", http.HandlerFunc(s.handleListContacts)))
	mux.Handle("GET /v1/contacts/{jid}", s.route("read:contacts", http.HandlerFunc(s.handleGetContact)))

	// Groups
	mux.Handle("GET /v1/groups", s.route("read:groups", http.HandlerFunc(s.handleListGroups)))
	mux.Handle("GET /v1/groups/{jid}", s.route("read:groups", http.HandlerFunc(s.handleGetGroup)))
	mux.Handle("POST /v1/groups/{jid}/rename", s.route("write:groups", http.HandlerFunc(s.handleRenameGroup)))
	mux.Handle("POST /v1/groups/{jid}/participants/add", s.route("write:groups", http.HandlerFunc(s.handleAddParticipants)))
	mux.Handle("POST /v1/groups/{jid}/participants/remove", s.route("write:groups", http.HandlerFunc(s.handleRemoveParticipants)))

	// Fallback for unknown routes (still runs the outer middleware chain).
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "no such route", "")
	})

	// Outer middleware: request id → access log → recovery → auth.
	// Scope check is applied per-route by s.route().
	return chain(mux,
		requestIDMiddleware,
		accessLogMiddleware(s.deps.Logger),
		recoveryMiddleware(s.deps.Logger),
		authMiddleware(s.deps.APIKeys, s.deps.Logger),
	)
}

// route wraps a handler with the scope check for the required scope.
// Passing "" means "no scope required beyond authentication".
func (s *Server) route(required string, h http.Handler) http.Handler {
	return scopeMiddleware(required)(h)
}

// paginationDefaults returns the (limit, cursor) pair parsed from the query.
// limit is clamped to [1, maxLimit].
func paginationDefaults(r *http.Request, defaultLimit, maxLimit int) (int, string) {
	limit := defaultLimit
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			limit = n
		}
	}
	if limit <= 0 {
		limit = defaultLimit
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	return limit, r.URL.Query().Get("cursor")
}

// cursorEncode / cursorDecode are a minimal base64 wrapper so cursors are
// opaque to clients but easy to inspect during debugging.
func cursorEncode(s string) string {
	if s == "" {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString([]byte(s))
}

func cursorDecode(s string) (string, error) {
	if s == "" {
		return "", nil
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// parseTimeParam reads a RFC3339 or YYYY-MM-DD query parameter.
func parseTimeParam(r *http.Request, name string) (*time.Time, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return nil, nil
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return &t, nil
	}
	if t, err := time.Parse("2006-01-02", v); err == nil {
		return &t, nil
	}
	return nil, errors.New("unsupported time format for " + name + " (use RFC3339 or YYYY-MM-DD)")
}

// Shutdown is a convenience pass-through for tests; the real server uses
// http.Server.Shutdown directly (see cmd/wacli/serve.go).
func (s *Server) Shutdown(ctx context.Context) error { return nil }
