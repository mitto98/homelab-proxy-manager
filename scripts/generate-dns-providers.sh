#!/usr/bin/env bash
# Regenerates internal/dnsprovider/providers_gen.go: the DNS challenge provider
# names of the lego version that Traefik requires (docs/architecture.md 7.6).
# Needs network access to the Go module proxy. Run it when the Traefik version in
# internal/dnsprovider/gen/main.go (and packaging/Dockerfile) changes.
set -euo pipefail
cd "$(dirname "$0")/.."

go run ./internal/dnsprovider/gen "$@"
