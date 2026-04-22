package api

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/steipete/wacli/internal/apikeys"
)

// statusRecorder captures the response status for access logging.
type statusRecorder struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.wrote {
		return
	}
	r.wrote = true
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if !r.wrote {
		r.WriteHeader(http.StatusOK)
	}
	return r.ResponseWriter.Write(b)
}

// requestIDMiddleware attaches a unique request ID to every request and
// echoes it in the X-Request-Id header.
func requestIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := newRequestID()
		w.Header().Set("X-Request-Id", id)
		next.ServeHTTP(w, withRequestID(r, id))
	})
}

// accessLogMiddleware emits one structured log line per request. It runs
// after auth so the authenticated key ID is available.
func accessLogMiddleware(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}

			next.ServeHTTP(rec, r)

			key := apiKeyFrom(r.Context())
			logger.Info("api request",
				"request_id", requestIDFrom(r.Context()),
				"method", r.Method,
				"path", r.URL.Path,
				"status", rec.status,
				"duration_ms", time.Since(start).Milliseconds(),
				"key_id", key.ID,
				"scope_required", scopeRequiredFrom(r.Context()),
			)
		})
	}
}

// recoveryMiddleware turns panics into 500 responses and logs the stack.
func recoveryMiddleware(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if rv := recover(); rv != nil {
					logger.Error("api panic",
						"request_id", requestIDFrom(r.Context()),
						"panic", fmt.Sprintf("%v", rv),
						"stack", string(debug.Stack()),
					)
					writeError(w, http.StatusInternalServerError, "internal_error", "internal server error", "")
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

// authMiddleware validates the Authorization: Bearer header against the
// API-key store. On success it attaches the record to the request context;
// on failure it returns the appropriate 401.
func authMiddleware(store apikeys.Store, logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token, err := bearerToken(r)
			if err != nil {
				writeError(w, http.StatusUnauthorized, "missing_authorization", "", "")
				return
			}
			rec, err := apikeys.Authenticate(store, token)
			switch {
			case errors.Is(err, apikeys.ErrMissingAuth):
				writeError(w, http.StatusUnauthorized, "missing_authorization", "", "")
				return
			case errors.Is(err, apikeys.ErrInvalidKey):
				writeError(w, http.StatusUnauthorized, "invalid_key", "", "")
				return
			case errors.Is(err, apikeys.ErrRevoked):
				writeError(w, http.StatusUnauthorized, "key_revoked", "", "")
				return
			case errors.Is(err, apikeys.ErrExpired):
				writeError(w, http.StatusUnauthorized, "key_expired", "", "")
				return
			case err != nil:
				logger.Error("api auth lookup",
					"request_id", requestIDFrom(r.Context()),
					"err", err,
				)
				writeError(w, http.StatusInternalServerError, "internal_error", "auth lookup failed", "")
				return
			}

			// Best-effort: update last_used asynchronously. Errors are logged
			// only — a transient write failure should not fail the request.
			go func(id string) {
				if err := store.TouchAPIKeyLastUsed(id); err != nil {
					logger.Warn("api: touch last_used", "key_id", id, "err", err)
				}
			}(rec.ID)

			next.ServeHTTP(w, withAPIKey(r, rec))
		})
	}
}

// bearerToken extracts the plaintext bearer token from the Authorization
// header. Returns ErrMissingAuth if the header is absent or malformed.
func bearerToken(r *http.Request) (string, error) {
	h := r.Header.Get("Authorization")
	if h == "" {
		return "", apikeys.ErrMissingAuth
	}
	const prefix = "Bearer "
	if !strings.HasPrefix(h, prefix) {
		return "", apikeys.ErrMissingAuth
	}
	token := strings.TrimSpace(h[len(prefix):])
	if token == "" {
		return "", apikeys.ErrMissingAuth
	}
	return token, nil
}

// scopeMiddleware enforces that the authenticated key has the required
// scope. It also stashes the scope on the context so access logs can
// record what was checked.
func scopeMiddleware(required string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r = withScopeRequired(r, required)
			if required == "" {
				next.ServeHTTP(w, r)
				return
			}
			rec := apiKeyFrom(r.Context())
			if !apikeys.Allows(rec.Scopes, required) {
				writeError(w, http.StatusForbidden, "insufficient_scope", "", required)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// chain applies middlewares in reverse so that the first middleware in the
// slice becomes the outermost wrapper.
func chain(h http.Handler, mws ...func(http.Handler) http.Handler) http.Handler {
	for i := len(mws) - 1; i >= 0; i-- {
		h = mws[i](h)
	}
	return h
}
