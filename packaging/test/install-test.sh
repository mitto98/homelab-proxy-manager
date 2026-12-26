#!/bin/sh
# Install, run, upgrade and remove the Linux package on a system with systemd as
# PID 1 (slice 7.4). It runs INSIDE a container (or VM) as root; the host side is
# packaging/test/run-in-container.sh. Plain POSIX sh, because Debian's /bin/sh is dash.
#
#   install-test.sh <deb|rpm> <fixtures dir> <traefik binary>
#
#   fixtures dir    what packaging/test/build-fixtures.sh wrote: old/, new/, versions.env
#   traefik binary  the real, hash-checked Traefik (TRAEFIK_VERSION must name its version)
#
# What it checks, in order (each step prints "ok   <what>"; the first failure prints
# the unit logs and exits):
#   1 install the old version: user, files, units enabled, nothing started, no
#     /var/lib/homelab-proxy-manager from the package
#   2 start the Panel as documented: runs as the service user, StateDirectory= made
#     the data directory, the Panel wrote traefik.yml, /api/status answers
#   3 Traefik missing: the unit fails with the message that says how to install it
#   4 real Traefik at /usr/local/bin/traefik: starts from the Panel's own traefik.yml,
#     answers on its API, binds 80 and 443 as the service user (CAP_NET_BIND_SERVICE)
#   5 the path unit restarts Traefik on an in-place write and on an atomic mv, but
#     not for an unrelated file and not when Traefik was stopped
#   5b a newer Traefik in traefik-bin/ (a shell script standing in for a download):
#     naming it in `active` and replacing traefik.yml, as the Panel does, restarts
#     Traefik into it; emptying `active` the same way returns to the installed
#     binary, which is never written
#   6 upgrade to the new version with a locally edited env file: the edit stays, the
#     new default arrives as .dpkg-dist / .rpmnew, running units restart
#   7 removal: units stopped and gone, env file (or its .rpmsave), data and user stay;
#     deb purge removes /etc; reinstall onto the kept data works
#
# Lines starting "FINDING " are facts the matrix was written to settle; the job
# collects them into its summary.
# SC2012: the file names are ours (ASCII, no spaces); ls with a glob is the shortest way.
# shellcheck disable=SC2012
set -eu

fmt=${1:?usage: install-test.sh <deb|rpm> <fixtures dir> <traefik binary>}
fixtures=${2:?fixtures dir}
traefik_src=${3:?traefik binary}
: "${TRAEFIK_VERSION:?TRAEFIK_VERSION must be set (the version of the Traefik binary)}"

unit_panel=homelab-proxy-manager.service
unit_traefik=homelab-proxy-manager-traefik.service
unit_path=homelab-proxy-manager-traefik.path
unit_restart=homelab-proxy-manager-traefik-restart.service
svc_user=homelab-proxy-manager
data=/var/lib/homelab-proxy-manager
envfile=/etc/homelab-proxy-manager/homelab-proxy-manager.env

# --- helpers ---------------------------------------------------------------------

say() { echo "$*"; }
ok() { echo "ok   $*"; }
finding() { echo "FINDING $*"; }

fail() {
	echo "FAIL $*" >&2
	echo "--- systemctl status of the units" >&2
	systemctl --no-pager --full status "$unit_panel" "$unit_traefik" "$unit_path" "$unit_restart" >&2 || true
	if command -v journalctl >/dev/null 2>&1; then
		echo "--- journal" >&2
		journalctl --no-pager -o short-precise -n 80 >&2 || true
	fi
	exit 1
}

# check <description> <command...>: the command's status decides.
check() {
	_desc=$1
	shift
	if "$@" >/dev/null 2>&1; then ok "$_desc"; else fail "$_desc (command: $*)"; fi
}

# check_not <description> <command...>: passes when the command fails.
check_not() {
	_desc=$1
	shift
	if "$@" >/dev/null 2>&1; then fail "$_desc (command succeeded: $*)"; else ok "$_desc"; fi
}

