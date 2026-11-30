package model

import "strings"

// Default entrypoint ports, matching the settings migration. The Traefik API
// port avoids 8080, which upstreams commonly use.
const (
	DefaultHTTPPort  = 80
	DefaultHTTPSPort = 443
	DefaultAPIPort   = 8899
)

// Settings are the instance-wide options. Later stages add fields.
type Settings struct {
	// HTTPPort and HTTPSPort are the Traefik entrypoints "web" and "websecure".
	HTTPPort  int
	HTTPSPort int
	// APIPort is the loopback-only port of Traefik's API.
	APIPort int
	// DefaultACMEEmail pre-fills the contact email of new resolvers; empty means
	// none. DefaultResolverID is the resolver pre-selected for new hosts; nil
	// means none. Neither changes any generated file.
	DefaultACMEEmail  string
	DefaultResolverID *int64
}

// DefaultSettings returns the values the migration seeds.
func DefaultSettings() Settings {
	return Settings{HTTPPort: DefaultHTTPPort, HTTPSPort: DefaultHTTPSPort, APIPort: DefaultAPIPort}
}

// Normalize trims the default email.
func (s *Settings) Normalize() { s.DefaultACMEEmail = strings.TrimSpace(s.DefaultACMEEmail) }

// ValidateACME checks the stage 3 fields. An empty default email is valid
// (there is no default). That the default resolver exists is checked by the
// store, which can look it up.
func (s *Settings) ValidateACME() error {
	if s.DefaultACMEEmail == "" {
		return nil
	}
	if err := ValidateEmail("defaultAcmeEmail", s.DefaultACMEEmail); err != nil {
		return err
	}
	return nil
}
