#!/usr/bin/env bash
# Checks the user documentation (slice 7.6) against the repository, so it cannot
# drift quietly. It is cheap (no network, no Docker) and runs anywhere with bash
# and python3:
#
#   scripts/check-docs.sh [repository root]
#
# 1. Links: every relative Markdown link in README.md and docs/ (not docs/research
#    or docs/wayfinder) points at a file that exists, and a #fragment names a
#    heading of that file (GitHub's anchor rules).
# 2. Facts the docs repeat: the tested Traefik version and its two sha256 values
#    equal internal/traefiktest/pin.go; the image name equals the compose example;
#    the paths, ports and defaults in the install guides equal the env file, the
#    units and the Dockerfile; every HPM_* variable the docs name exists in the
#    code or the packaging; every CLI command the docs run is in the usage text.
# It does NOT run the commands. The package and image tests do that (slices 2.8,
# 7.4), and placeholders (X.Y.Z) are left alone on purpose.
set -euo pipefail
root=$(cd "${1:-$(dirname "$0")/..}" && pwd)
cd "$root"

fail=0
bad() { echo "check-docs: $*" >&2; fail=1; }
# must <description> <file> <fixed string>: the file contains the string.
must() { grep -qF -- "$3" "$2" 2>/dev/null || bad "$1: expected '$3' in $2"; }

