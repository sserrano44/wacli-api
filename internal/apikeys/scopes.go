// Package apikeys implements API key management and scope enforcement
// for the wacli HTTP API.
package apikeys

import "strings"

// Known scopes. Route-to-scope mapping lives in internal/api/scopes.go so the
// authorization surface is auditable from a single file.
const (
	ScopeReadMessages  = "read:messages"
	ScopeReadContacts  = "read:contacts"
	ScopeReadGroups    = "read:groups"
	ScopeReadMedia     = "read:media"
	ScopeWriteMessages = "write:messages"
	ScopeWriteGroups   = "write:groups"
)

// KnownScopes is the canonical list of concrete scopes a key can hold
// (wildcards like `read:*` and `*` are also accepted but not listed here).
var KnownScopes = []string{
	ScopeReadMessages,
	ScopeReadContacts,
	ScopeReadGroups,
	ScopeReadMedia,
	ScopeWriteMessages,
	ScopeWriteGroups,
}

// Allows reports whether any of keyScopes authorizes the required scope.
//
// Matching rules:
//   - Exact match:  "read:messages" allows "read:messages"
//   - Category wildcard: "read:*" allows any "read:<anything>"
//   - Global wildcard:   "*" allows everything
//   - Empty / whitespace-only scope strings are ignored
func Allows(keyScopes []string, required string) bool {
	required = strings.TrimSpace(required)
	if required == "" {
		return true
	}
	for _, s := range keyScopes {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if s == "*" || s == required {
			return true
		}
		if strings.HasSuffix(s, ":*") {
			prefix := s[:len(s)-1] // keep the colon, drop the '*'
			if strings.HasPrefix(required, prefix) {
				return true
			}
		}
	}
	return false
}

// NormalizeScopes trims, lowercases, de-duplicates, and preserves first-seen
// order. Returns nil for an all-empty input.
func NormalizeScopes(raw []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range raw {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// ParseScopeList parses a comma-separated scope string.
func ParseScopeList(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return NormalizeScopes(strings.Split(s, ","))
}

// ValidateScopes reports an error for any scope that does not match a known
// scope or an accepted wildcard form. Callers are expected to pass already-
// normalized scopes.
func ValidateScopes(scopes []string) error {
	for _, s := range scopes {
		if !isValidScope(s) {
			return &invalidScopeError{scope: s}
		}
	}
	return nil
}

func isValidScope(s string) bool {
	if s == "*" {
		return true
	}
	for _, known := range KnownScopes {
		if s == known {
			return true
		}
	}
	// Category wildcard: must correspond to an existing category prefix.
	if strings.HasSuffix(s, ":*") {
		prefix := s[:len(s)-1] // keep colon
		for _, known := range KnownScopes {
			if strings.HasPrefix(known, prefix) {
				return true
			}
		}
	}
	return false
}

type invalidScopeError struct{ scope string }

func (e *invalidScopeError) Error() string { return "unknown scope: " + e.scope }
