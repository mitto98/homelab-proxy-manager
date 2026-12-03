#!/usr/bin/env bash
# Tests scripts/check-release-assets.sh against a fake `gh` and a fake release
# directory (slice 7.4). The real GitHub behaviour (does a release keep "~" in an
# asset name?) is what the script exists to find out on the first prerelease; this
# test only proves the script reports each outcome correctly:
#   1. every name in checksums.txt is an asset and the hashes match -> passes
#   2. GitHub stored "0.9.0.rc.1" where checksums.txt says "0.9.0~rc.1" -> fails and says so
#   3. names match but a file's content changed -> fails on the checksum
#
#   scripts/check-release-assets_test.sh
set -euo pipefail
cd "$(dirname "$0")/.."
script=$PWD/scripts/check-release-assets.sh

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/bin"

# The fake gh. FAKE_RELEASE is a directory standing for the published release: its
# files are the assets. `gh api ... --jq .assets[].name` lists them; `gh release
# download` copies them (all, or the --pattern one) to --dir.
cat >"$tmp/bin/gh" <<'EOF'
#!/usr/bin/env bash
case $1 in
api)
	ls "$FAKE_RELEASE"
	;;
release)
	dir= pattern=
	while [ $# -gt 0 ]; do
		case $1 in
		--dir) dir=$2; shift ;;
		--pattern) pattern=$2; shift ;;
		esac
		shift
	done
	mkdir -p "$dir"
	if [ -n "$pattern" ]; then cp "$FAKE_RELEASE/$pattern" "$dir/"; else cp "$FAKE_RELEASE"/* "$dir/"; fi
	;;
esac
EOF
chmod +x "$tmp/bin/gh"

fails=0
expect() { # <name> <wanted exit: 0|1> <output must contain> -- uses $FAKE_RELEASE
	local name=$1 want=$2 contains=$3 out status=0
	out=$(PATH="$tmp/bin:$PATH" FAKE_RELEASE=$FAKE_RELEASE "$script" v0.9.0-rc.1 owner/repo 2>&1) || status=$?
	if { [ "$want" = 0 ] && [ "$status" = 0 ]; } || { [ "$want" = 1 ] && [ "$status" != 0 ]; }; then
		if grep -qF -- "$contains" <<<"$out"; then echo "ok   $name"; return; fi
	fi
	echo "FAIL $name (exit $status, wanted $want; output: $out)" >&2
	fails=$((fails + 1))
}

make_release() { # <dir> <asset name for the rpm as GitHub stores it>
	mkdir -p "$1"
	echo "tarball" >"$1/homelab-proxy-manager_0.9.0-rc.1_linux_amd64.tar.gz"
	echo "rpm" >"$1/$2"
	# GoReleaser's names, with "~" (what the checksums.txt line says).
	(cd "$1" && {
		sha256sum homelab-proxy-manager_0.9.0-rc.1_linux_amd64.tar.gz
		echo "$(sha256sum <<<"rpm" | cut -d' ' -f1)  homelab-proxy-manager-0.9.0~rc.1-1.x86_64.rpm"
	} >checksums.txt)
}

FAKE_RELEASE=$tmp/r1
make_release "$FAKE_RELEASE" 'homelab-proxy-manager-0.9.0~rc.1-1.x86_64.rpm'
expect "names and checksums match" 0 "check-release-assets: ok"

FAKE_RELEASE=$tmp/r2
make_release "$FAKE_RELEASE" 'homelab-proxy-manager-0.9.0.rc.1-1.x86_64.rpm'
expect "an asset renamed by GitHub is reported" 1 "the release has 'homelab-proxy-manager-0.9.0.rc.1-1.x86_64.rpm' instead"

FAKE_RELEASE=$tmp/r3
make_release "$FAKE_RELEASE" 'homelab-proxy-manager-0.9.0~rc.1-1.x86_64.rpm'
echo "tampered" >"$FAKE_RELEASE/homelab-proxy-manager_0.9.0-rc.1_linux_amd64.tar.gz"
expect "a changed file fails the checksum" 1 "checksum verification failed"

echo "check-release-assets_test: $([ "$fails" = 0 ] && echo passed || echo "$fails failed")"
[ "$fails" = 0 ]