# wait_for <seconds> <description> <command...>: polls once a second.
wait_for() {
	_n=$1 _desc=$2
	shift 2
	_i=0
	while [ "$_i" -lt "$_n" ]; do
		if "$@" >/dev/null 2>&1; then
			ok "$_desc"
			return 0
		fi
		_i=$((_i + 1))
		sleep 1
	done
	fail "$_desc (not true after ${_n}s: $*)"
}

main_pid() { systemctl show -p MainPID --value "$1"; }
is_active() { [ "$(systemctl is-active "$1" 2>/dev/null || true)" = active ]; }
owner_of_pid() { stat -c %U "/proc/$1"; }

# listening <port>: something listens on the TCP port (IPv4 or IPv6). /proc/net/tcp
# needs no extra tool; state 0A is LISTEN, the port is the hex after the colon.
listening() {
	_hex=$(printf '%04X' "$1")
	for _f in /proc/net/tcp /proc/net/tcp6; do
		[ -r "$_f" ] || continue
		while read -r _sl _local _remote _state _rest; do
			case $_local in
			*:"$_hex") [ "$_state" = 0A ] && return 0 ;;
			esac
		done <"$_f"
	done
	return 1
}

# running_exe <path>: some process runs this executable (also after its file was
# deleted). Needs no ps or pgrep, which minimal images lack.
running_exe() {
	for _e in /proc/[0-9]*/exe; do
		_t=$(readlink "$_e" 2>/dev/null || true)
		[ "${_t% (deleted)}" = "$1" ] && return 0
	done
	return 1
}

http_code() { curl -s -o /dev/null -m 5 -w '%{http_code}' "$1" 2>/dev/null || true; }
panel_up() { [ "$(http_code http://127.0.0.1:81/api/status)" = 200 ]; }

# cmdline_is <unit> <argv joined by spaces>: the arguments of the unit's main process.
cmdline_is() {
	_pid=$(main_pid "$1")
	[ "$_pid" != 0 ] && [ "$(tr '\0' ' ' <"/proc/$_pid/cmdline")" = "$2 " ]
}

# traefik_api_port: the loopback port of Traefik's API, as the Panel wrote it.
traefik_api_port() {
	sed -n 's/^ *address: 127\.0\.0\.1:\([0-9][0-9]*\)$/\1/p' "$data/traefik.yml" | head -n 1
}
traefik_up() {
	_p=$(traefik_api_port)
	[ -n "$_p" ] && curl -s -m 5 "http://127.0.0.1:$_p/api/version" | grep -q "\"Version\": *\"$TRAEFIK_VERSION\""
}

# pid_changed_from <unit> <old pid>: the unit has a new main process.
pid_changed_from() { [ "$(main_pid "$1")" != "$2" ] && [ "$(main_pid "$1")" != 0 ]; }
# await_restart <description> <old pid>: Traefik got a new main process and is up.
await_restart() {
	wait_for 30 "$1: Traefik has a new main process" pid_changed_from "$unit_traefik" "$2"
	wait_for 30 "$1: Traefik is active and its API answers" traefik_up
}

install_packages_for_test() {
	# curl (to talk to the Panel and Traefik) and, on rpm systems, runuser from
	# util-linux (the Fedora image does not ship it); nothing else: the packages
	# under test declare no dependencies, so this is all that is added to the image.
	if [ "$fmt" = deb ]; then
		# Minimal Ubuntu images carry a dpkg "path-exclude" for /usr/share/doc, which
		# would silently drop README.Traefik and the copyright file from the install.
		# A real server does not have it, so remove it for the test.
		rm -f /etc/dpkg/dpkg.cfg.d/excludes
		command -v curl >/dev/null 2>&1 && return 0
		apt-get update -qq && apt-get install -y -qq --no-install-recommends curl ca-certificates
		return
	fi
	need=
	command -v curl >/dev/null 2>&1 || need="$need curl"
	command -v runuser >/dev/null 2>&1 || need="$need util-linux"
	[ -n "$need" ] || return 0
	if command -v dnf >/dev/null 2>&1; then
		# shellcheck disable=SC2086 # $need is a list of package names
		dnf -y -q install $need
	else
		# shellcheck disable=SC2086
		microdnf -y install $need
	fi
}

# --- package commands ------------------------------------------------------------

