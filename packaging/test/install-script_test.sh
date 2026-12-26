#!/usr/bin/env bash
# Tests what packaging/linux/install.sh does with Traefik (install, update, leave,
# put back) without a network, systemd, a package manager or root.
#
# How: a copy of the script whose absolute paths are rewritten into a fake root runs
# with stub curl, dpkg, rpm, systemctl, id and sleep commands first on PATH. The stub
# curl makes a "Traefik" (a script that prints its version) for the version in the URL.
#
#   packaging/test/install-script_test.sh        (no arguments)
set -u
cd "$(dirname "$0")/../.." || exit 1

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
fails=0
pinned=$(sed -n 's/^PINNED_TRAEFIK_VERSION=//p' packaging/linux/install.sh)

mkdir -p "$tmp/bin"
cat >"$tmp/bin/id" <<'EOF'
#!/bin/sh
echo 0
EOF
cat >"$tmp/bin/sleep" <<'EOF'
#!/bin/sh
exit 0
EOF
cat >"$tmp/bin/uname" <<'EOF'
#!/bin/sh
echo x86_64
EOF
for c in dpkg rpm; do
	cat >"$tmp/bin/$c" <<EOF
#!/bin/sh
echo "$c \$*" >>"\$FAKE/log"
EOF
done
cat >"$tmp/bin/systemctl" <<'EOF'
#!/bin/sh
echo "systemctl $*" >>"$FAKE/log"
# A crash loop: up at the first look, down at the next.
if [ "$1" = is-active ] && [ -e "$FAKE/traefik-fails" ]; then
	[ -e "$FAKE/looked" ] && exit 3
	: >"$FAKE/looked"
fi
exit 0
EOF
# The pinned checksums are for the real files; the stub accepts only "want" values that
# are not marked wrong, and package checks always pass.
cat >"$tmp/bin/sha256sum" <<'EOF'
#!/bin/sh
! cat "${2:--}" | grep -q '^wrong '
EOF
cat >"$tmp/bin/curl" <<'EOF'
#!/bin/sh
while [ $# -gt 0 ]; do
	case $1 in -o) out=$2; shift ;; http*) url=$1 ;; esac
	shift
done
echo "curl $url" >>"$FAKE/log"
case $url in
*/checksums.txt)
	printf 'x  homelab-proxy-manager_1.0.0-1_amd64.deb\nx  homelab-proxy-manager-1.0.0-1.x86_64.rpm\n' >"$out" ;;
