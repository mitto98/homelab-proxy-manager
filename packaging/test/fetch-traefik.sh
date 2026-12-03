#!/bin/sh
# Downloads the one pinned Traefik release for this machine's architecture,
# checks its sha256 against the value committed in internal/traefiktest/pin.go
# (the project's trust anchor for Traefik, see the comment there) and leaves the
# binary at <outdir>/traefik. Prints the version on the last line, as
# "TRAEFIK_VERSION=3.7.19", for `>> "$GITHUB_ENV"`. Slice 7.4.
#
#   packaging/test/fetch-traefik.sh <outdir>
#
# Reading the pin from pin.go keeps one version for the Go tests, the Docker image
# and these package tests (the `docker` job already compares the first two).
set -eu

out=${1:?usage: fetch-traefik.sh <outdir>}
root=$(cd "$(dirname "$0")/../.." && pwd)
pin=$root/internal/traefiktest/pin.go

version=$(sed -n 's/^const Version = "\(.*\)"$/\1/p' "$pin")
[ -n "$version" ] || { echo "fetch-traefik: no Version in $pin" >&2; exit 1; }

case $(uname -m) in
x86_64) arch=amd64 ;;
aarch64 | arm64) arch=arm64 ;;
*) echo "fetch-traefik: unsupported architecture $(uname -m)" >&2; exit 1 ;;
esac

want=$(sed -n "s/^[[:space:]]*\"$arch\": \"\\([0-9a-f]\\{64\\}\\)\",\$/\\1/p" "$pin")
[ -n "$want" ] || { echo "fetch-traefik: no sha256 for $arch in $pin" >&2; exit 1; }

mkdir -p "$out"
tarball=$out/traefik_v${version}_linux_$arch.tar.gz
curl -fsSL --retry 3 -o "$tarball" \
	"https://github.com/traefik/traefik/releases/download/v$version/traefik_v${version}_linux_$arch.tar.gz"

got=$(sha256sum "$tarball" | cut -d' ' -f1)
if [ "$got" != "$want" ]; then
	echo "fetch-traefik: sha256 mismatch for $tarball: got $got, pinned $want" >&2
	exit 1
fi

tar -xzf "$tarball" -C "$out" traefik
chmod 0755 "$out/traefik"
rm -f "$tarball"
echo "TRAEFIK_VERSION=$version"