arch=$(uname -m)
if [ "$fmt" = deb ]; then
	case $arch in x86_64) parch=amd64 ;; aarch64) parch=arm64 ;; *) fail "unsupported architecture $arch" ;; esac
	pkg_file() { ls "$fixtures/$1"/homelab-proxy-manager_*_"$parch".deb | head -n 1; }
	pkg_version() { dpkg-deb -f "$1" Version; }
	installed_version() { dpkg-query -W -f '${Version}' homelab-proxy-manager; }
	pkg_installed() { [ "$(dpkg-query -W -f '${db:Status-Status}' homelab-proxy-manager 2>/dev/null || true)" = installed ]; }
	pkg_install() { dpkg -i "$1"; }
	# --force-confold: a non-interactive upgrade of a modified conffile whose default
	# also changed otherwise stops with "end of file on stdin at conffile prompt".
	pkg_upgrade() { dpkg --force-confold -i "$1"; }
	pkg_remove() { dpkg -r homelab-proxy-manager; }
	dist_suffix=.dpkg-dist
else
	case $arch in x86_64 | aarch64) parch=$arch ;; *) fail "unsupported architecture $arch" ;; esac
	pkg_file() { ls "$fixtures/$1"/homelab-proxy-manager-*."$parch".rpm | head -n 1; }
	pkg_version() { rpm -qp --qf '%{VERSION}-%{RELEASE}' "$1"; }
	installed_version() { rpm -q --qf '%{VERSION}-%{RELEASE}' homelab-proxy-manager; }
	pkg_installed() { rpm -q homelab-proxy-manager; }
	# The fixtures are unsigned (release signing covers checksums.txt, not the rpm
	# header), and a current rpm (Fedora 45) refuses unsigned packages by default.
	pkg_install() { rpm -i --nosignature --define '_pkgverify_level none' "$1"; }
	pkg_upgrade() { rpm -U --nosignature --define '_pkgverify_level none' "$1"; }
	pkg_remove() { rpm -e homelab-proxy-manager; }
	dist_suffix=.rpmnew
fi

# shellcheck disable=SC1091
. "$fixtures/versions.env"
old_pkg=$(pkg_file old)
new_pkg=$(pkg_file new)
[ -f "$old_pkg" ] && [ -f "$new_pkg" ] || fail "no $fmt packages for $parch in $fixtures"

# --- 0 the system ----------------------------------------------------------------

say "== 0 the system under test"
grep -E '^(PRETTY_NAME|VERSION_ID)=' /etc/os-release || true
say "arch $arch, kernel $(uname -r)"
systemctl --version | head -n 1
state=$(systemctl is-system-running 2>/dev/null || true)
case $state in
running | degraded) ok "systemd is PID 1 and $state" ;;
*) fail "systemd state is '$state'" ;;
esac
[ "$(cat /proc/1/comm)" = systemd ] || fail "PID 1 is $(cat /proc/1/comm), not systemd"
systemctl --no-pager --failed 2>/dev/null | head -n 12 || true
# SELinux: on GitHub's Ubuntu runners the kernel has no SELinux, so a Fedora or
# RHEL userland in a container runs unconfined. Record it, so nobody reads a green
# run as an SELinux result.
if [ -d /sys/fs/selinux ] && [ -e /sys/fs/selinux/enforce ]; then
	finding "selinux: enforce=$(cat /sys/fs/selinux/enforce) (policy active on this kernel)"
else
	finding "selinux: not enabled on this kernel; StateDirectory= and /usr/local/bin/traefik were NOT tested under confinement"
fi
check "nothing of the package exists yet" test ! -e "$data" -a ! -e /etc/homelab-proxy-manager
check_not "the service user does not exist yet" getent passwd "$svc_user"
install_packages_for_test
command -v runuser >/dev/null || fail "runuser (util-linux) is needed by this test"

# --- 1 install the old version ---------------------------------------------------

