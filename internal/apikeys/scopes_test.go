package apikeys

import "testing"

func TestAllows(t *testing.T) {
	cases := []struct {
		name     string
		key      []string
		required string
		want     bool
	}{
		{"exact match", []string{"read:messages"}, "read:messages", true},
		{"category wildcard", []string{"read:*"}, "read:messages", true},
		{"category wildcard does not cross category", []string{"read:*"}, "write:messages", false},
		{"global wildcard", []string{"*"}, "write:messages", true},
		{"no scopes", nil, "read:messages", false},
		{"empty strings ignored", []string{"", "  "}, "read:messages", false},
		{"one of several", []string{"read:contacts", "read:messages"}, "read:messages", true},
		{"mismatched action", []string{"read:messages"}, "write:messages", false},
		{"category wildcard root mismatch", []string{"read:*"}, "read", false},
		{"required empty", []string{"read:messages"}, "", true},
		{"prefix wildcard does not match prefix without colon", []string{"read:*"}, "readonly:messages", false},
		{"admin:* not allowed if no admin category exists in key", []string{"read:*", "write:*"}, "admin:keys", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Allows(tc.key, tc.required); got != tc.want {
				t.Errorf("Allows(%v, %q) = %v, want %v", tc.key, tc.required, got, tc.want)
			}
		})
	}
}

func TestNormalizeScopes(t *testing.T) {
	got := NormalizeScopes([]string{"  READ:Messages ", "read:messages", "", "write:messages"})
	want := []string{"read:messages", "write:messages"}
	if len(got) != len(want) {
		t.Fatalf("len=%d want=%d (got=%v)", len(got), len(want), got)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("index %d: got %q, want %q", i, got[i], want[i])
		}
	}
}

func TestParseScopeList(t *testing.T) {
	got := ParseScopeList("read:*, write:messages ,,")
	want := []string{"read:*", "write:messages"}
	if len(got) != len(want) {
		t.Fatalf("len=%d want=%d (got=%v)", len(got), len(want), got)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("index %d: got %q, want %q", i, got[i], want[i])
		}
	}
}

func TestValidateScopes(t *testing.T) {
	if err := ValidateScopes([]string{"read:messages", "write:*", "*"}); err != nil {
		t.Errorf("valid scopes rejected: %v", err)
	}
	if err := ValidateScopes([]string{"admin:keys"}); err == nil {
		t.Errorf("expected admin:keys to be rejected (not a known scope)")
	}
	if err := ValidateScopes([]string{"bogus:*"}); err == nil {
		t.Errorf("expected bogus:* to be rejected (no matching category)")
	}
	if err := ValidateScopes([]string{"read:*"}); err != nil {
		t.Errorf("read:* should be accepted: %v", err)
	}
}
