#!/usr/bin/env bash
# Tests the deb and rpm argument conventions of the maintainer scripts in
# packaging/linux/scripts/ without systemd, a package manager or root (slice 7.4).
# It is the part of the install test that can run anywhere; the real thing is
# packaging/test/install-test.sh.
#
# How: each script runs in a fake root with stub useradd, getent, systemctl and
# userdel commands first on PATH. The stubs write every call to a log; the test
# asserts on the log. The scripts test for "/run/systemd/system", an absolute path,
# so a copy of each script has that one path rewritten into the fake root (the test
# fails if the rewrite did not happen, so it cannot silently test nothing).
#
# The calls dpkg and rpm make, which the cases mirror:
#   install      deb: postinst configure                 rpm: %post 1
#   upgrade      deb: old prerm upgrade, new postinst    rpm: new %post 2, old %preun 1,
#                     configure <old version>                 old %postun 1
#   removal      deb: prerm remove, postrm remove        rpm: %preun 0, %postun 0
#   purge        deb: postrm purge
#
#   packaging/test/maintainer-scripts_test.sh        (no arguments)
# The unquoted $args below is deliberate: it splits "configure 0.9.0-1" into arguments.
# shellcheck disable=SC2086
set -u
cd "$(dirname "$0")/../.." || exit 1

scripts=packaging/linux/scripts
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
fails=0
cases=0

units="homelab-proxy-manager.service homelab-proxy-manager-traefik.service homelab-proxy-manager-traefik.path"

