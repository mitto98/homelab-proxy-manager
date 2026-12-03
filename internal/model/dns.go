package model

import (
	"fmt"
	"sort"

	"github.com/mitto98/homelab-proxy-manager/internal/dnsprovider"
)

// DNSConfig is the instance's DNS challenge provider: its lego name and the
// environment variables Traefik reads for it (docs/architecture.md 7.6). Env
// holds plaintext and exists only in memory; the store keeps it encrypted and
// no API type carries it.
type DNSConfig struct {
	Provider string
	Env      map[string]string
}

// IsSet reports whether a provider is configured.
func (c DNSConfig) IsSet() bool { return c.Provider != "" }

// Names returns the variable names, sorted.
func (c DNSConfig) Names() []string {
	names := make([]string, 0, len(c.Env))
	for n := range c.Env {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Validate checks a DNS configuration. The empty configuration (no provider,
// no variables) is valid and means "no DNS challenge". Errors are
// *ValidationError naming the API field.
func (c DNSConfig) Validate() error {
	if c.Provider == "" {
		if len(c.Env) > 0 {
			return invalid("provider", "choose a DNS provider before adding variables")
		}
		return nil
	}
	if err := dnsprovider.ValidateProvider(c.Provider); err != nil {
		return invalid("provider", "%s", err.Error())
	}
	if len(c.Env) > dnsprovider.MaxVariables {
		return invalid("variables", "at most %d variables", dnsprovider.MaxVariables)
	}
	for _, n := range c.Names() {
		if err := dnsprovider.ValidateName(n); err != nil {
			return invalid("variables", "%s", err.Error())
		}
		if err := dnsprovider.ValidateValue(c.Env[n]); err != nil {
			// The value is never echoed: it is a secret.
			return invalid("variables", "the value of %s: %s", n, err.Error())
		}
	}
	return nil
}

// String never prints values, so a DNSConfig logged by accident leaks nothing.
func (c DNSConfig) String() string {
	return fmt.Sprintf("DNSConfig{%s, variables: %v}", c.Provider, c.Names())
}
