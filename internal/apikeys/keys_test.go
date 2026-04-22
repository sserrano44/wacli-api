package apikeys

import (
	"strings"
	"testing"
	"time"
)

func TestGenerateKey(t *testing.T) {
	k, err := GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	if !strings.HasPrefix(k, KeyPrefix) {
		t.Errorf("expected key to start with %q, got %q", KeyPrefix, k)
	}
	body := strings.TrimPrefix(k, KeyPrefix)
	// base64url(no padding) of 32 bytes = 43 characters.
	if len(body) != 43 {
		t.Errorf("expected encoded body length 43, got %d (%q)", len(body), body)
	}
	// No padding or path-unsafe chars.
	if strings.ContainsAny(body, "=+/") {
		t.Errorf("key body contains non-url-safe chars: %q", body)
	}

	k2, _ := GenerateKey()
	if k == k2 {
		t.Errorf("two calls returned the same key")
	}
}

func TestHashKeyDeterministic(t *testing.T) {
	h1 := HashKey("wacli_abc")
	h2 := HashKey("wacli_abc")
	if h1 != h2 {
		t.Errorf("HashKey not deterministic: %q vs %q", h1, h2)
	}
	if len(h1) != 64 {
		t.Errorf("expected 64-char hex digest, got %d", len(h1))
	}
	if h1 == HashKey("wacli_abd") {
		t.Errorf("HashKey returned same digest for different input")
	}
}

func TestDisplayPrefix(t *testing.T) {
	if got := DisplayPrefix("wacli_abcdefghij"); got != "wacli_abcdef" {
		t.Errorf("DisplayPrefix mismatch: %q", got)
	}
	if got := DisplayPrefix("short"); got != "short" {
		t.Errorf("short input should be returned verbatim: %q", got)
	}
}

func TestGenerateIDFormat(t *testing.T) {
	id, err := GenerateID()
	if err != nil {
		t.Fatalf("GenerateID: %v", err)
	}
	if !strings.HasPrefix(id, "k_") {
		t.Errorf("expected id to start with 'k_', got %q", id)
	}
	// 5 bytes base32-encoded (no padding) = 8 chars -> total 10.
	if len(id) != 10 {
		t.Errorf("expected id length 10, got %d (%q)", len(id), id)
	}
}

func TestParseExpiry(t *testing.T) {
	if got, err := ParseExpiry(""); err != nil || !got.IsZero() {
		t.Errorf("empty should be zero/no-expiry, got %v %v", got, err)
	}
	if got, err := ParseExpiry("never"); err != nil || !got.IsZero() {
		t.Errorf("never should be zero/no-expiry, got %v %v", got, err)
	}
	if got, err := ParseExpiry("1h"); err != nil || got.IsZero() {
		t.Errorf("1h should yield a non-zero deadline, got %v %v", got, err)
	}
	now := time.Now().UTC()
	got, err := ParseExpiry("30d")
	if err != nil {
		t.Fatalf("30d: %v", err)
	}
	delta := got.Sub(now)
	min, max := 29*24*time.Hour, 31*24*time.Hour
	if delta < min || delta > max {
		t.Errorf("30d deadline not ~30 days out: %s", delta)
	}
	if _, err := ParseExpiry("garbage"); err == nil {
		t.Errorf("expected garbage input to fail")
	}
	if _, err := ParseExpiry("0h"); err == nil {
		t.Errorf("expected zero duration to fail")
	}
}