say "== 1 install $OLD_VERSION ($(basename "$old_pkg"))"
pkg_install "$old_pkg"
check "the installed version is $(pkg_version "$old_pkg")" test "$(installed_version)" = "$(pkg_version "$old_pkg")"
check "the service user exists" getent passwd "$svc_user"
entry=$(getent passwd "$svc_user")
uid=$(echo "$entry" | cut -d: -f3)
[ "$uid" -lt 1000 ] || fail "uid $uid is not a system uid"
ok "the user is a system user (uid $uid)"
case $entry in *:/var/lib/homelab-proxy-manager:*nologin) ok "home is the data directory and the shell is nologin" ;; *) fail "unexpected passwd entry: $entry" ;; esac
finding "user entry: $entry"
check "the binary runs and reports $OLD_VERSION" sh -c "/usr/bin/homelab-proxy-manager version | head -n 1 | grep -qF '$OLD_VERSION'"
for u in "$unit_panel" "$unit_traefik" "$unit_path" "$unit_restart"; do
	check "$u is installed" test -f "/usr/lib/systemd/system/$u"
done
check "the env file is installed" test -f "$envfile"
check "the Traefik instructions are installed" test -f /usr/share/doc/homelab-proxy-manager/README.Traefik
check "the package did not create $data" test ! -e "$data"
for u in "$unit_panel" "$unit_traefik" "$unit_path"; do
	check "$u is enabled" systemctl is-enabled --quiet "$u"
done
check_not "the Panel is not started by the installation" is_active "$unit_panel"
check_not "the path unit is not started by the installation" is_active "$unit_path"
# Informational: systemd's own opinion of the units on this systemd version.
if command -v systemd-analyze >/dev/null 2>&1; then
	say "systemd-analyze verify (informational):"
	systemd-analyze verify "/usr/lib/systemd/system/$unit_panel" "/usr/lib/systemd/system/$unit_traefik" \
		"/usr/lib/systemd/system/$unit_path" "/usr/lib/systemd/system/$unit_restart" 2>&1 | sed 's/^/  /' || true
fi

# --- 2 start the Panel as the instructions say -----------------------------------

say "== 2 start the Panel and the path unit"
systemctl start "$unit_panel" "$unit_path"
wait_for 30 "the Panel is active" is_active "$unit_panel"
wait_for 30 "/api/status answers 200 on port 81" panel_up
panel_pid=$(main_pid "$unit_panel")
check "the Panel runs as $svc_user" test "$(owner_of_pid "$panel_pid")" = "$svc_user"
check "the Panel may update Traefik (HPM_TRAEFIK_UPDATE=1 from the unit)" sh -c "tr '\\0' '\\n' </proc/$panel_pid/environ | grep -qx HPM_TRAEFIK_UPDATE=1"
check "StateDirectory= made $data owned by $svc_user, mode 0750" test "$(stat -c '%U:%G %a' "$data")" = "$svc_user:$svc_user 750"
wait_for 10 "the Panel wrote traefik.yml" test -s "$data/traefik.yml"
check "traefik.yml belongs to $svc_user" test "$(stat -c %U "$data/traefik.yml")" = "$svc_user"
check "the path unit is active" is_active "$unit_path"
secret_hash=$(sha256sum "$data/secret.key" | cut -d' ' -f1)
# The Panel writing traefik.yml fired the path unit, whose oneshot did try-restart
# on a stopped Traefik: nothing may have started.
sleep 3
check_not "Traefik is still stopped (try-restart does not start it)" is_active "$unit_traefik"

# --- 3 Traefik missing -----------------------------------------------------------

say "== 3 Traefik not installed"
check "no Traefik at /usr/local/bin/traefik yet" test ! -e /usr/local/bin/traefik
if systemctl start "$unit_traefik" >/dev/null 2>&1; then fail "the Traefik unit started without a Traefik binary"; fi
ok "the Traefik unit refuses to start"
systemctl stop "$unit_traefik" 2>/dev/null || true
if command -v journalctl >/dev/null 2>&1; then
	_msg=
	_i=0
	while [ "$_i" -lt 10 ]; do
		if journalctl --no-pager -o cat -u "$unit_traefik" 2>/dev/null | grep -q 'Traefik not found or not executable'; then
			_msg=yes
			break
		fi
		_i=$((_i + 1))
		sleep 1
	done
	[ -n "$_msg" ] || fail "the journal lacks the 'Traefik not found or not executable' message"
	ok "the journal says how to install Traefik"
