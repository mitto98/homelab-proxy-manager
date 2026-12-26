#!/usr/bin/env bash
# Checks the .deb and .rpm files in dist/ after
# `goreleaser release --snapshot --clean --skip=publish,sign` (slice 7.3). It
# unpacks them; it does not install them (install, upgrade and removal are slice
# 7.4). Needs dpkg-deb, rpm, rpm2cpio and cpio.
#
# What it proves: both formats for both architectures exist; every unit, the env
# file and the docs are where the architecture says; the env file is a conffile
# (deb) / %config(noreplace) (rpm); nothing owns /var/lib/homelab-proxy-manager;
# LICENSE and THIRD-PARTY-NOTICES are in the package; no Traefik dependency; the scripts handle both argument conventions; the units
# have the properties the research found necessary.
set -euo pipefail
cd "$(dirname "$0")/.."

fail() { echo "check-packages: $*" >&2; exit 1; }
# Absolute, because the rpm unpacking below changes directory.
dist=$(cd "${1:-dist}" 2>/dev/null && pwd) || fail "no such directory: ${1:-dist}"
need() { command -v "$1" >/dev/null || fail "$1 is required"; }
for t in dpkg-deb rpm rpm2cpio cpio; do need "$t"; done

units=(homelab-proxy-manager.service homelab-proxy-manager-traefik.service
  homelab-proxy-manager-traefik.path homelab-proxy-manager-traefik-restart.service)
env_file=/etc/homelab-proxy-manager/homelab-proxy-manager.env

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

# Same substring test everywhere; messages say which package failed.
has() { grep -qF -- "$2" <<<"$1"; }

# in_section <file> <section> <line>: the whole line is in that section of the unit.
# systemd ignores a key that is in the wrong one.
in_section() {
  awk -v want="[$2]" -v line="$3" '/^\[.*\]$/ { inside = ($0 == want); next }
    inside && $0 == line { found = 1 }
    END { exit !found }' "$1"
}

check_tree() { # <name> <root of unpacked files>
  local name=$1 root=$2 u
  [ -x "$root/usr/bin/homelab-proxy-manager" ] || fail "$name: /usr/bin/homelab-proxy-manager missing or not executable"
  for u in "${units[@]}"; do
    [ -f "$root/usr/lib/systemd/system/$u" ] || fail "$name: unit $u missing"
  done
  [ -f "$root$env_file" ] || fail "$name: $env_file missing"
  [ "$(stat -c %a "$root$env_file")" = 644 ] || fail "$name: $env_file is not mode 0644"
  [ -f "$root/usr/share/doc/homelab-proxy-manager/changelog.Debian.gz" ] || fail "$name: changelog.Debian.gz missing"
  grep -q '^TRAEFIK_BIN=/usr/local/bin/traefik$' "$root$env_file" || fail "$name: env file lacks the TRAEFIK_BIN default"
  [ -f "$root/usr/share/doc/homelab-proxy-manager/README.Traefik" ] || fail "$name: README.Traefik missing"
  # The license and the third-party notices (MIT, BSD and Apache-2.0 require them to
  # travel with the binary). They must be the committed files, not stale copies.
  local f
  for f in LICENSE THIRD-PARTY-NOTICES; do
    [ -f "$root/usr/share/doc/homelab-proxy-manager/$f" ] || fail "$name: /usr/share/doc/homelab-proxy-manager/$f missing"
    cmp -s "$f" "$root/usr/share/doc/homelab-proxy-manager/$f" || fail "$name: $f differs from the one in the repository"
  done
  # The state directory must come from StateDirectory=, never from the package.
  if [ -e "$root/var/lib/homelab-proxy-manager" ]; then fail "$name: package owns /var/lib/homelab-proxy-manager"; fi

  local sys="$root/usr/lib/systemd/system"
  f="$sys/homelab-proxy-manager.service"
  grep -q '^User=homelab-proxy-manager$' "$f" || fail "$name: Panel unit lacks User="
  grep -q '^StateDirectory=homelab-proxy-manager$' "$f" || fail "$name: Panel unit lacks StateDirectory="
  grep -q '^StateDirectoryMode=0750$' "$f" || fail "$name: Panel unit lacks StateDirectoryMode=0750"
  grep -q '^AmbientCapabilities=CAP_NET_BIND_SERVICE$' "$f" || fail "$name: Panel unit lacks AmbientCapabilities (port 81 is privileged)"
  in_section "$f" Service 'Environment=HPM_TRAEFIK_UPDATE=1' || fail "$name: Panel unit lacks Environment=HPM_TRAEFIK_UPDATE=1"
  f="$sys/homelab-proxy-manager-traefik.service"
  grep -q '^AmbientCapabilities=CAP_NET_BIND_SERVICE$' "$f" || fail "$name: Traefik unit lacks AmbientCapabilities"
  grep -q '^ConditionPathExists=/var/lib/homelab-proxy-manager/traefik.yml$' "$f" || fail "$name: Traefik unit lacks ConditionPathExists"
  grep -q '^EnvironmentFile=/etc/homelab-proxy-manager/homelab-proxy-manager.env$' "$f" || fail "$name: Traefik unit lacks the env file"
  grep -q '^EnvironmentFile=-/var/lib/homelab-proxy-manager/traefik.env$' "$f" || fail "$name: Traefik unit lacks the optional traefik.env"
  grep -q '^ExecStartPre=.*TRAEFIK_BIN' "$f" || fail "$name: Traefik unit lacks the ExecStartPre check"
  in_section "$f" Service 'ExecStart=/usr/bin/homelab-proxy-manager run-traefik --configFile=/var/lib/homelab-proxy-manager/traefik.yml' ||
    fail "$name: Traefik ExecStart does not go through run-traefik"
  in_section "$f" Unit 'StartLimitIntervalSec=0' || fail "$name: Traefik unit lacks StartLimitIntervalSec=0 in [Unit]"
  f="$sys/homelab-proxy-manager-traefik.path"
  grep -q '^PathChanged=/var/lib/homelab-proxy-manager/traefik.yml$' "$f" || fail "$name: path unit does not watch traefik.yml"
  grep -q '^PathChanged=/var/lib/homelab-proxy-manager/traefik.env$' "$f" || fail "$name: path unit does not watch traefik.env"
  [ "$(grep -c '^PathChanged=' "$f")" = 2 ] || fail "$name: path unit must watch only traefik.yml and traefik.env (a missing path makes it lose their events)"
  grep -q '^Unit=homelab-proxy-manager-traefik-restart.service$' "$f" || fail "$name: path unit must activate the restart oneshot"
  f="$sys/homelab-proxy-manager-traefik-restart.service"
  grep -q '^Type=oneshot$' "$f" || fail "$name: restart unit is not a oneshot"
  grep -q 'systemctl try-restart homelab-proxy-manager-traefik.service' "$f" || fail "$name: restart unit does not try-restart Traefik"
}

