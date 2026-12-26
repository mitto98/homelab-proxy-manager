package dnsprovider

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

func TestProviders(t *testing.T) {
	for _, ok := range []string{"cloudflare", "digitalocean", "hetzner", "route53", "acme-dns"} {
		if !Known(ok) || ValidateProvider(ok) != nil {
			t.Errorf("%s should be accepted", ok)
		}
	}
	// "exec" and "manual" exist in lego but are refused (see denied).
	for _, bad := range []string{"", "nonesuch", "Cloudflare", "exec", "manual", " cloudflare"} {
		if Known(bad) || ValidateProvider(bad) == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
}

func TestNamesAreSortedAndWithoutDenied(t *testing.T) {
	names := Names()
	if !sort.StringsAreSorted(names) || len(names) < 100 {
		t.Fatalf("names: sorted=%v len=%d", sort.StringsAreSorted(names), len(names))
	}
	for _, n := range names {
		if denied[n] {
			t.Errorf("%s must not be offered", n)
		}
	}
	if !sort.StringsAreSorted(legoProviders) {
		t.Fatal("legoProviders must be sorted: Known uses a binary search")
	}
}

func TestValidateName(t *testing.T) {
	for _, ok := range []string{"CF_DNS_API_TOKEN", "AWS_REGION", "A", "_X", "HETZNER_API_KEY", "X1"} {
		if err := ValidateName(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"", "cf_token", "A-B", "A B", "1ABC", "A=B", "PATH", "LD_PRELOAD", "LD_LIBRARY_PATH",
		"TRAEFIK_LOG_LEVEL", "TRAEFIK_", "HPM_DATA_DIR", "ÄB", strings.Repeat("A", MaxNameLen+1),
	} {
		if ValidateName(bad) == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
	// Prefixes only: names that merely contain them are fine.
	for _, ok := range []string{"PATHS", "MY_LD_X", "XTRAEFIK_A", "LDX"} {
		if err := ValidateName(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
}

func TestValidateValue(t *testing.T) {
	for _, ok := range []string{"abc", "a b", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", "t0k+en=", "a#b", "$HOME", "{{x}}", "é"} {
		if err := ValidateValue(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"", " a", "a ", "a\nb", "a\rb", "a\x00b", "a\tb", "a\x7fb", `a"b`, "a'b", `a\b`, strings.Repeat("a", MaxValueLen+1),
	} {
		if ValidateValue(bad) == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
}

// The generated file names the Traefik release it was made for. It must be the
// one the container image ships, or the list describes another lego.
func TestTraefikVersionMatchesImage(t *testing.T) {
	b, err := os.ReadFile("../../packaging/Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^ARG TRAEFIK_IMAGE=traefik:(v[0-9.]+)`).FindSubmatch(b)
	if m == nil {
		t.Fatal("TRAEFIK_IMAGE not found in packaging/Dockerfile")
	}
	if string(m[1]) != TraefikVersion {
		t.Fatalf("Dockerfile ships Traefik %s but providers_gen.go was made for %s; run scripts/generate-dns-providers.sh after bumping internal/dnsprovider/gen", m[1], TraefikVersion)
	}
}
