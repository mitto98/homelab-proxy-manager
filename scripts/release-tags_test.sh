#!/usr/bin/env bash
# Tests scripts/release-tags.sh. Run: scripts/release-tags_test.sh
set -euo pipefail
cd "$(dirname "$0")"

fail=0
expect() { # expect <name> <expected output> <args...>
  local name="$1" want="$2"
  shift 2
  local got
  got="$(./release-tags.sh "$@")"
  if [ "$got" != "$want" ]; then
    echo "FAIL $name: got [$(echo "$got" | tr '\n' ' ')] want [$(echo "$want" | tr '\n' ' ')]"
    fail=1
  fi
}
refuse() { # refuse <name> <tag>
  if ./release-tags.sh "$2" >/dev/null 2>&1; then
    echo "FAIL $1: '$2' was accepted"
    fail=1
  fi
}

expect stable $'1.2.3\n1.2\nlatest' v1.2.3
expect zero $'0.1.0\n0.1\nlatest' v0.1.0
expect rc $'1.2.3-rc.1' v1.2.3-rc.1
expect beta $'2.0.0-beta' v2.0.0-beta
expect with-image $'ghcr.io/o/n:1.2.3\nghcr.io/o/n:1.2\nghcr.io/o/n:latest' v1.2.3 ghcr.io/o/n
expect rc-image $'ghcr.io/o/n:1.2.3-rc.1' v1.2.3-rc.1 ghcr.io/o/n
refuse no-v 1.2.3
refuse empty ""
refuse two-parts v1.2
refuse leading-0 v01.2.3
refuse build-meta v1.2.3+build
refuse branch main

[ "$fail" = 0 ] && echo "release-tags: all tests passed"
exit "$fail"
