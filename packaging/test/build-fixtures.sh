#!/bin/sh
# Builds the two package versions the install test (slice 7.4) upgrades between:
#
#   <outdir>/old   0.9.0-rc.1   the repository's env file, as it is
#   <outdir>/new   0.9.0        the same, plus one more default line
#
# Why two versions: the upgrade test must prove that a local edit of the env
# file survives an upgrade. That proves nothing unless the shipped default also
# changes between the versions: with an unchanged default, dpkg and rpm both keep
# the file trivially. A release candidate as the old version also checks that
# 0.9.0~rc.1 sorts before 0.9.0 in both formats (the "~" nfpm writes in the package
# version; the FILE names have "." instead, see nfpms.file_name_template).
#
# It runs GoReleaser twice with generated copies of .goreleaser.yaml that differ in
# three keys only (dist, snapshot.version_template and the env file's source), so
# the packages are built by the real nfpms block and the real maintainer scripts.
# The repository is not touched.
#
#   packaging/test/build-fixtures.sh <outdir> [extra goreleaser flags]
#
# The first run keeps the `before` hooks (frontend build, changelog.gz); the second
# skips them, because they have already run. goreleaser must be on PATH (CI pins
# v2.20.3 through goreleaser-action).
set -eu

out=${1:?usage: build-fixtures.sh <outdir>}
shift
root=$(cd "$(dirname "$0")/../.." && pwd)
cd "$root"
mkdir -p "$out"
out=$(cd "$out" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

env_src=packaging/linux/homelab-proxy-manager.env
[ -f "$env_src" ] || { echo "build-fixtures: $env_src not found" >&2; exit 1; }

# The "new" default. A line the Panel and Traefik ignore (systemd reads
# NAME=value lines; this name means nothing to them).
cp "$env_src" "$work/env.new"
printf '\n# Added in the test version 0.9.0, to make the shipped default change.\nHPM_PACKAGE_TEST_DEFAULT=new\n' >>"$work/env.new"

# build <name> <version> <env file> <before hooks: run|skip>
build() {
	name=$1 version=$2 envfile=$3 hooks=$4
	shift 4 # what is left are the caller's extra goreleaser flags
	cfg="$work/$name.yaml"
	# Replace only the env file's source path (the line with "src:"); the dst stays.
	sed "s#src: $env_src\$#src: $envfile#" .goreleaser.yaml >"$cfg"
	if [ "$envfile" != "$env_src" ] && ! grep -q "src: $envfile\$" "$cfg"; then
		echo "build-fixtures: the env file's src line was not found in .goreleaser.yaml" >&2
		exit 1
	fi
	cat >>"$cfg" <<EOF

dist: $out/$name
snapshot:
  version_template: "$version"
EOF
	skip=publish,sign
	# BUILD_FIXTURES_SKIP_BEFORE=1: for a local run where web/dist and changelog.gz
	# already exist (the hooks run npm ci).
	if [ "$hooks" = skip ] || [ "${BUILD_FIXTURES_SKIP_BEFORE:-}" = 1 ]; then skip=$skip,before; fi
	# GORELEASER_CURRENT_TAG: the checkout may have no tags (CI clones are shallow
	# unless fetch-depth is 0). The snapshot version comes from the template above.
	GORELEASER_CURRENT_TAG="v$version" goreleaser release \
		--config "$cfg" --snapshot --clean --skip="$skip" "$@"
}

old_version=0.9.0-rc.1
new_version=0.9.0
build old "$old_version" "$env_src" run "$@"
build new "$new_version" "$work/env.new" skip "$@"

# Read by install-test.sh, so the versions are written down once.
printf 'OLD_VERSION=%s\nNEW_VERSION=%s\n' "$old_version" "$new_version" >"$out/versions.env"

echo "build-fixtures: packages written to $out/old and $out/new"
for f in "$out"/old/*.deb "$out"/old/*.rpm "$out"/new/*.deb "$out"/new/*.rpm; do
	echo "  ${f#"$out"/}"
done
