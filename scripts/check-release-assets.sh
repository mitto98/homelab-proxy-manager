#!/usr/bin/env bash
# Checks a PUBLISHED GitHub Release: every file name in its checksums.txt exists as
# an asset with exactly that name, and the downloaded assets pass
# `sha256sum --check`. Slice 7.4.
#
#   scripts/check-release-assets.sh <tag> [owner/repo]     (repo defaults to $GITHUB_REPOSITORY)
#
# Why: GitHub stores a release asset with "." for "~". The package version of a
# prerelease has a "~" (so that the release candidate sorts before the final
# version), and by default GoReleaser put it into the file name too
# (homelab-proxy-manager-0.9.0~rc.1-1.x86_64.rpm) and into checksums.txt; the first
# release, v0.0.1-rc.1, showed the mismatch. .goreleaser.yaml now writes "." in the
# file names. If a name ever differs again, the instructions in
# docs/verifying-releases.md (`sha256sum --check --ignore-missing checksums.txt`)
# would silently skip that file, so this script asks the release itself. It needs the gh CLI and a token that can
# read the repository; it only reads.
#
# Exit 0: all names match and all checksums pass. Exit 1: a name differs (the
# message lists each as "checksums.txt name -> asset with that name changed") or a
# checksum failed.
set -euo pipefail

tag=${1:?usage: check-release-assets.sh <tag> [owner/repo]}
repo=${2:-${GITHUB_REPOSITORY:-}}
[ -n "$repo" ] || { echo "check-release-assets: no repository (pass owner/repo or set GITHUB_REPOSITORY)" >&2; exit 1; }
fail() { echo "check-release-assets: $*" >&2; exit 1; }
command -v gh >/dev/null || fail "gh is required"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# One name per line, exactly as GitHub stores it.
gh api "repos/$repo/releases/tags/$tag" --jq '.assets[].name' >"$tmp/assets.txt" || fail "cannot read the release $tag of $repo"
[ -s "$tmp/assets.txt" ] || fail "release $tag has no assets"
grep -qx 'checksums.txt' "$tmp/assets.txt" || fail "release $tag has no checksums.txt"

gh release download "$tag" --repo "$repo" --dir "$tmp/dl" --pattern 'checksums.txt'
bad=0
while read -r _hash name; do
	# checksums.txt lines are "<sha256>  <name>"; a "*" prefix marks binary mode.
	name=${name#\*}
	[ -n "$name" ] || continue
	if grep -qxF -- "$name" "$tmp/assets.txt"; then continue; fi
	# Look for the asset GitHub probably renamed: same name with "~" turned into
	# another character (the case this script exists for).
	renamed=$(grep -x -- "$(printf '%s' "$name" | sed 's/[~.[\*^$/]/./g')" "$tmp/assets.txt" | head -n 1 || true)
	if [ -n "$renamed" ]; then
		echo "MISSING: checksums.txt lists '$name'; the release has '$renamed' instead" >&2
	else
		echo "MISSING: checksums.txt lists '$name'; the release has no asset of that name" >&2
	fi
	bad=1
done <"$tmp/dl/checksums.txt"
[ "$bad" = 0 ] || fail "asset names differ from checksums.txt: sha256sum --check --ignore-missing would skip those files"

# Everything listed, downloaded under its stored name, must verify.
gh release download "$tag" --repo "$repo" --dir "$tmp/dl" --clobber
(cd "$tmp/dl" && sha256sum --check --strict checksums.txt) || fail "checksum verification failed"
echo "check-release-assets: ok ($(wc -l <"$tmp/dl/checksums.txt") files in checksums.txt, release $tag)"