# Stubs. getent succeeds when $FAKE/user exists; useradd creates it.
mkdir -p "$tmp/bin"
cat >"$tmp/bin/getent" <<'EOF'
#!/bin/sh
echo "getent $*" >>"$FAKE/log"
[ "$1" = passwd ] && [ "$2" = homelab-proxy-manager ] && [ -e "$FAKE/user" ]
EOF
cat >"$tmp/bin/useradd" <<'EOF'
#!/bin/sh
echo "useradd $*" >>"$FAKE/log"
[ -e "$FAKE/useradd-fails" ] && exit 9
: >"$FAKE/user"
EOF
cat >"$tmp/bin/systemctl" <<'EOF'
#!/bin/sh
echo "systemctl $*" >>"$FAKE/log"
EOF
cat >"$tmp/bin/userdel" <<'EOF'
#!/bin/sh
echo "userdel $*" >>"$FAKE/log"
EOF
chmod +x "$tmp"/bin/*

# prepare <script name>: a copy of the script that looks at the fake root.
for s in postinstall preremove postremove; do
	sed "s#/run/systemd/system#\$FAKE/run/systemd/system#g" "$scripts/$s.sh" >"$tmp/$s.sh"
	if ! grep -q 'FAKE/run/systemd/system' "$tmp/$s.sh"; then
		echo "FAIL: $s.sh no longer tests /run/systemd/system; update this test" >&2
		exit 1
	fi
	sh -n "$tmp/$s.sh" || { echo "FAIL: $s.sh does not parse" >&2; exit 1; }
done

# run <script> <systemd: yes|no> <user exists: yes|no> <useradd fails: yes|no> args...
# Leaves the status in $status and the log in $log (a file name).
run() {
	local script=$1 systemd=$2 user=$3 uafail=$4
	shift 4
	FAKE=$(mktemp -d "$tmp/case.XXXXXX")
	export FAKE
	: >"$FAKE/log"
	[ "$systemd" = yes ] && mkdir -p "$FAKE/run/systemd/system"
	[ "$user" = yes ] && : >"$FAKE/user"
	[ "$uafail" = yes ] && : >"$FAKE/useradd-fails"
	PATH="$tmp/bin:$PATH" sh "$tmp/$script.sh" "$@" >"$FAKE/out" 2>&1
	status=$?
	log="$FAKE/log"
}

ok() { echo "ok   $1"; }
bad() { echo "FAIL $1" >&2; fails=$((fails + 1)); }

# check <name> <condition result>: the condition is evaluated by the caller.
logged() { grep -qxF -- "$1" "$log"; }
count() { grep -c -- "$1" "$log" || true; }

# --- postinstall -----------------------------------------------------------------
# first install: the user is created, units are enabled (never started), the
# Traefik instructions are printed.
for args in "configure" "1"; do
	cases=$((cases + 1))
	run postinstall yes no no $args
	name="postinstall $args (first install)"
	if [ $status = 0 ] &&
		[ "$(count '^useradd ')" = 1 ] && grep -q '^useradd --system .*homelab-proxy-manager$' "$log" &&
		grep -q -- '--no-create-home' "$log" &&
		logged 'systemctl daemon-reload' &&
		logged "systemctl enable $units" &&
		[ "$(count 'systemctl .*start')" = 0 ] &&
		[ "$(count 'try-restart')" = 0 ] &&
		grep -q 'Install the upstream binary' "$FAKE/out"; then ok "$name"; else bad "$name"; fi
done

# upgrade: the user exists, nothing is enabled again, running units are restarted
# (try-restart does nothing for stopped ones). The path unit is restarted too, after
# the daemon-reload, so that a running one watches the paths of the new unit file.
# line_of <exact log line>: its first line number in the log, empty when absent.
line_of() { grep -nxF -- "$1" "$log" | head -n 1 | cut -d: -f1; }
for args in "configure 0.9.0~rc.1-1" "2"; do
	cases=$((cases + 1))
	run postinstall yes yes no $args
	name="postinstall $args (upgrade)"
	if [ $status = 0 ] &&
		[ "$(count '^useradd ')" = 0 ] &&
		logged 'systemctl daemon-reload' &&
		[ "$(count 'systemctl enable')" = 0 ] &&
		logged 'systemctl try-restart homelab-proxy-manager.service' &&
		logged 'systemctl try-restart homelab-proxy-manager-traefik.service' &&
		logged 'systemctl try-restart homelab-proxy-manager-traefik.path' &&
		[ "$(line_of 'systemctl daemon-reload')" -lt "$(line_of 'systemctl try-restart homelab-proxy-manager-traefik.path')" ] &&
		! grep -q 'Install the upstream binary' "$FAKE/out"; then ok "$name"; else bad "$name"; fi
done

# A user that already exists on a first install (a re-install after remove, which
# keeps the user): no second useradd, still enabled.
cases=$((cases + 1))
run postinstall yes yes no configure
if [ $status = 0 ] && [ "$(count '^useradd ')" = 0 ] && logged "systemctl enable $units"; then
	ok "postinstall configure (re-install, user kept by the earlier removal)"
else bad "postinstall configure (re-install, user kept by the earlier removal)"; fi

# No systemd (a chroot, a container without init): the user is still created,
# systemctl is never called.
for args in "configure" "1" "configure 0.9.0-1" "2"; do
	cases=$((cases + 1))
	run postinstall no no no $args
	name="postinstall $args without systemd"
	if [ $status = 0 ] && [ "$(count '^useradd ')" = 1 ] && [ "$(count '^systemctl')" = 0 ]; then ok "$name"; else bad "$name"; fi
done

# A failing useradd must fail the install, not leave a unit whose User= is missing.
cases=$((cases + 1))
run postinstall yes no yes configure
if [ $status != 0 ] && [ "$(count '^systemctl')" = 0 ]; then ok "postinstall stops when useradd fails"; else bad "postinstall stops when useradd fails (status $status)"; fi

# --- preremove -------------------------------------------------------------------
# Only a real removal stops and disables. deb: remove. rpm: 0 instances left.
for args in "remove" "0"; do
	cases=$((cases + 1))
	run preremove yes yes no $args
	name="preremove $args (removal)"
	if [ $status = 0 ] &&
		logged 'systemctl disable --now homelab-proxy-manager-traefik.path' &&
		logged 'systemctl disable --now homelab-proxy-manager-traefik.service' &&
		logged 'systemctl disable --now homelab-proxy-manager.service'; then ok "$name"; else bad "$name"; fi
done
# Everything else leaves the services alone: deb upgrade, deconfigure (another
# package's removal forces ours off) and failed-upgrade; rpm 1 (upgrade).
for args in "upgrade 0.9.0-1" "deconfigure" "failed-upgrade 0.9.0-1" "1" "2"; do
	cases=$((cases + 1))
	run preremove yes yes no $args
	name="preremove $args (not a removal)"
	if [ $status = 0 ] && [ "$(count '^systemctl')" = 0 ]; then ok "$name"; else bad "$name"; fi
done
cases=$((cases + 1))
run preremove no yes no remove
if [ $status = 0 ] && [ "$(count '^systemctl')" = 0 ]; then ok "preremove remove without systemd"; else bad "preremove remove without systemd"; fi

# --- postremove ------------------------------------------------------------------
# Never deletes the user, whatever the argument; only reloads systemd.
for args in "remove" "purge" "upgrade 0.9.0-1" "abort-install" "0" "1"; do
	cases=$((cases + 1))
	run postremove yes yes no $args
	name="postremove $args"
	if [ $status = 0 ] && logged 'systemctl daemon-reload' && [ "$(count '^userdel')" = 0 ] && [ "$(count '^systemctl')" = 1 ]; then ok "$name"; else bad "$name"; fi
done

echo "maintainer-scripts_test: $((cases - fails)) of $cases cases passed"
[ "$fails" = 0 ]
