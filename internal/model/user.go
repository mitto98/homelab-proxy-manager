package model

import (
	"strings"
	"unicode/utf8"
)

// User roles. admin may do everything, viewer may only read.
const (
	RoleAdmin  = "admin"
	RoleViewer = "viewer"
)

// Limits for credentials. They are the one definition of the user rules; the
// API contract and the frontend mirror them.
const (
	MaxUsernameLength = 64
	// MinPasswordLength counts characters. Login deliberately does not check
	// it: a password set under an older, weaker rule must still sign in.
	MinPasswordLength = 12
	// MaxPasswordLength counts bytes: bcrypt only reads the first 72 and newer
	// versions refuse longer input, so a longer password is rejected rather
	// than silently truncated.
	MaxPasswordLength = 72
)

// NormalizeUsername trims surrounding space. Case is kept as typed (the
// database compares usernames case-insensitively).
func NormalizeUsername(s string) string { return strings.TrimSpace(s) }

// ValidateUsername checks a normalized username: 1 to 64 characters.
func ValidateUsername(s string) error {
	if s == "" {
		return invalid("username", "a username is required")
	}
	if utf8.RuneCountInString(s) > MaxUsernameLength {
		return invalid("username", "the username must be at most %d characters", MaxUsernameLength)
	}
	return nil
}

// ValidatePassword enforces the rule for a password being set or changed:
// at least 12 characters, at most 72 bytes, nothing else (no composition rule).
// The password is never trimmed: spaces are part of it.
func ValidatePassword(field, p string) error {
	if utf8.RuneCountInString(p) < MinPasswordLength {
		return invalid(field, "the password must be at least %d characters", MinPasswordLength)
	}
	if len(p) > MaxPasswordLength {
		return invalid(field, "the password must be at most %d bytes", MaxPasswordLength)
	}
	return nil
}

// ValidateRole checks that role is admin or viewer.
func ValidateRole(role string) error {
	if role != RoleAdmin && role != RoleViewer {
		return invalid("role", "the role must be %q or %q", RoleAdmin, RoleViewer)
	}
	return nil
}
