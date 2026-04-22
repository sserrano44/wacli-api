package store

import (
	"errors"
	"testing"
	"time"

	"github.com/steipete/wacli/internal/apikeys"
)

func TestAPIKeyCRUD(t *testing.T) {
	db := openTestDB(t)

	plaintext, err := apikeys.GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	id, err := apikeys.GenerateID()
	if err != nil {
		t.Fatalf("GenerateID: %v", err)
	}

	rec, err := db.CreateAPIKey(apikeys.CreateParams{
		ID:        id,
		Name:      "openclaw",
		KeyHash:   apikeys.HashKey(plaintext),
		KeyPrefix: apikeys.DisplayPrefix(plaintext),
		Scopes:    []string{"read:*"},
	})
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	if rec.ID != id {
		t.Fatalf("ID mismatch: %q", rec.ID)
	}
	if rec.CreatedAt.IsZero() {
		t.Fatalf("CreatedAt should be set")
	}

	byID, err := db.GetAPIKeyByID(id)
	if err != nil {
		t.Fatalf("GetAPIKeyByID: %v", err)
	}
	if byID.Name != "openclaw" || byID.Scopes[0] != "read:*" {
		t.Fatalf("unexpected record: %+v", byID)
	}

	byHash, err := db.GetAPIKeyByHash(apikeys.HashKey(plaintext))
	if err != nil {
		t.Fatalf("GetAPIKeyByHash: %v", err)
	}
	if byHash.ID != id {
		t.Fatalf("hash lookup returned wrong key: %q", byHash.ID)
	}

	if _, err := db.GetAPIKeyByHash("nope"); !errors.Is(err, apikeys.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}

	list, err := db.ListAPIKeys()
	if err != nil {
		t.Fatalf("ListAPIKeys: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("expected 1 key, got %d", len(list))
	}

	if err := db.TouchAPIKeyLastUsed(id); err != nil {
		t.Fatalf("TouchAPIKeyLastUsed: %v", err)
	}
	touched, _ := db.GetAPIKeyByID(id)
	if touched.LastUsedAt.IsZero() {
		t.Fatalf("LastUsedAt not updated")
	}

	if err := db.RevokeAPIKey(id); err != nil {
		t.Fatalf("RevokeAPIKey: %v", err)
	}
	rev, _ := db.GetAPIKeyByID(id)
	if !rev.Revoked() {
		t.Fatalf("expected key to be revoked")
	}
	if err := db.RevokeAPIKey(id); !errors.Is(err, apikeys.ErrRevoked) {
		t.Fatalf("second revoke should return ErrRevoked, got %v", err)
	}
	if err := db.RevokeAPIKey("k_missing"); !errors.Is(err, apikeys.ErrNotFound) {
		t.Fatalf("revoke missing should return ErrNotFound, got %v", err)
	}
}

func TestAuthenticateFlow(t *testing.T) {
	db := openTestDB(t)

	plaintext, _ := apikeys.GenerateKey()
	id, _ := apikeys.GenerateID()
	if _, err := db.CreateAPIKey(apikeys.CreateParams{
		ID:        id,
		Name:      "t",
		KeyHash:   apikeys.HashKey(plaintext),
		KeyPrefix: apikeys.DisplayPrefix(plaintext),
		Scopes:    []string{"read:messages"},
		ExpiresAt: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}

	// Happy path.
	rec, err := apikeys.Authenticate(db, plaintext)
	if err != nil {
		t.Fatalf("Authenticate happy path: %v", err)
	}
	if rec.ID != id {
		t.Fatalf("wrong record: %q", rec.ID)
	}

	// Missing header.
	if _, err := apikeys.Authenticate(db, ""); !errors.Is(err, apikeys.ErrMissingAuth) {
		t.Errorf("empty bearer: got %v, want ErrMissingAuth", err)
	}

	// Wrong prefix.
	if _, err := apikeys.Authenticate(db, "bearer_bogus"); !errors.Is(err, apikeys.ErrInvalidKey) {
		t.Errorf("bad prefix: got %v, want ErrInvalidKey", err)
	}

	// Unknown key.
	unknown, _ := apikeys.GenerateKey()
	if _, err := apikeys.Authenticate(db, unknown); !errors.Is(err, apikeys.ErrInvalidKey) {
		t.Errorf("unknown key: got %v, want ErrInvalidKey", err)
	}

	// Revoked key -> ErrRevoked.
	if err := db.RevokeAPIKey(id); err != nil {
		t.Fatalf("RevokeAPIKey: %v", err)
	}
	if _, err := apikeys.Authenticate(db, plaintext); !errors.Is(err, apikeys.ErrRevoked) {
		t.Errorf("revoked: got %v, want ErrRevoked", err)
	}
}

func TestExpiredKey(t *testing.T) {
	db := openTestDB(t)

	plaintext, _ := apikeys.GenerateKey()
	id, _ := apikeys.GenerateID()
	// Set expiry in the past.
	if _, err := db.CreateAPIKey(apikeys.CreateParams{
		ID:        id,
		Name:      "t",
		KeyHash:   apikeys.HashKey(plaintext),
		KeyPrefix: apikeys.DisplayPrefix(plaintext),
		Scopes:    []string{"read:messages"},
		ExpiresAt: time.Now().Add(-time.Minute),
	}); err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	if _, err := apikeys.Authenticate(db, plaintext); !errors.Is(err, apikeys.ErrExpired) {
		t.Errorf("expired: got %v, want ErrExpired", err)
	}
}