user_docs=$(ls docs/user/*.md docs/verifying-releases.md README.md)

# ---- 1. links ---------------------------------------------------------------
python3 -I - "$root" <<'PY' || fail=1
import os, re, sys

root = sys.argv[1]
files = ["README.md", "docs/verifying-releases.md"] + [
    "docs/user/" + f for f in sorted(os.listdir(os.path.join(root, "docs/user"))) if f.endswith(".md")
]

def slug(heading):
    # GitHub: lower-case, drop everything but letters, digits, spaces, hyphens
    # and underscores, then spaces become hyphens.
    h = re.sub(r"`", "", heading.strip().lower())
    h = re.sub(r"[^\w\- ]", "", h)
    return h.replace(" ", "-")

def anchors(path):
    out, seen, fence = set(), {}, False
    for line in open(path, encoding="utf-8"):
        if line.startswith("```"):
            fence = not fence
        if fence:
            continue
        m = re.match(r"#{1,6}\s+(.*)", line)
        if m:
            s = slug(m.group(1))
            n = seen.get(s, 0)
            seen[s] = n + 1
            out.add(s if n == 0 else f"{s}-{n}")
    return out

ok = True
for f in files:
    path = os.path.join(root, f)
    text, fence, lines = open(path, encoding="utf-8").read(), False, []
    for line in text.splitlines():
        if line.startswith("```"):
            fence = not fence
        elif not fence:
            lines.append(re.sub(r"`[^`]*`", "", line))  # links inside code spans are examples
    for target in re.findall(r"\]\(([^)\s]+)\)", "\n".join(lines)):
        if re.match(r"[a-z][a-z0-9+.-]*:", target):  # https:, mailto:
            continue
        rel, _, frag = target.partition("#")
        dest = path if rel == "" else os.path.normpath(os.path.join(os.path.dirname(path), rel))
        if not os.path.exists(dest):
            print(f"check-docs: {f}: link to missing file: {target}", file=sys.stderr)
            ok = False
        elif frag and dest.endswith(".md") and frag not in anchors(dest):
            print(f"check-docs: {f}: no heading for #{frag} in {os.path.relpath(dest, root)}", file=sys.stderr)
            ok = False
sys.exit(0 if ok else 1)
PY

# ---- 2. facts ----------------------------------------------------------------
pin=internal/traefiktest/pin.go
tv=$(sed -n 's/^const Version = "\(.*\)"/\1/p' "$pin")
[ -n "$tv" ] || bad "cannot read the Traefik version from $pin"
pk=docs/user/install-packages.md
must "tested Traefik version" "$pk" "TRAEFIK_VERSION=$tv"
must "tested Traefik version" README.md "v$tv"
must "Dockerfile Traefik pin" packaging/Dockerfile "traefik:v$tv@sha256:"
for arch in amd64 arm64; do
  want=$(sed -n "s/^[[:space:]]*\"$arch\": \"\\([0-9a-f]*\\)\",/\\1/p" "$pin")
  [ -n "$want" ] || bad "cannot read the $arch hash from $pin"
  must "Traefik $arch sha256" "$pk" "| \`traefik_v${tv}_linux_$arch.tar.gz\` | \`$want\` |"
  must "Traefik $arch sha256 in the install script" packaging/linux/install.sh "PINNED_SHA256_$(printf '%s' "$arch" | tr a-z A-Z)=$want"
done
must "Traefik version in the install script" packaging/linux/install.sh "PINNED_TRAEFIK_VERSION=$tv"

image=ghcr.io/mitto98/homelab-proxy-manager
must "image name" packaging/docker-compose.example.yml "image: $image:"
must "image name" docs/user/install-docker.md "$image:X.Y.Z"
must "verify doc image" docs/verifying-releases.md "$image:X.Y.Z"

# Paths and defaults of the packages.
envf=packaging/linux/homelab-proxy-manager.env
for kv in HPM_DATA_DIR=/var/lib/homelab-proxy-manager HPM_LISTEN=:81 TRAEFIK_BIN=/usr/local/bin/traefik; do
  must "env file default" "$envf" "$kv"
done
must "settings table" "$pk" '| `HPM_DATA_DIR` | `/var/lib/homelab-proxy-manager` |'
must "settings table" "$pk" '| `HPM_LISTEN` | `:81` |'
must "settings table" "$pk" '| `TRAEFIK_BIN` | `/usr/local/bin/traefik` |'
must "env file path" packaging/linux/systemd/homelab-proxy-manager.service "/etc/homelab-proxy-manager/homelab-proxy-manager.env"
for u in homelab-proxy-manager.service homelab-proxy-manager-traefik.service homelab-proxy-manager-traefik.path; do
  [ -f "packaging/linux/systemd/$u" ] || bad "unit $u does not exist"
  must "unit named in the install guide" "$pk" "${u%.service}"
done
must "system user" packaging/linux/scripts/postinstall.sh "homelab-proxy-manager"
must "traefik unit data path" packaging/linux/systemd/homelab-proxy-manager-traefik.service "/var/lib/homelab-proxy-manager/traefik.yml"
must "Docker data dir" packaging/Dockerfile "HPM_DATA_DIR=/data"
must "Docker listen" packaging/Dockerfile "HPM_LISTEN=:81"
must "Docker controller" packaging/Dockerfile "HPM_TRAEFIK_CONTROLLER=s6"
must "Docker uid" packaging/Dockerfile "-g 10001 hpm"
must "Docker ports" packaging/Dockerfile "EXPOSE 80 443 81"
for p in '"80:80"' '"443:443"' '"81:81"'; do
  must "compose port" packaging/docker-compose.example.yml "$p"
  must "compose port in the guide" docs/user/install-docker.md "$p"
done

# Traefik's API port, the one default the docs name that lives in a migration.
must "API port" migrations/0003_settings.sql "8899"
must "API port" docs/user/getting-started.md "127.0.0.1:8899"

# Every HPM_ and TRAEFIK_BIN variable named in the user docs exists somewhere real.
# (Test-only variables never appear in user docs.)
for v in $(grep -ohE '\bHPM_[A-Z0-9_]+' $user_docs | sort -u); do
  grep -rqF "$v" --include='*.go' --include='*.env' --include=Dockerfile --include='*.service' --include='*.sh' cmd internal packaging \
    || bad "the docs name $v, which no code or packaging file uses"
done

# Every CLI subcommand the docs show is one the binary has.
for c in $(grep -ohE 'homelab-proxy-manager (backup|restore|version|help|serve)\b' $user_docs | awk '{print $2}' | sort -u); do
  grep -qE "^  $c( |\$)" cmd/homelab-proxy-manager/cli.go || bad "the docs run 'homelab-proxy-manager $c', which the usage text does not list"
done
must "backup flag" cmd/homelab-proxy-manager/cli.go "backup [--force] FILE"
must "backup flag in the docs" docs/user/backup-restore.md "backup --force FILE"

# The rpm install flags are the ones the install test uses.
must "rpm flags" packaging/test/install-test.sh "rpm -i --nosignature --define '_pkgverify_level none'"
must "rpm flags" "$pk" "rpm -i --nosignature --define '_pkgverify_level none'"
must "rpm upgrade flags" packaging/test/install-test.sh "rpm -U --nosignature --define '_pkgverify_level none'"
must "rpm upgrade flags" docs/user/upgrading.md "rpm -U --nosignature --define '_pkgverify_level none'"
must "dpkg upgrade flag" packaging/test/install-test.sh "dpkg --force-confold -i"
must "dpkg upgrade flag" docs/user/upgrading.md "dpkg --force-confold -i"

# Release asset names in the docs follow the package naming the tests expect.
must "deb name" scripts/check-packages.sh 'homelab-proxy-manager_*_"$arch".deb'
must "deb name in the guide" "$pk" "homelab-proxy-manager_X.Y.Z-1_amd64.deb"
must "rpm name" scripts/check-packages.sh 'homelab-proxy-manager-*."$arch".rpm'
must "rpm name in the guide" "$pk" "homelab-proxy-manager-X.Y.Z-1.x86_64.rpm"
# GitHub stores "~" as "." in asset names; the config writes the file names that way
# and the guide says so (the real proof is scripts/check-release-dist.sh on a build).
must "file names without ~" .goreleaser.yaml 'replace .ConventionalFileName "~" "."'
must "prerelease file names in the guide" "$pk" "homelab-proxy-manager_X.Y.Z.rc.1-1_amd64.deb"

# The license statement in the README matches the files.
must "license" README.md "AGPL-3.0"
must "license" README.md "CLA.md"
head -n 3 LICENSE | grep -qi "GNU AFFERO GENERAL PUBLIC LICENSE" || bad "LICENSE is not the AGPL"

[ "$fail" = 0 ] && echo "check-docs: ok"
exit "$fail"
