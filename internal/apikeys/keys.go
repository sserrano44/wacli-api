package apikeys

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// KeyPrefix is the string every plaintext wacli API key begins with. It lets
// callers eyeball a credential as "a wacli key" in logs / env files.
const KeyPrefix = "wacli_"

// displayPrefixLen is how many characters of the plaintext key are stored in
// the database for display purposes (never enough to guess the rest).
const displayPrefixLen = 12

// GenerateKey returns a freshly-generated plaintext API key. The caller must
// show this to the user exactly once and persist only what HashKey returns.
func GenerateKey() (string, error) {
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generate key bytes: %w", err)
	}
	encoded := base64.RawURLEncoding.EncodeToString(buf[:])
	return KeyPrefix + encoded, nil
}

// HashKey returns the canonical storage representation of a plaintext key
// (lowercase SHA-256 hex). Only this value ever touches disk.
func HashKey(plaintext string) string {
	sum := sha256.Sum256([]byte(plaintext))
	return hex.EncodeToString(sum[:])
}

// DisplayPrefix returns the short, non-secret fragment shown in list output.
// Safe to log.
func DisplayPrefix(plaintext string) string {
	if len(plaintext) <= displayPrefixLen {
		return plaintext
	}
	return plaintext[:displayPrefixLen]
}

// GenerateID returns a short, random, CLI-friendly identifier like "k_7x3kqz9a".
// Collision probability is vanishingly small for a personal-tool keyring; the
// store-level UNIQUE constraint backstops the rare unlucky case.
func GenerateID() (string, error) {
	var buf [5]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generate id bytes: %w", err)
	}
	enc := strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(buf[:]))
	return "k_" + enc, nil
}

// ParseExpiry converts the CLI --expires argument into an absolute deadline.
// Accepts: "" or "never" (no expiry), a Go duration ("720h", "15m"), or a
// day-suffixed value ("30d"). Returns a zero time.Time for "never".
func ParseExpiry(s string) (time.Time, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" || s == "never" {
		return time.Time{}, nil
	}
	d, err := parseDuration(s)
	if err != nil {
		return time.Time{}, err
	}
	if d <= 0 {
		return time.Time{}, fmt.Errorf("expiry must be positive")
	}
	return time.Now().UTC().Add(d), nil
}

func parseDuration(s string) (time.Duration, error) {
	// Handle "<n>d" / "<n>w" suffixes that Go's time.ParseDuration doesn't accept.
	if len(s) > 1 {
		suffix := s[len(s)-1]
		switch suffix {
		case 'd', 'w':
			n, err := strconv.Atoi(s[:len(s)-1])
			if err != nil {
				return 0, fmt.Errorf("invalid duration %q", s)
			}
			mult := time.Duration(24) * time.Hour
			if suffix == 'w' {
				mult *= 7
			}
			return time.Duration(n) * mult, nil
		}
	}
	return time.ParseDuration(s)
}
