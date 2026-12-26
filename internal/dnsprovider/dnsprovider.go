// Package dnsprovider knows which DNS challenge providers Traefik accepts and
// which environment variables the Panel may write for them
// (docs/architecture.md section 7.6).
//
// The provider list is generated (providers_gen.go) from the lego version that
// Traefik requires; see gen/main.go.
package dnsprovider

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Limits that keep traefik.env small and sane. Real providers need a handful of
// short variables; a service account JSON goes through a *_FILE variable.
const (
	MaxVariables = 32
	MaxNameLen   = 128
	MaxValueLen  = 4096
)

// denied are lego providers the Panel refuses although lego has them. "exec"
// runs a program named in an environment variable, which would turn a Panel
// admin into code execution as Traefik's user, and "manual" waits for a person
// at a terminal, which Traefik never has.
var denied = map[string]bool{"exec": true, "manual": true}

// Known reports whether name is a provider the Panel accepts.
func Known(name string) bool {
	if denied[name] {
		return false
	}
	_, found := slices.BinarySearch(legoProviders, name)
	return found
}

// Names returns the accepted provider names, sorted. The slice is a copy.
func Names() []string {
	out := make([]string, 0, len(legoProviders))
	for _, n := range legoProviders {
		if !denied[n] {
			out = append(out, n)
		}
	}
	return out
}

// ValidateProvider checks a provider name.
func ValidateProvider(name string) error {
	if name == "" {
		return errors.New("a DNS provider is required")
	}
	if !Known(name) {
		return fmt.Errorf("%q is not a DNS provider that Traefik %s supports", name, TraefikVersion)
	}
	return nil
}

// A name starts with a letter or underscore: a leading digit is not a valid
// shell variable name, and the container's run script exports each line.
var nameRE = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

// ValidateName checks an environment variable name: upper-case letters, digits
// and underscore, and none of the names that change how Traefik starts or loads
// code (PATH, LD_*, TRAEFIK_*, and HPM_* because run-traefik reads them).
func ValidateName(name string) error {
	switch {
	case name == "":
		return errors.New("a variable name is required")
	case len(name) > MaxNameLen:
		return fmt.Errorf("a variable name is at most %d characters", MaxNameLen)
	case !nameRE.MatchString(name):
		return fmt.Errorf("%q is not a valid variable name: use upper-case letters, digits and underscores, not starting with a digit", name)
	case name == "PATH" || strings.HasPrefix(name, "LD_") || strings.HasPrefix(name, "TRAEFIK_") || strings.HasPrefix(name, "HPM_"):
		return fmt.Errorf("the variable %s may not be set here", name)
	}
	return nil
}

// ValidateValue checks a value so that one line of traefik.env means the same
// to every reader: systemd's EnvironmentFile (which interprets quotes and
// backslashes), Docker's --env-file and s6's run script (which take the text
// literally). The characters those readers disagree on are refused rather than
// escaped; real API tokens and keys do not use them.
func ValidateValue(value string) error {
	switch {
	case value == "":
		return errors.New("a value is required")
	case len(value) > MaxValueLen:
		return fmt.Errorf("a value is at most %d characters", MaxValueLen)
	case value != strings.TrimSpace(value):
		return errors.New("a value must not start or end with a space")
	}
	for _, r := range value {
		switch {
		case r < 0x20 || r == 0x7f:
			return errors.New("a value must not contain control characters or line breaks")
		case r == '"' || r == '\'' || r == '\\':
			return errors.New(`a value must not contain quotes or backslashes (", ' or \)`)
		}
	}
	return nil
}
