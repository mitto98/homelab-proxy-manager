#!/bin/sh
# Installs or updates homelab-proxy-manager and Traefik on a Debian, Ubuntu, Fedora, AlmaLinux or
# Rocky Linux host or container with systemd (for example a Proxmox LXC container).
# One command, as root (it installs the newest release; read the script first if you
# like, it is short):
#
#   curl -fsSL https://raw.githubusercontent.com/mitto98/homelab-proxy-manager/main/packaging/linux/install.sh | sh
#
# or download it, read it and run it: sh install.sh
#
# What it does, in order (the manual version is docs/user/install-packages.md):
#   1. downloads the .deb or .rpm of a release and its checksums.txt from GitHub,
#      checks the package against checksums.txt (and the signature with cosign, if
#      cosign is installed),
#   2. installs the package,
#   3. downloads Traefik, checks it against the sha256 pinned below, installs it at
#      /usr/local/bin/traefik, or where TRAEFIK_BIN in the settings file says. An older
#      Traefik is updated (the old binary stays beside it as traefik.old); the same or
#      a newer v3 is left alone,
#   4. starts the Panel and Traefik. If an updated Traefik does not stay up, the old
#      binary is put back.
#
# Settings, as environment variables:
#   HPM_VERSION      release to install, without the "v" (default: the newest release on
#                    GitHub, prereleases included, or the fallback version below if
#                    GitHub's API cannot be reached). With a pipe:
#                    curl -fsSL URL | HPM_VERSION=0.0.2-rc.1 sh
#   TRAEFIK_VERSION  Traefik version (default below). Any other value than the pinned
#                    one needs TRAEFIK_SHA256, the sha256 of the tarball for this
#                    architecture, which you take from Traefik's release page. A version
#                    you name is installed even when it is older than the present one.
#   HPM_PACKAGE_FORMAT  deb or rpm; by default Debian and Ubuntu get the .deb and
#                    everything else the .rpm
#   HPM_DRY_RUN=1    download and verify everything, but install and start nothing
#
# The script is run by `sh` from a pipe in the one-command form, so it does two
# things on purpose: every action is inside main(), which the shell reads completely
# before it runs anything, and main() then takes standard input away (a package
# script that reads stdin must not eat the rest of this script).
#
# Nothing here is hidden: read it before you run it. It does not touch the firewall,
# the router or your data (an existing installation keeps its settings and data).
set -eu

HPM_VERSION=${HPM_VERSION:-}
FALLBACK_VERSION=0.0.2-rc.1
TRAEFIK_REQUESTED=${TRAEFIK_VERSION:-} # empty: the user named no version
TRAEFIK_VERSION=${TRAEFIK_VERSION:-3.7.19}
HPM_DRY_RUN=${HPM_DRY_RUN:-0}
REPO=mitto98/homelab-proxy-manager

# The sha256 of the Traefik tarballs that the project tests (internal/traefiktest/pin.go
# and docs/user/install-packages.md carry the same values; scripts/check-docs.sh
# keeps them equal).
PINNED_TRAEFIK_VERSION=3.7.19
PINNED_SHA256_AMD64=97534a68335a087137d0f2adecefe37c8216ac10114dc7e5b510f2a8a12f89be
PINNED_SHA256_ARM64=6d796c41b8d3c8c31bb2faf1bfff1b5fcf603676ad9a773b29ffa7efa678881a

say() { printf '%s\n' "install: $*"; }
fail() { printf '%s\n' "install: error: $*" >&2; exit 1; }
# run <command...>: runs it, or only prints it in a dry run.
run() {
	if [ "$HPM_DRY_RUN" = 1 ]; then
		printf '%s\n' "install: (dry run) $*"
	else
		"$@"
	fi
}

# older <a> <b>: version a comes before b. "~" makes 3.8.0-rc.1 come before 3.8.0.
older() {
	[ "$1" != "$2" ] &&
		[ "$(printf '%s\n' "$1" "$2" | tr - '~' | sort -V | head -n 1)" = "$(printf '%s' "$1" | tr - '~')" ]
}

