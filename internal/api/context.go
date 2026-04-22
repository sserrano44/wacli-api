package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"

	"github.com/steipete/wacli/internal/apikeys"
)

type ctxKey int

const (
	ctxRequestID ctxKey = iota
	ctxAPIKey
	ctxScopeRequired
)

// requestIDFrom returns the request ID attached by requestIDMiddleware, or
// an empty string if none is set.
func requestIDFrom(ctx context.Context) string {
	v, _ := ctx.Value(ctxRequestID).(string)
	return v
}

// apiKeyFrom returns the authenticated API key for the request, or zero
// value if none is attached.
func apiKeyFrom(ctx context.Context) apikeys.Record {
	v, _ := ctx.Value(ctxAPIKey).(apikeys.Record)
	return v
}

// scopeRequiredFrom returns the scope required for the current route, or
// empty for routes that only require authentication.
func scopeRequiredFrom(ctx context.Context) string {
	v, _ := ctx.Value(ctxScopeRequired).(string)
	return v
}

func withRequestID(r *http.Request, id string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), ctxRequestID, id))
}

func withAPIKey(r *http.Request, rec apikeys.Record) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), ctxAPIKey, rec))
}

func withScopeRequired(r *http.Request, scope string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), ctxScopeRequired, scope))
}

func newRequestID() string {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "req_unknown"
	}
	return "req_" + hex.EncodeToString(buf[:])
}