check_script() { # <name> <script text>
  local name=$1 s=$2
  has "$s" 'getent passwd homelab-proxy-manager' || fail "$name: postinstall does not guard useradd with getent"
  has "$s" 'useradd --system' || fail "$name: postinstall does not create the system user"
  if has "$s" 'userdel'; then fail "$name: a script deletes the user"; fi
  if has "$s" 'rm -rf'; then fail "$name: a script removes files recursively"; fi
}

n_deb=0 n_rpm=0
for arch in amd64 arm64; do
  deb=$(ls "$dist"/homelab-proxy-manager_*_"$arch".deb 2>/dev/null | head -n1 || true)
  [ -n "$deb" ] || fail "no $arch .deb in $dist"
  d="$tmp/deb-$arch"; mkdir -p "$d"
  dpkg-deb -x "$deb" "$d"
  dpkg-deb -e "$deb" "$d/DEBIAN"
  check_tree "$(basename "$deb")" "$d"
  [ "$(dpkg-deb -f "$deb" Package)" = homelab-proxy-manager ] || fail "$deb: wrong Package"
  [ "$(dpkg-deb -f "$deb" Architecture)" = "$arch" ] || fail "$deb: wrong Architecture"
  if dpkg-deb -f "$deb" Depends | grep -qi traefik; then fail "$deb: depends on a Traefik package"; fi
  grep -qx "$env_file" "$d/DEBIAN/conffiles" || fail "$deb: $env_file is not a conffile"
  [ -f "$d/usr/share/doc/homelab-proxy-manager/copyright" ] || fail "$deb: copyright missing"
  for s in postinst prerm postrm; do
    [ -x "$d/DEBIAN/$s" ] || fail "$deb: maintainer script $s missing or not executable"
    sh -n "$d/DEBIAN/$s" || fail "$deb: $s does not parse"
  done
  check_script "$deb" "$(cat "$d/DEBIAN/postinst")"
  grep -q 'remove | 0)' "$d/DEBIAN/prerm" || fail "$deb: prerm lacks the deb/rpm argument handling"
  n_deb=$((n_deb + 1))
done

for arch in x86_64 aarch64; do
  rpmf=$(ls "$dist"/homelab-proxy-manager-*."$arch".rpm 2>/dev/null | head -n1 || true)
  [ -n "$rpmf" ] || fail "no $arch .rpm in $dist"
  d="$tmp/rpm-$arch"; mkdir -p "$d"
  (cd "$d" && rpm2cpio "$rpmf" | cpio -idm --quiet) || fail "$rpmf: cannot unpack"
  check_tree "$(basename "$rpmf")" "$d"
  [ "$(rpm -qp --qf '%{NAME}' "$rpmf")" = homelab-proxy-manager ] || fail "$rpmf: wrong name"
  if rpm -qp --requires "$rpmf" | grep -qi traefik; then fail "$rpmf: requires a Traefik package"; fi
  # %config(noreplace) shows up as the CONFIG|NOREPLACE flags (rpm -qp --qf '[%{FILEFLAGS:fflags}')
  # Only the flag column: the path itself contains the letters c and n.
  flags=$(rpm -qp --qf "[%{FILENAMES} %{FILEFLAGS:fflags}\n]" "$rpmf" | awk -v f="$env_file" '$1 == f { print $2 }')
  [ "$flags" = cn ] || fail "$rpmf: $env_file is not %config(noreplace) (flags: ${flags:-none})"
  if rpm -qp --list "$rpmf" | grep -qx '/var/lib/homelab-proxy-manager'; then fail "$rpmf: owns /var/lib/homelab-proxy-manager"; fi
  scripts=$(rpm -qp --scripts "$rpmf")
  check_script "$rpmf" "$scripts"
  has "$scripts" 'remove | 0)' || fail "$rpmf: preremove lacks the deb/rpm argument handling"
  n_rpm=$((n_rpm + 1))
done

echo "check-packages: ok ($n_deb deb, $n_rpm rpm)"
