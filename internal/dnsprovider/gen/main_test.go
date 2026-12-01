package main

import (
	"bytes"
	"os"
	"testing"
)

// TestGeneratedFileIsCurrent is the drift test: it regenerates the provider
// list from Traefik's and lego's published modules and fails when the checked-in
// file differs (a Traefik bump in the generator, or an edit by hand). It needs
// the Go module proxy (or a warm module cache), so it skips when the download
// fails, unless HPM_REQUIRE_LEGO=1 or HPM_REQUIRE_TRAEFIK=1 (the CI gate sets
// the latter) says that a skip is a failure.
func TestGeneratedFileIsCurrent(t *testing.T) {
	want, err := Generate(TraefikVersion)
	if err != nil {
		if os.Getenv("HPM_REQUIRE_LEGO") == "1" || os.Getenv("HPM_REQUIRE_TRAEFIK") == "1" {
			t.Fatalf("cannot regenerate the provider list: %v", err)
		}
		t.Skipf("cannot download Traefik and lego (set HPM_REQUIRE_LEGO=1 to fail instead): %v", err)
	}
	got, err := os.ReadFile("../providers_gen.go")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("internal/dnsprovider/providers_gen.go is out of date; run scripts/generate-dns-providers.sh")
	}
}
