package model

import (
	"errors"
	"strings"
	"testing"
)

func fieldOf(t *testing.T, err error) string {
	t.Helper()
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("got %v, want a *ValidationError", err)
	}
	return ve.Field
}

func TestValidatePasswordBounds(t *testing.T) {
	ok := []string{
		strings.Repeat("a", 12), // exactly the minimum
		strings.Repeat("a", 72), // exactly the maximum
		"            ",          // 12 spaces: no composition rule
		strings.Repeat("é", 12), // 12 characters, 24 bytes
		strings.Repeat("é", 36), // 36 characters, 72 bytes
	}
	for _, p := range ok {
		if err := ValidatePassword("password", p); err != nil {
			t.Errorf("%d chars / %d bytes rejected: %v", len([]rune(p)), len(p), err)
		}
	}
	bad := []string{
		"",
		strings.Repeat("a", 11), // one under the minimum
		strings.Repeat("é", 11), // 11 characters although 22 bytes
		strings.Repeat("a", 73), // one over the maximum
		strings.Repeat("é", 37), // 74 bytes
	}
	for _, p := range bad {
		if f := fieldOf(t, ValidatePassword("newPassword", p)); f != "newPassword" {
			t.Errorf("field = %q, want the one given", f)
		}
	}
}

func TestValidateUsername(t *testing.T) {
	if err := ValidateUsername(strings.Repeat("a", 64)); err != nil {
		t.Errorf("64 characters rejected: %v", err)
	}
	if err := ValidateUsername(strings.Repeat("é", 64)); err != nil {
		t.Errorf("64 multi-byte characters rejected: %v", err)
	}
	for _, s := range []string{"", strings.Repeat("a", 65)} {
		if f := fieldOf(t, ValidateUsername(s)); f != "username" {
			t.Errorf("field = %q", f)
		}
	}
	if got := NormalizeUsername("  Ann \t"); got != "Ann" {
		t.Errorf("NormalizeUsername = %q", got)
	}
	// A name that is only space is empty once normalized.
	if f := fieldOf(t, ValidateUsername(NormalizeUsername("   "))); f != "username" {
		t.Errorf("blank username: field %q", f)
	}
}

func TestValidateRole(t *testing.T) {
	for _, r := range []string{RoleAdmin, RoleViewer} {
		if err := ValidateRole(r); err != nil {
			t.Errorf("%q rejected: %v", r, err)
		}
	}
	for _, r := range []string{"", "root", "Admin", "ADMIN"} {
		if f := fieldOf(t, ValidateRole(r)); f != "role" {
			t.Errorf("%q: field %q", r, f)
		}
	}
}
