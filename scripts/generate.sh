#!/usr/bin/env bash
# Regenerates everything derived from api/openapi.yaml:
#   internal/api/api.gen.go      Go types, routing and the strict server interface (oapi-codegen)
#   web/src/api/schema.d.ts      TypeScript types for the client (openapi-typescript)
# CI runs this script and fails if it leaves a diff.
set -euo pipefail
cd "$(dirname "$0")/.."

# The embedded spec is compressed, and another Go version compresses it to other
# bytes. Use the version of go.mod, as CI does, whatever is installed.
GOTOOLCHAIN="go$(sed -n 's/^go //p' go.mod)"
export GOTOOLCHAIN
go generate ./...
(cd web && npm ci --no-audit --no-fund && npm run generate:api)
