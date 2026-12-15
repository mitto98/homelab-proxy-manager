#!/usr/bin/env bash
# Tests scripts/check-docs.sh by breaking a copy of the documentation in ways the
# script must notice (slice 7.6). Each mutation must make the check fail, and the
# untouched copy must pass.
#
#   scripts/check-docs_test.sh
set -euo pipefail
cd "$(dirname "$0")/.."
repo=$PWD

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# fresh <name>: a copy of everything the check reads (not web/, not .git).
fresh() {
	local d=$tmp/$1
	mkdir -p "$d"
	git ls-files -co --exclude-standard -z | grep -zv '^web/' >"$tmp/list"
	xargs -0 tar -cf - <"$tmp/list" | tar -xf - -C "$d"
	echo "$d"
}

failures=0
# expect_fail <description> <dir>
expect_fail() {
	if "$repo/scripts/check-docs.sh" "$2" >/dev/null 2>&1; then
		echo "FAIL  the check accepted: $1" >&2
		failures=$((failures + 1))
	else
		echo "ok    rejected: $1"
	fi
}

d=$(fresh base)
if "$repo/scripts/check-docs.sh" "$d" >/dev/null; then
	echo "ok    the documentation passes"
else
	echo "FAIL  the unmodified documentation does not pass" >&2
	"$repo/scripts/check-docs.sh" "$d" || true
	exit 1
fi

d=$(fresh link)
sed -i 's#(docs/user/hosts.md)#(docs/user/nope.md)#' "$d/README.md"
expect_fail "a link to a missing file" "$d"

d=$(fresh anchor)
sed -i 's#https.md\#wildcards-and-the-dns-challenge#https.md\#no-such-heading#' "$d/docs/user/users-and-settings.md"
expect_fail "a link to a missing heading" "$d"

d=$(fresh traefik)
sed -i 's#TRAEFIK_VERSION=3.7.19#TRAEFIK_VERSION=3.7.18#' "$d/docs/user/install-packages.md"
expect_fail "another Traefik version than the pinned one" "$d"

d=$(fresh hash)
sed -i 's#97534a68#97534a69#' "$d/docs/user/install-packages.md"
expect_fail "a wrong Traefik sha256" "$d"

d=$(fresh envvar)
sed -i 's#`HPM_LISTEN`#`HPM_LISTEN_ADDR`#' "$d/docs/user/install-packages.md"
expect_fail "an environment variable that does not exist" "$d"

d=$(fresh command)
sed -i 's#^  backup \[--force\] FILE#  save [--force] FILE#' "$d/cmd/homelab-proxy-manager/cli.go"
expect_fail "a command the usage text does not list" "$d"

d=$(fresh path)
sed -i 's#/usr/local/bin/traefik#/opt/traefik#' "$d/packaging/linux/homelab-proxy-manager.env"
expect_fail "a default path that differs from the env file" "$d"

d=$(fresh port)
sed -i 's#"443:443"#"8443:443"#' "$d/docs/user/install-docker.md"
expect_fail "a port mapping that differs from the compose example" "$d"

d=$(fresh tilde)
sed -i 's#replace .ConventionalFileName "~" "."#.ConventionalFileName#' "$d/.goreleaser.yaml"
expect_fail "package file names that keep the ~ GitHub renames" "$d"

d=$(fresh rcname)
sed -i 's#X.Y.Z.rc.1-1_amd64.deb#X.Y.Z~rc.1-1_amd64.deb#' "$d/docs/user/install-packages.md"
expect_fail "a prerelease file name with ~ in the guide" "$d"

d=$(fresh noticepath)
sed -i 's#/usr/share/licenses/homelab-proxy-manager/#/usr/share/licences/homelab-proxy-manager/#' "$d/docs/user/install-docker.md"
expect_fail "a notices path in the Docker guide that the Dockerfile does not use" "$d"

d=$(fresh s6notices)
sed -i 's#^s6-overlay 3.2.3.2 ISC#s6-overlay 3.2.3.1 ISC#' "$d/packaging/notices/s6-overlay/components.txt"
expect_fail "an s6-overlay version in the notices manifest that differs from the Dockerfile" "$d"

d=$(fresh notarchive)
sed -i '/^      - THIRD-PARTY-NOTICES$/d' "$d/.goreleaser.yaml"
expect_fail "release archives that no longer list the notices" "$d"

if [ "$failures" -ne 0 ]; then
	echo "check-docs_test: $failures mutation(s) went unnoticed" >&2
	exit 1
fi
echo "check-docs_test: all mutations caught"
