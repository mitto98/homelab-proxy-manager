#!/bin/sh
# Keeps the system user and /var/lib/homelab-proxy-manager on every kind of
# removal, purge included: the data (database, secret.key, certificates) is not
# the package's to delete, and deleting the user would orphan its files. Only
# systemd's unit cache is refreshed.
set -e
if [ -d /run/systemd/system ]; then
	systemctl daemon-reload || true
fi
exit 0