else
	finding "journalctl is missing in this image; the ExecStartPre message was not checked"
fi
systemctl reset-failed "$unit_traefik" 2>/dev/null || true

# --- 4 real Traefik --------------------------------------------------------------

say "== 4 real Traefik $TRAEFIK_VERSION"
install -m 0755 "$traefik_src" /usr/local/bin/traefik
check "the Traefik binary is the pinned version" sh -c "/usr/local/bin/traefik version | grep -q 'Version: *$TRAEFIK_VERSION'"
systemctl start "$unit_traefik"
wait_for 30 "Traefik is active" is_active "$unit_traefik"
wait_for 30 "Traefik's API reports $TRAEFIK_VERSION (config generated by the Panel)" traefik_up
tpid=$(main_pid "$unit_traefik")
check "Traefik runs as $svc_user" test "$(owner_of_pid "$tpid")" = "$svc_user"
check "Traefik's exec'd process is the unit's main process" sh -c "tr '\\0' ' ' </proc/$tpid/cmdline | grep -q 'traefik --configFile=$data/traefik.yml'"
check "CapAmb is only CAP_NET_BIND_SERVICE (0x400)" grep -q '^CapAmb:[[:space:]]*0000000000000400$' "/proc/$tpid/status"
check "CapEff is only CAP_NET_BIND_SERVICE (0x400)" grep -q '^CapEff:[[:space:]]*0000000000000400$' "/proc/$tpid/status"
wait_for 20 "Traefik listens on port 80 as a non-root user" listening 80
wait_for 20 "Traefik listens on port 443" listening 443

# --- 5 restart on change ---------------------------------------------------------

say "== 5 the path unit restarts Traefik"
old_pid=$(main_pid "$unit_traefik")
runuser -u "$svc_user" -- sh -c "echo '# in-place edit' >> $data/traefik.yml"
await_restart "in-place write of traefik.yml" "$old_pid"

old_pid=$(main_pid "$unit_traefik")
# What the Panel itself does: write a temporary file next to it, then rename.
runuser -u "$svc_user" -- sh -c "cp $data/traefik.yml $data/traefik.yml.tmp && echo '# atomic edit' >> $data/traefik.yml.tmp && mv $data/traefik.yml.tmp $data/traefik.yml"
await_restart "atomic mv over traefik.yml" "$old_pid"

old_pid=$(main_pid "$unit_traefik")
runuser -u "$svc_user" -- sh -c "echo 'HPM_TEST_ENV=1' > $data/traefik.env.tmp && chmod 0600 $data/traefik.env.tmp && mv $data/traefik.env.tmp $data/traefik.env"
await_restart "atomic mv over traefik.env (where the DNS credentials go)" "$old_pid"

old_pid=$(main_pid "$unit_traefik")
runuser -u "$svc_user" -- sh -c "echo unrelated > $data/unrelated.txt"
sleep 4
check "an unrelated file does not restart Traefik" test "$(main_pid "$unit_traefik")" = "$old_pid"
check "the restart oneshot is not left failed" test "$(systemctl is-failed "$unit_restart" 2>/dev/null || true)" != failed

systemctl stop "$unit_traefik"
runuser -u "$svc_user" -- sh -c "echo '# edit while stopped' >> $data/traefik.yml"
sleep 4
check_not "a change does not start a Traefik that was stopped" is_active "$unit_traefik"
systemctl start "$unit_traefik"
wait_for 30 "Traefik is back after a manual start" traefik_up

# --- 5b a downloaded Traefik -----------------------------------------------------

# There is only one real Traefik here, so the "newer release" is a shell script:
# `version` prints a higher version, anything else stays running as the main process.
# The kernel runs a script as its interpreter, so /proc/<pid>/exe is the shell, not
# the script: the command line (/bin/sh <script> <args>) says which file the unit
# started. It has no API, so traefik_up is false while it runs.
fake_version=3.999.0
fake_bin=$data/traefik-bin/$fake_version/traefik
say "== 5b a downloaded Traefik ($fake_version, a stand-in script)"
check "the Traefik unit has no start limit" test "$(systemctl show -p StartLimitIntervalUSec --value "$unit_traefik")" = 0
installed_hash=$(sha256sum /usr/local/bin/traefik | cut -d' ' -f1)
old_pid=$(main_pid "$unit_traefik")
runuser -u "$svc_user" -- sh -c "mkdir -p ${fake_bin%/*} && cat >$fake_bin && chmod 0755 $fake_bin" <<EOF
#!/bin/sh
if [ "\$1" = version ]; then
	echo 'Version:      $fake_version'
	exit 0