*/traefik_v*)
	v=${url##*/traefik_v}
	d=$(mktemp -d)
	printf '#!/bin/sh\necho "Version:      %s"\n' "${v%%_*}" >"$d/traefik"
	chmod +x "$d/traefik"
	tar -czf "$out" -C "$d" traefik
	rm -r "$d" ;;
*) echo stub >"${out:-/dev/stdout}" ;;
esac
EOF
chmod +x "$tmp"/bin/*

# ${FAKE} is for the copy to expand, when it runs.
# shellcheck disable=SC2016
sed -E 's#(/run/systemd/system|/etc/homelab-proxy-manager|/etc/systemd|/usr/lib/systemd|/usr/local/bin/traefik|/var/lib/homelab-proxy-manager)#${FAKE}\1#g' \
	packaging/linux/install.sh >"$tmp/install.sh"
[ "$(grep -c '{FAKE}' "$tmp/install.sh")" -ge 6 ] || { echo "FAIL: install.sh paths changed; update this test" >&2; exit 1; }

# setup [installed version]: a fake root, with that Traefik at the default path.
setup() {
	FAKE=$(mktemp -d "$tmp/case.XXXXXX")
	export FAKE
	: >"$FAKE/log"
	mkdir -p "$FAKE/run/systemd/system" "$FAKE/usr/local/bin" "$FAKE/usr/lib/systemd/system" \
		"$FAKE/etc/homelab-proxy-manager" "$FAKE/var/lib/homelab-proxy-manager"
	echo 'AmbientCapabilities=CAP_NET_BIND_SERVICE' >"$FAKE/usr/lib/systemd/system/homelab-proxy-manager.service"
	echo x >"$FAKE/var/lib/homelab-proxy-manager/traefik.yml"
	bin=$FAKE/usr/local/bin/traefik
	[ $# = 0 ] || traefik "$bin" "$1"
}
traefik() { mkdir -p "$(dirname "$1")"; printf '#!/bin/sh\necho "Version:      %s"\n' "$2" >"$1"; chmod +x "$1"; }
# run [VAR=value...]: runs the script; status in $status.
run() {
	env -u TRAEFIK_BIN -u TRAEFIK_VERSION -u TRAEFIK_SHA256 HPM_VERSION=1.0.0 HPM_PACKAGE_FORMAT=deb "$@" \
		PATH="$tmp/bin:$PATH" sh "$tmp/install.sh" >"$FAKE/out" 2>&1
	status=$?
}
is() { [ "$("$1" version 2>/dev/null)" = "Version:      $2" ]; }
logged() { grep -qxF -- "$1" "$FAKE/log"; }
restart='systemctl restart homelab-proxy-manager-traefik'
start='systemctl start homelab-proxy-manager-traefik'
# t <name> <command...>: one assertion, or several in a function.
t() {
	local name=$1
	shift
	if "$@"; then echo "ok   $name"; else
		echo "FAIL $name" >&2
		sed 's/^/     /' "$FAKE/out" >&2
		fails=$((fails + 1))
	fi
}
kept() { [ $status = 0 ] && is "$bin" "$1" && [ ! -e "$bin.old" ] && ! grep -q 'traefik_v' "$FAKE/log" && logged "$start" && ! logged "$restart"; }
updated() { [ $status = 0 ] && is "$bin" "$2" && is "$bin.old" "$1" && logged "$restart"; }

setup; run
fresh() { [ $status = 0 ] && is "$bin" "$pinned" && [ ! -e "$bin.old" ] && logged "$start" && ! logged "$restart"; }
t "no Traefik: installs the pinned version" fresh

setup 3.6.2; run
t "an older v3 is updated" updated 3.6.2 "$pinned"

setup 3.7.9; run
t "versions compare as numbers, not as text" updated 3.7.9 "$pinned"

setup "$pinned-rc.1"; run
t "a prerelease of the pinned version is updated" updated "$pinned-rc.1" "$pinned"

setup "$pinned"; run
t "the pinned version is left alone" kept "$pinned"

setup 3.99.0; run
t "a newer v3 is left alone" kept 3.99.0

setup 2.11.0; run
t "a v2 is replaced" updated 2.11.0 "$pinned"

setup 3.99.0; run TRAEFIK_VERSION=3.98.0 TRAEFIK_SHA256=x
t "a version asked for is installed, older too" updated 3.99.0 3.98.0

setup 3.6.2; run TRAEFIK_VERSION=3.99.0
refused() { [ $status != 0 ] && is "$bin" 3.6.2 && grep -q TRAEFIK_SHA256 "$FAKE/out"; }
t "another version without its sha256 is refused" refused

setup 3.6.2; run TRAEFIK_VERSION=3.99.0 TRAEFIK_SHA256=wrong
mismatch() { [ $status != 0 ] && is "$bin" 3.6.2 && ! logged "$restart"; }
t "a wrong checksum changes nothing" mismatch

setup
traefik "$FAKE/opt/traefik" 3.6.2
echo "TRAEFIK_BIN=$FAKE/opt/traefik" >"$FAKE/etc/homelab-proxy-manager/homelab-proxy-manager.env"
run
elsewhere() { [ $status = 0 ] && is "$FAKE/opt/traefik" "$pinned" && [ ! -e "$bin" ]; }
t "TRAEFIK_BIN in the settings file is the binary that is updated" elsewhere

setup 3.6.2; : >"$FAKE/traefik-fails"; run
restored() { [ $status != 0 ] && is "$bin" 3.6.2 && [ "$(grep -cxF "$restart" "$FAKE/log")" = 2 ] && grep -q 'put back' "$FAKE/out"; }
t "a Traefik that does not stay up is put back" restored

setup 3.6.2
mkdir "$FAKE/var/lib/homelab-proxy-manager/traefik-bin"
echo 3.99.0 >"$FAKE/var/lib/homelab-proxy-manager/traefik-bin/active"
run
download() { updated 3.6.2 "$pinned" && grep -q 'downloaded Traefik 3.99.0' "$FAKE/out"; }
t "says that a newer Traefik from the Panel keeps running" download

setup 3.6.2; run HPM_DRY_RUN=1
dry() { [ $status = 0 ] && is "$bin" 3.6.2 && [ ! -e "$bin.old" ] && ! grep -qE '^(systemctl|dpkg)' "$FAKE/log" && grep -q 'dry run) install -m 0755' "$FAKE/out"; }
t "a dry run changes nothing" dry

# The stub's answer names no release, like an error page of the API.
setup 3.6.2; run HPM_VERSION=
unknown() { [ $status != 0 ] && is "$bin" 3.6.2 && ! grep -q '^dpkg' "$FAKE/log" && grep -q 'set HPM_VERSION' "$FAKE/out"; }
t "without a version from GitHub it stops and says what to set" unknown

if [ $fails = 0 ]; then echo "install-script_test: ok"; else echo "install-script_test: $fails failed" >&2; exit 1; fi
