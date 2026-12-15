#!/usr/bin/env bash
# Checks the output of `goreleaser release --snapshot --clean --skip=publish,sign`
# (run from anywhere, after GoReleaser). It proves what the release needs: both
# architectures, a checksums file that matches, a binary with the version stamped
# in, and a work tree the build did not dirty.
set -euo pipefail
cd "$(dirname "$0")/.."

dist=dist
fail() { echo "check-release-dist: $*" >&2; exit 1; }

[ -s "$dist/checksums.txt" ] || fail "$dist/checksums.txt is missing or empty"
for arch in amd64 arm64; do
  ls "$dist"/homelab-proxy-manager_*_linux_"$arch".tar.gz >/dev/null 2>&1 \
    || fail "no linux $arch archive in $dist"
done
# GitHub stores a release asset with "." for "~", so a "~" in a file name makes
# checksums.txt list a name the release does not have (the first release, v0.0.1-rc.1,
# did exactly that with its prerelease packages). .goreleaser.yaml's nfpms
# file_name_template removes it; this keeps it from coming back unnoticed.
tilde=$(find "$dist" -name '*~*' -print)
[ -z "$tilde" ] || fail "file names in $dist contain \"~\" (GitHub would rename the assets):
$tilde"
# checksums.txt must name exactly the files that are there: --check alone only
# looks at the names it lists and would not notice a file that is missing from it.
want=$(cd "$dist" && find . -maxdepth 1 -type f \( -name '*.tar.gz' -o -name '*.deb' -o -name '*.rpm' \) -printf '%f\n' | sort)
have=$(awk '{ sub(/^\*/, "", $2); print $2 }' "$dist/checksums.txt" | sort)
[ "$want" = "$have" ] || fail "checksums.txt does not list exactly the archives and packages in $dist
listed:
$have
present:
$want"
(cd "$dist" && sha256sum --check --strict checksums.txt) || fail "checksums.txt does not match the archives"

# Unpack the archive for this machine's architecture and run it.
case "$(uname -m)" in
  x86_64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) fail "unsupported host architecture $(uname -m)" ;;
esac
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
tar -xzf "$(ls "$dist"/homelab-proxy-manager_*_linux_"$arch".tar.gz | head -n1)" -C "$tmp"
# The archive carries the license and the third-party notices next to the binary.
for f in LICENSE THIRD-PARTY-NOTICES; do
  [ -f "$tmp/$f" ] || fail "the archive lacks $f"
  cmp -s "$f" "$tmp/$f" || fail "$f in the archive differs from the one in the repository"
done
out="$("$tmp/homelab-proxy-manager" version)"
echo "$out"
# A snapshot version looks like 1.2.4-SNAPSHOT-abc1234; "dev" means the ldflag was lost.
case "$out" in
  "homelab-proxy-manager dev"*) fail "version was not stamped (still \"dev\")" ;;
  "homelab-proxy-manager "[0-9]*) ;;
  *) fail "unexpected version output" ;;
esac

# The frontend build writes web/dist only because everything but placeholder.txt
# is ignored. A dirty tree here means a .gitignore rule broke.
#
# A tracked file stays tracked even when a later .gitignore rule matches it, so
# the status check alone would not notice a rule that defeats the "!placeholder"
# line; ask git directly: the placeholder must not be ignored, build output must be.
if git check-ignore -q --no-index web/dist/placeholder.txt; then fail "a .gitignore rule ignores web/dist/placeholder.txt"; fi
git check-ignore -q web/dist/index.html || fail "web/dist/index.html is not ignored, build output would be committed"
[ -z "$(git status --porcelain)" ] || { git status --short >&2; fail "the build left the work tree dirty"; }
[ -f web/dist/placeholder.txt ] || fail "web/dist/placeholder.txt is gone"
echo "check-release-dist: ok"
