#!/bin/sh
# deb: $1 = remove | upgrade | deconfigure ...; rpm: $1 = instances left after
# this operation (0 on final removal, 1 on upgrade). Stop and disable only on a
# real removal, never on an upgrade.
set -e
case "$1" in
remove | 0)
	if [ -d /run/systemd/system ]; then
		systemctl disable --now homelab-proxy-manager-traefik.path >/dev/null 2>&1 || true
		systemctl disable --now homelab-proxy-manager-traefik.service >/dev/null 2>&1 || true
		systemctl disable --now homelab-proxy-manager.service >/dev/null 2>&1 || true
	fi
	;;
esac
exit 0
