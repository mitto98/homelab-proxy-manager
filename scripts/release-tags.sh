#!/usr/bin/env bash
# Prints the Docker image tags for a release tag, one per line, for use as the
# `tags:` input of docker/build-push-action.
#
#   scripts/release-tags.sh v1.2.3       ->  1.2.3, 1.2 and latest
#   scripts/release-tags.sh v1.2.3-rc.1  ->  1.2.3-rc.1 only
#
# A prerelease must never move the floating tags (X.Y and latest), so they are
# printed only for a tag without a suffix. Anything that is not
# vMAJOR.MINOR.PATCH with an optional prerelease suffix is refused, so a stray
# tag cannot publish an image.
#
# Usage: release-tags.sh <git tag> [<image>]
# With an image name (ghcr.io/owner/name) every line is prefixed with "<image>:".
set -euo pipefail

tag="${1:-}"
image="${2:-}"

re='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z][0-9A-Za-z.-]*)?$'
if ! [[ "$tag" =~ $re ]]; then
  echo "release-tags: '$tag' is not a release tag (vX.Y.Z or vX.Y.Z-suffix)" >&2
  exit 2
fi

version="${tag#v}"
prefix=""
[ -n "$image" ] && prefix="${image}:"

echo "${prefix}${version}"
# BASH_REMATCH[4] is the "-suffix" group; empty for a stable release.
if [ -z "${BASH_REMATCH[4]}" ]; then
  echo "${prefix}${BASH_REMATCH[1]}.${BASH_REMATCH[2]}"
  echo "${prefix}latest"
fi
