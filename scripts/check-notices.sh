#!/usr/bin/env bash
# Fails when THIRD-PARTY-NOTICES or packaging/THIRD-PARTY-NOTICES.docker is stale
# (a dependency, the Traefik or s6-overlay pin, or the web bundle changed and the
# files were not regenerated), or when a component has a license that is not in the
# allowlist (scripts/notices/license.go). It is to the notices what
# scripts/generate.sh plus `git diff --exit-code` is to the generated code.
#
#   scripts/check-notices.sh [-set panel|docker|all]
#
# Needs Go, Node (the web build lists the bundled npm packages) and network access to
# the Go module proxy and the npm registry. To fix a stale file, run
# `go run ./scripts/notices` and commit the result.
set -euo pipefail
cd "$(dirname "$0")/.."

# The npm packages in the bundle are read from a real Vite build, so the exact
# versions from package-lock.json must be installed.
if [ ! -x web/node_modules/.bin/vite ]; then
  (cd web && npm ci --no-audit --no-fund)
fi
exec go run ./scripts/notices -check "$@"