main() {
	# Package scripts (dpkg conffile questions, debconf) must not read this script from
	# a pipe; there is nothing to answer, so they get an empty standard input.
	exec </dev/null
	export DEBIAN_FRONTEND=noninteractive

	[ "$(id -u)" = 0 ] || fail "run this as root"
	command -v curl >/dev/null 2>&1 || fail "curl is required (Debian and Ubuntu: apt install curl ca-certificates)"
	command -v sha256sum >/dev/null 2>&1 || fail "sha256sum is required"
	command -v tar >/dev/null 2>&1 || fail "tar is required"
	if [ "$HPM_DRY_RUN" != 1 ]; then
		[ -d /run/systemd/system ] || fail "systemd is not running here: the packages need it"
	fi

	# No version given: the newest release on GitHub, prereleases included (the API
	# lists releases newest first). Offline or rate-limited: the fallback version.
	if [ -z "$HPM_VERSION" ]; then
		HPM_VERSION=$(curl -fsSL --retry 2 "https://api.github.com/repos/$REPO/releases?per_page=5" 2>/dev/null |
			sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"v\([0-9][^"]*\)".*/\1/p' | head -n 1) || HPM_VERSION=
		if [ -z "$HPM_VERSION" ]; then
			HPM_VERSION=$FALLBACK_VERSION
			say "cannot read the newest release from GitHub: using $HPM_VERSION"
		else
			say "newest release: $HPM_VERSION"
		fi
	fi

	case $(uname -m) in
	x86_64 | amd64) deb_arch=amd64 rpm_arch=x86_64 tr_arch=amd64 ;;
	aarch64 | arm64) deb_arch=arm64 rpm_arch=aarch64 tr_arch=arm64 ;;
	*) fail "unsupported architecture $(uname -m) (amd64 and arm64 only)" ;;
	esac

	# Debian and Ubuntu use the .deb even when an rpm tool happens to be installed.
	fmt=${HPM_PACKAGE_FORMAT:-}
	if [ -z "$fmt" ]; then
		if [ -f /etc/debian_version ] && command -v dpkg >/dev/null 2>&1; then
			fmt=deb
		elif command -v rpm >/dev/null 2>&1; then
			fmt=rpm
		else
			fail "neither dpkg nor rpm found: this system is not supported"
		fi
	fi
	[ "$fmt" = deb ] || [ "$fmt" = rpm ] || fail "HPM_PACKAGE_FORMAT must be deb or rpm"

	# GitHub stores release assets with "~" and "-" turned into "." in package names: a
	# prerelease 1.2.3-rc.1 is homelab-proxy-manager_1.2.3.rc.1-1_amd64.deb.
	pv=$(printf '%s' "$HPM_VERSION" | sed 's/-/./g')
	if [ "$fmt" = deb ]; then
		pkg="homelab-proxy-manager_${pv}-1_${deb_arch}.deb"
	else
		pkg="homelab-proxy-manager-${pv}-1.${rpm_arch}.rpm"
	fi
	base="https://github.com/$REPO/releases/download/v$HPM_VERSION"

	tmp=$(mktemp -d)
	trap 'rm -rf "$tmp"' EXIT INT TERM
	cd "$tmp"

	fetch() { curl -fsSL --retry 3 --retry-delay 2 -o "$2" "$1" || fail "download failed: $1"; }

	# --- 1. the package -------------------------------------------------------------
	say "downloading $pkg (release v$HPM_VERSION)"
	fetch "$base/$pkg" "$pkg"
	fetch "$base/checksums.txt" checksums.txt
	fetch "$base/checksums.txt.sigstore.json" checksums.txt.sigstore.json

	# The file must be LISTED in checksums.txt: `sha256sum --check --ignore-missing` alone
	# says nothing (and succeeds) for a file whose name the list does not contain.
	grep -F "  $pkg" checksums.txt >pkg.sha256 || fail "$pkg is not listed in checksums.txt"
	sha256sum -c pkg.sha256 || fail "the checksum of $pkg does not match checksums.txt"

	if command -v cosign >/dev/null 2>&1; then
		say "verifying the signature of checksums.txt with cosign"
		cosign verify-blob \
			--certificate-identity "https://github.com/$REPO/.github/workflows/release.yml@refs/tags/v$HPM_VERSION" \
			--certificate-oidc-issuer 'https://token.actions.githubusercontent.com' \
			--bundle checksums.txt.sigstore.json checksums.txt || fail "the signature of checksums.txt is not valid"
	else
		say "cosign is not installed: the signature of checksums.txt was NOT checked (docs/verifying-releases.md explains how)"
	fi

	say "installing the package"
	if [ "$fmt" = deb ]; then
		run dpkg --force-confold -i "$pkg"
	else
		if rpm -q homelab-proxy-manager >/dev/null 2>&1; then
			# --replacepkgs: running this again for the same release is not an error.
			run rpm -U --replacepkgs --nosignature --define '_pkgverify_level none' "$pkg"
		else
			run rpm -i --nosignature --define '_pkgverify_level none' "$pkg"
		fi
	fi

	# --- 2. Traefik -----------------------------------------------------------------
	# The unit runs the binary that the settings file names, so that is the one to update.
	env_file=/etc/homelab-proxy-manager/homelab-proxy-manager.env
	traefik_bin=${TRAEFIK_BIN:-}
	if [ -z "$traefik_bin" ] && [ -r "$env_file" ]; then
		traefik_bin=$(sed -n 's/^TRAEFIK_BIN=//p' "$env_file" | tail -n 1 | tr -d "\"'")
	fi
	traefik_bin=${traefik_bin:-/usr/local/bin/traefik}

	installed=
	if [ -x "$traefik_bin" ]; then
		installed=$("$traefik_bin" version 2>/dev/null | sed -n 's/^Version:[[:space:]]*v\{0,1\}//p') || installed=
	fi
	# Keep what is there when it is the wanted version, or a v3 newer than the pinned
	# one and no version was asked for.
	keep=0
	if [ "$installed" = "$TRAEFIK_VERSION" ]; then
		keep=1
	elif [ -z "$TRAEFIK_REQUESTED" ]; then
		case $installed in
		3.*) older "$installed" "$TRAEFIK_VERSION" || keep=1 ;;
		esac
	fi

	replaced=0
	if [ "$keep" = 1 ]; then
		say "Traefik $installed is already installed at $traefik_bin: leaving it"
	else
		tarball="traefik_v${TRAEFIK_VERSION}_linux_${tr_arch}.tar.gz"
		if [ -n "${TRAEFIK_SHA256:-}" ]; then
			want=$TRAEFIK_SHA256
		elif [ "$TRAEFIK_VERSION" = "$PINNED_TRAEFIK_VERSION" ]; then
			if [ "$tr_arch" = amd64 ]; then want=$PINNED_SHA256_AMD64; else want=$PINNED_SHA256_ARM64; fi
		else
			fail "Traefik $TRAEFIK_VERSION is not the pinned version ($PINNED_TRAEFIK_VERSION): set TRAEFIK_SHA256 to the sha256 of $tarball"
		fi
		say "downloading Traefik $TRAEFIK_VERSION"
		fetch "https://github.com/traefik/traefik/releases/download/v${TRAEFIK_VERSION}/$tarball" "$tarball"
		printf '%s  %s\n' "$want" "$tarball" | sha256sum -c - || fail "the checksum of $tarball does not match"
		tar -xzf "$tarball" traefik
		if [ -e "$traefik_bin" ]; then
			say "replacing Traefik ${installed:-(unknown version)} with $TRAEFIK_VERSION (the old one is kept as $traefik_bin.old)"
			run cp -p "$traefik_bin" "$traefik_bin.old"
			replaced=1
		fi
		run install -m 0755 traefik "$traefik_bin"
		# The unit runs the newer of this binary and one the Panel downloaded.
		active=$(cat /var/lib/homelab-proxy-manager/traefik-bin/active 2>/dev/null) || active=
		if [ -n "$active" ] && older "$TRAEFIK_VERSION" "$active"; then
			say "note: the Panel downloaded Traefik $active, which is newer and keeps running (docs/user/upgrading.md says how to stop using it)"
		fi
	fi

	# --- 3. start -------------------------------------------------------------------
	# Packages released before the capability fix cannot bind port 81 as a normal user
	# ("listen tcp :81: bind: permission denied") on a host or LXC container. When the
	# installed unit lacks it, a systemd drop-in grants it; a fixed package needs none.
	unit=/usr/lib/systemd/system/homelab-proxy-manager.service
	if [ "$HPM_DRY_RUN" != 1 ] && ! grep -q '^AmbientCapabilities=.*CAP_NET_BIND_SERVICE' "$unit"; then
		say "this package's Panel unit cannot bind port 81 as a normal user: adding a systemd drop-in"
		mkdir -p /etc/systemd/system/homelab-proxy-manager.service.d
		printf '[Service]\nAmbientCapabilities=CAP_NET_BIND_SERVICE\n' >/etc/systemd/system/homelab-proxy-manager.service.d/bind-port-81.conf
	fi

	say "starting the services"
	run systemctl daemon-reload
	run systemctl start homelab-proxy-manager homelab-proxy-manager-traefik.path
	if [ "$HPM_DRY_RUN" != 1 ]; then
		# The Panel writes the Traefik configuration when it starts; Traefik needs it.
		n=0
		while [ ! -s /var/lib/homelab-proxy-manager/traefik.yml ] && [ "$n" -lt 30 ]; do
			sleep 1
			n=$((n + 1))
		done
		[ -s /var/lib/homelab-proxy-manager/traefik.yml ] || fail "the Panel did not write traefik.yml: see journalctl -u homelab-proxy-manager"
	fi
	if [ "$replaced" = 1 ]; then
		# A running Traefik is still the old binary.
		run systemctl restart homelab-proxy-manager-traefik
		if [ "$HPM_DRY_RUN" != 1 ]; then
			# systemd reports success as soon as the process exists; one that cannot run
			# exits within moments and is started again every 2 seconds, so look a few times.
			n=0
			while [ "$n" -lt 5 ] && sleep 1 && systemctl is-active --quiet homelab-proxy-manager-traefik; do
				n=$((n + 1))
			done
			if [ "$n" -lt 5 ]; then
				install -m 0755 "$traefik_bin.old" "$traefik_bin"
				systemctl restart homelab-proxy-manager-traefik || true
				fail "Traefik $TRAEFIK_VERSION did not stay up, so the old one was put back: see journalctl -u homelab-proxy-manager-traefik"
			fi
		fi
	else
		# The path unit only restarts a Traefik that is already running, so start it once.
		run systemctl start homelab-proxy-manager-traefik
	fi

	if [ "$HPM_DRY_RUN" = 1 ]; then
		say "dry run finished: the downloads and checksums are fine, nothing was installed"
		exit 0
	fi

	ip=$(hostname -I 2>/dev/null | awk '{print $1}')
	say "done. Open http://${ip:-<this host>}:81 and create the administrator account."
	say "Forward only ports 80 and 443 from your router to this host; keep port 81 on your LAN."
	say "Logs: journalctl -u homelab-proxy-manager -u homelab-proxy-manager-traefik -f"
}

main "$@"
