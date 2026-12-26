#!/bin/sh
# Static checks of the systemd units in packaging/linux/systemd/, without root,
# systemd or a built package. scripts/check-packages.sh checks the built packages
# and packaging/test/install-test.sh runs the units for real.
#
# A directive counts only as a whole line inside its section: systemd ignores, with
# a warning, a key in the wrong section (StartLimitIntervalSec= in [Service]).
#
#   packaging/test/units_test.sh        (no arguments)
# The single-quoted directives hold a literal $TRAEFIK_BIN.
# shellcheck disable=SC2016
set -u
cd "$(dirname "$0")/../.." || exit 1

dir=packaging/linux/systemd
panel=$dir/homelab-proxy-manager.service
traefik=$dir/homelab-proxy-manager-traefik.service
pathunit=$dir/homelab-proxy-manager-traefik.path
restart=$dir/homelab-proxy-manager-traefik-restart.service
env_file=packaging/linux/homelab-proxy-manager.env
data=/var/lib/homelab-proxy-manager
fails=0
cases=0

ok() { echo "ok   $1"; }
bad() {
	echo "FAIL $1" >&2
	fails=$((fails + 1))
}

# section <file> <name>: the lines of [name].
section() {
	awk -v want="[$2]" '/^\[.*\]$/ { inside = ($0 == want); next } inside' "$1"
}

# has <file> <section> <line>
has() {
	cases=$((cases + 1))
	if section "$1" "$2" | grep -qxF -- "$3"; then
		ok "${1##*/}: [$2] $3"
	else
		bad "${1##*/}: [$2] lacks the line: $3"
	fi
}

# key_count <file> <key> <n>: the key is set n times in the whole file, so that no
# second line adds to or overrides the one checked above.
key_count() {
	cases=$((cases + 1))
	_n=$(grep -c "^$2=" "$1")
	if [ "$_n" = "$3" ]; then
		ok "${1##*/}: $2= appears $3 time(s)"
	else
		bad "${1##*/}: $2= appears $_n time(s), want $3"
	fi
}

for f in "$panel" "$traefik" "$pathunit" "$restart" "$env_file"; do
	[ -f "$f" ] || {
		echo "FAIL $f is missing" >&2
		exit 1
	}
done

# hardening <unit>: what both long-running services had before and must keep.
hardening() {
	has "$1" Service 'User=homelab-proxy-manager'
	has "$1" Service 'Group=homelab-proxy-manager'
	has "$1" Service 'AmbientCapabilities=CAP_NET_BIND_SERVICE'
	has "$1" Service 'CapabilityBoundingSet=CAP_NET_BIND_SERVICE'
	has "$1" Service 'NoNewPrivileges=true'
	has "$1" Service 'PrivateTmp=true'
	has "$1" Service 'ProtectSystem=full'
	has "$1" Service 'ProtectHome=true'
	has "$1" Service 'Restart=on-failure'
	has "$1" Service 'RestartSec=2s'
}

# --- the Traefik unit --------------------------------------------------------------
# run-traefik picks the installed or the downloaded binary and execs it.
has "$traefik" Service "ExecStart=/usr/bin/homelab-proxy-manager run-traefik --configFile=$data/traefik.yml"
key_count "$traefik" ExecStart 1
has "$traefik" Service 'ExecStartPre=/bin/sh -c '\''test -x "$TRAEFIK_BIN" || { echo "homelab-proxy-manager: Traefik not found or not executable at $TRAEFIK_BIN. Install it (see /usr/share/doc/homelab-proxy-manager/README.Traefik) or set TRAEFIK_BIN in /etc/homelab-proxy-manager/homelab-proxy-manager.env" >&2; exit 1; }'\'''
# No start limit: try-restart ignores a failed unit, so a rollback could not start
# Traefik again after a new version crashed in a loop.
has "$traefik" Unit 'StartLimitIntervalSec=0'
key_count "$traefik" StartLimitIntervalSec 1
has "$traefik" Unit "ConditionPathExists=$data/traefik.yml"
has "$traefik" Service "WorkingDirectory=$data"
has "$traefik" Service 'EnvironmentFile=/etc/homelab-proxy-manager/homelab-proxy-manager.env'
has "$traefik" Service "EnvironmentFile=-$data/traefik.env"
hardening "$traefik"
has "$traefik" Install 'WantedBy=multi-user.target'
# run-traefik reads both from the unit's environment.
cases=$((cases + 1))
if grep -qx "HPM_DATA_DIR=$data" "$env_file" && grep -qx 'TRAEFIK_BIN=/usr/local/bin/traefik' "$env_file"; then
	ok "env file: HPM_DATA_DIR and TRAEFIK_BIN for run-traefik"
else
	bad "env file: HPM_DATA_DIR or TRAEFIK_BIN is missing, run-traefik needs both"
fi

# --- the path unit -----------------------------------------------------------------
has "$pathunit" Path "PathChanged=$data/traefik.yml"
has "$pathunit" Path "PathChanged=$data/traefik.env"
# Only files that exist once the Panel has started: while a watched path is missing,
# systemd re-arms all watches on every new file in the data directory and loses the
# rename of traefik.yml. The Panel replaces traefik.yml to switch Traefik's binary.
key_count "$pathunit" PathChanged 2
has "$pathunit" Path 'Unit=homelab-proxy-manager-traefik-restart.service'
has "$pathunit" Install 'WantedBy=multi-user.target'

# --- the restart oneshot -----------------------------------------------------------
has "$restart" Service 'Type=oneshot'
has "$restart" Service 'ExecStart=/usr/bin/systemctl try-restart homelab-proxy-manager-traefik.service'

# --- the Panel unit ----------------------------------------------------------------
# In the unit, not the env file: that file is kept on upgrade.
has "$panel" Service 'Environment=HPM_TRAEFIK_UPDATE=1'
has "$panel" Service 'EnvironmentFile=/etc/homelab-proxy-manager/homelab-proxy-manager.env'
has "$panel" Service 'ExecStart=/usr/bin/homelab-proxy-manager serve'
has "$panel" Service 'StateDirectory=homelab-proxy-manager'
has "$panel" Service 'StateDirectoryMode=0750'
hardening "$panel"
has "$panel" Install 'WantedBy=multi-user.target'

echo "units_test: $((cases - fails)) of $cases checks passed"
[ "$fails" = 0 ]
