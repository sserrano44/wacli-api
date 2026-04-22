package apikeys

import (
	"errors"
	"strings"
	"time"
)

var (
	ErrNotFound    = errors.New("api key not found")
	ErrRevoked     = errors.New("api key revoked")
	ErrExpired     = errors.New("api key expired")
	ErrInvalidKey  = errors.New("invalid api key")
	ErrMissingAuth = errors.New("missing authorization")
)

// Record is a stored API key as seen by the CLI / API server. It never
// contains the plaintext key — only its hash and a short display prefix.
type Record struct {
	ID         string
	Name       string
	KeyHash    string
	KeyPrefix  string
	Scopes     []string
	CreatedAt  time.Time
	LastUsedAt time.Time
	ExpiresAt  time.Time
	RevokedAt  time.Time
}

// Expired reports whether the record has a non-zero ExpiresAt that has
// already passed.
func (r Record) Expired() bool {
	return !r.ExpiresAt.IsZero() && time.Now().UTC().After(r.ExpiresAt)
}

// Revoked reports whether the record has a non-zero RevokedAt.
func (r Record) Revoked() bool {
	return !r.RevokedAt.IsZero()
}

// CreateParams bundles everything needed to persist a new key. Callers
// (CLI) pre-generate the ID, plaintext, hash, and display prefix so the
// plaintext key never leaves creator scope.
type CreateParams struct {
	ID        string
	Name      string
	KeyHash   string
	KeyPrefix string
	Scopes    []string
	ExpiresAt time.Time // zero = never
}

// Store is the persistence surface the api + CLI layers depend on. The
// production implementation lives in internal/store (methods on *store.DB).
type Store interface {
	CreateAPIKey(p CreateParams) (Record, error)
	GetAPIKeyByID(id string) (Record, error)
	GetAPIKeyByHash(hash string) (Record, error)
	ListAPIKeys() ([]Record, error)
	RevokeAPIKey(id string) error
	TouchAPIKeyLastUsed(id string) error
}

// Authenticate hashes the supplied plaintext bearer token and returns the
// matching Record, or one of ErrMissingAuth / ErrInvalidKey / ErrRevoked /
// ErrExpired.
func Authenticate(s Store, plaintext string) (Record, error) {
	plaintext = strings.TrimSpace(plaintext)
	if plaintext == "" {
		return Record{}, ErrMissingAuth
	}
	if !strings.HasPrefix(plaintext, KeyPrefix) {
		return Record{}, ErrInvalidKey
	}
	rec, err := s.GetAPIKeyByHash(HashKey(plaintext))
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return Record{}, ErrInvalidKey
		}
		return Record{}, err
	}
	if rec.Revoked() {
		return rec, ErrRevoked
	}
	if rec.Expired() {
		return rec, ErrExpired
	}
	return rec, nil
}
