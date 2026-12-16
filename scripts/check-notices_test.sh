#!/usr/bin/env bash
# Tests scripts/check-notices.sh: the committed Panel notices must pass, and a stale,
# an edited and a missing file must each make the check fail. The Go unit tests of
# scripts/notices cover the allowlist; this covers the staleness check end to end.
#
#   scripts/check-notices_test.sh
set -euo pipefail
cd "$(dirname "$0")/.."

[ -x web/node_modules/.bin/vite ] || (cd web && npm ci --no-audit --no-fund)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
failures=0

# check <dir> runs the generator against notice files in <dir> (not the committed ones).
check() { go run ./scripts/notices -check -set panel -out "$1" >/dev/null 2>&1; }
expect_fail() {
  if check "$2"; then
    echo "FAIL  the check accepted: $1" >&2
    failures=$((failures + 1))
  else
    echo "ok    rejected: $1"
  fi
}

mkdir -p "$tmp/base"
cp THIRD-PARTY-NOTICES "$tmp/base/"
if check "$tmp/base"; then
  echo "ok    the committed notices pass"
else
  echo "FAIL  the committed notices do not pass" >&2
  go run ./scripts/notices -check -set panel >&2 || true
  exit 1
fi

mkdir -p "$tmp/edited"
sed '0,/^MIT License/s//MIT Licence/' THIRD-PARTY-NOTICES >"$tmp/edited/THIRD-PARTY-NOTICES"
cmp -s THIRD-PARTY-NOTICES "$tmp/edited/THIRD-PARTY-NOTICES" && { echo "FAIL  test setup: the edit changed nothing" >&2; exit 1; }
expect_fail "a license text that was edited by hand" "$tmp/edited"

mkdir -p "$tmp/dropped"
# A dependency removed from the list, as if go.mod had gained one the file lacks.
grep -v 'github.com/google/uuid' THIRD-PARTY-NOTICES >"$tmp/dropped/THIRD-PARTY-NOTICES"
expect_fail "a dependency missing from the file" "$tmp/dropped"

mkdir -p "$tmp/missing"
expect_fail "a missing file" "$tmp/missing"

[ "$failures" = 0 ] && echo "check-notices_test: ok"
exit "$failures"
