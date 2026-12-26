#!/bin/sh
# Runs after files are unpacked. nfpm copies this text verbatim into both
# formats, so it reads both argument conventions: deb $1 = configure (and $2 =
# the previous version on upgrade); rpm $1 = number of instances installed
# (1 on first install, 2 on upgrade).
set -e

# The unit's User= must exist before systemd starts it. getent makes this safe
# on every install and upgrade. The home is the data directory but is not
# created: StateDirectory= creates it owned by this user (a package-owned
# directory is removed by dpkg -r and was created root:root).
if ! getent passwd homelab-proxy-manager >/dev/null 2>&1; then
	useradd --system --user-group \
		--home-dir /var/lib/homelab-proxy-manager --no-create-home \
		--shell /usr/sbin/nologin homelab-proxy-manager
fi

if [ -d /run/systemd/system ]; then
	systemctl daemon-reload || true
	first=0
	case "$1" in
	configure) [ -z "$2" ] && first=1 ;;
	1) first=1 ;;
	esac
	if [ "$first" = 1 ]; then
		# Enable, never start: Traefik is not installed yet.
		systemctl enable homelab-proxy-manager.service \
			homelab-proxy-manager-traefik.service \
			homelab-proxy-manager-traefik.path >/dev/null 2>&1 || true
		cat <<'MSG'

homelab-proxy-manager is installed and enabled but not started, because it needs
Traefik v3 and no distribution packages it. Install the upstream binary at
/usr/local/bin/traefik (traefik_v<version>_linux_<arch>.tar.gz from
https://github.com/traefik/traefik/releases), then run:

  systemctl start homelab-proxy-manager homelab-proxy-manager-traefik.path

and open http://<this host>:81 . Steps: /usr/share/doc/homelab-proxy-manager/README.Traefik

MSG
	else
		# Upgrade: run the new binary. try-restart only touches running units.
		systemctl try-restart homelab-proxy-manager.service || true
		systemctl try-restart homelab-proxy-manager-traefik.service || true
		# A running path unit keeps the paths it loaded. Restarting it after the
		# daemon-reload makes it watch the paths of the new unit file.
		systemctl try-restart homelab-proxy-manager-traefik.path || true
	fi
fi
exit 0