fi
while :; do sleep 1; done
EOF
check "the stand-in reports $fake_version" sh -c "$fake_bin version | grep -qx 'Version: *$fake_version'"
sleep 4
check "a download that is not active does not restart Traefik" test "$(main_pid "$unit_traefik")" = "$old_pid"

# switch_to <version>: what the Panel does. Write active, then replace traefik.yml with
# the same content, which is what the path unit sees.
switch_to() {
	runuser -u "$svc_user" -- sh -c "printf '%s' '$1' >$data/traefik-bin/active.tmp && mv $data/traefik-bin/active.tmp $data/traefik-bin/active &&
		cp $data/traefik.yml $data/traefik.yml.tmp && mv $data/traefik.yml.tmp $data/traefik.yml"
}
switch_to "$fake_version"
wait_for 30 "switching: Traefik has a new main process" pid_changed_from "$unit_traefik" "$old_pid"
wait_for 30 "the unit runs $fake_bin with the unit's arguments" cmdline_is "$unit_traefik" "/bin/sh $fake_bin --configFile=$data/traefik.yml"
check "the downloaded Traefik runs as $svc_user" test "$(owner_of_pid "$(main_pid "$unit_traefik")")" = "$svc_user"

old_pid=$(main_pid "$unit_traefik")
switch_to ""
await_restart "switching back" "$old_pid"
check "the installed Traefik runs again" test "$(readlink "/proc/$(main_pid "$unit_traefik")/exe")" = /usr/local/bin/traefik
check "the installed Traefik was not written" test "$(sha256sum /usr/local/bin/traefik | cut -d' ' -f1)" = "$installed_hash"
check "the path unit is still active" is_active "$unit_path"
# Only the download is removed. The empty `active` stays, as after a revert.
rm -rf "${fake_bin%/*}"

# --- 6 upgrade -------------------------------------------------------------------

say "== 6 upgrade to $NEW_VERSION with a locally edited env file"
# The two packages must differ in the env file, or both formats keep it trivially.
check "the old package does not ship the new default" sh -c "! grep -q HPM_PACKAGE_TEST_DEFAULT $envfile"
echo 'HPM_PACKAGE_TEST_LOCAL=kept' >>"$envfile"
panel_pid=$(main_pid "$unit_panel")
old_pid=$(main_pid "$unit_traefik")
pkg_upgrade "$new_pkg"
check "the installed version is $(pkg_version "$new_pkg")" test "$(installed_version)" = "$(pkg_version "$new_pkg")"
check "the binary reports $NEW_VERSION" sh -c "/usr/bin/homelab-proxy-manager version | head -n 1 | grep -qF '$NEW_VERSION'"
check "the local edit of the env file is kept" grep -q '^HPM_PACKAGE_TEST_LOCAL=kept$' "$envfile"
check "the new default did not overwrite the file" sh -c "! grep -q HPM_PACKAGE_TEST_DEFAULT $envfile"
check "the new default is offered as $(basename "$envfile")$dist_suffix" grep -q '^HPM_PACKAGE_TEST_DEFAULT=new$' "$envfile$dist_suffix"
finding "env file on upgrade: local edit kept, new default beside it as *$dist_suffix"
wait_for 30 "the Panel was restarted by the upgrade" pid_changed_from "$unit_panel" "$panel_pid"
wait_for 30 "the Panel answers again" panel_up
wait_for 30 "Traefik was restarted by the upgrade" pid_changed_from "$unit_traefik" "$old_pid"
wait_for 30 "Traefik answers again" traefik_up
for u in "$unit_panel" "$unit_traefik" "$unit_path"; do
	check "$u is still enabled" systemctl is-enabled --quiet "$u"
done
check "the path unit is still active" is_active "$unit_path"
check "the service user is unchanged" test "$(getent passwd "$svc_user" | cut -d: -f3)" = "$uid"
check "secret.key is untouched" test "$(sha256sum "$data/secret.key" | cut -d' ' -f1)" = "$secret_hash"
check "panel.db is still there" test -s "$data/panel.db"
check "the data directory is still owned by $svc_user" test "$(stat -c %U "$data")" = "$svc_user"

# --- 7 removal -------------------------------------------------------------------

say "== 7 removal"
pkg_remove
check_not "the package is gone from the package database" pkg_installed
for u in "$unit_panel" "$unit_traefik" "$unit_path"; do
	check_not "$u is stopped" is_active "$u"
done
check_not "no Panel process is left" running_exe /usr/bin/homelab-proxy-manager
check_not "no Traefik process is left" running_exe /usr/local/bin/traefik
for u in "$unit_panel" "$unit_traefik" "$unit_path" "$unit_restart"; do
	check "$u is removed" test ! -e "/usr/lib/systemd/system/$u"
	check_not "$u is no longer enabled" systemctl is-enabled --quiet "$u"
done
check "the binary is removed" test ! -e /usr/bin/homelab-proxy-manager
check "$data stays" test -d "$data"
check "the database and the secret key stay" sh -c "test -s $data/panel.db && test \"\$(sha256sum $data/secret.key | cut -d' ' -f1)\" = $secret_hash"
check "traefik.yml and traefik.env stay" test -s "$data/traefik.yml" -a -s "$data/traefik.env"
check "the service user stays" getent passwd "$svc_user"
check "the Traefik the administrator installed stays" test -x /usr/local/bin/traefik
if [ "$fmt" = deb ]; then
	check "the env file stays after dpkg -r (a conffile)" grep -q '^HPM_PACKAGE_TEST_LOCAL=kept$' "$envfile"
else
	# rpm moves a modified %config file aside on erase. Which name it gets is what
	# this settles; the data must be kept under one of them.
	if [ -f "$envfile" ]; then
		finding "rpm -e of a modified %config(noreplace) env file: kept in place"
	elif [ -f "$envfile.rpmsave" ]; then
		finding "rpm -e of a modified %config(noreplace) env file: moved to $(basename "$envfile").rpmsave"
	else
		fail "rpm -e removed the locally edited env file without keeping a copy"
	fi
	check "the local edit survives rpm -e (as the file or its .rpmsave)" sh -c "grep -q '^HPM_PACKAGE_TEST_LOCAL=kept\$' $envfile $envfile.rpmsave 2>/dev/null"
fi

if [ "$fmt" = deb ]; then
	say "-- dpkg -P (purge)"
	dpkg -P homelab-proxy-manager
	check "purge removes the env file" test ! -e "$envfile"
	if [ -e /etc/homelab-proxy-manager ]; then
		finding "dpkg -P left /etc/homelab-proxy-manager: $(ls -A /etc/homelab-proxy-manager | tr '\n' ' ')"
	else
		finding "dpkg -P removed /etc/homelab-proxy-manager completely"
	fi
	check "purge keeps $data" test -s "$data/panel.db"
	check "purge keeps the service user" getent passwd "$svc_user"
fi

# --- 7b reinstall onto the kept data ---------------------------------------------

say "== 7b reinstall onto the kept data and user"
pkg_install "$new_pkg"
check "the installed version is $(pkg_version "$new_pkg") again" test "$(installed_version)" = "$(pkg_version "$new_pkg")"
check "the service user is the same" test "$(getent passwd "$svc_user" | cut -d: -f3)" = "$uid"
systemctl start "$unit_panel" "$unit_path"
wait_for 30 "the Panel starts on the kept data" panel_up
check "secret.key is the same one" test "$(sha256sum "$data/secret.key" | cut -d' ' -f1)" = "$secret_hash"
check "the data directory is owned by $svc_user" test "$(stat -c '%U:%G %a' "$data")" = "$svc_user:$svc_user 750"

say "install-test ($fmt, $arch, $(grep '^PRETTY_NAME=' /etc/os-release | cut -d= -f2- | tr -d '"')): all steps passed"
