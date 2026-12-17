#!/bin/sh
# Starts a container with systemd as PID 1 and runs packaging/test/install-test.sh
# in it (slice 7.4). Needs a Docker daemon and root-capable `docker` (the
# --privileged flag below); the GitHub-hosted Ubuntu runners have both.
#
#   run-in-container.sh <image> <deb|rpm> <fixtures dir> <traefik binary> [init script]
#
#   image         a reference, ideally pinned by digest (name@sha256:...)
#   fixtures dir  what build-fixtures.sh wrote (old/, new/, versions.env)
#   traefik       the extracted Traefik binary; TRAEFIK_VERSION names its version
#   init script   only for an image without an init: a shell script that installs
#                 systemd and ends with `exec <systemd>`. The container then runs
#                 `sh -c "<init script>"`, and the exec makes systemd PID 1.
#
# The flag set is the one the research (docs/research/packaging-ci.md 3.4) proposed
# and this slice is the first to try on a real runner: --privileged, the host cgroup
# namespace, a writable /sys/fs/cgroup and tmpfs on /run, /run/lock and /tmp, which
# is systemd's container contract (CONTAINER_INTERFACE.md).
#
# Lines "FINDING ..." from the test go to $GITHUB_STEP_SUMMARY when it is set.
set -eu

image=${1:?usage: run-in-container.sh <image> <deb|rpm> <fixtures dir> <traefik binary> [init script]}
fmt=${2:?deb or rpm}
fixtures=$(cd "${3:?fixtures dir}" && pwd)
traefik=${4:?traefik binary}
init_script=${5:-}
: "${TRAEFIK_VERSION:?TRAEFIK_VERSION must be set}"
wait_seconds=${WAIT_SECONDS:-300}

here=$(cd "$(dirname "$0")" && pwd)
traefik_dir=$(cd "$(dirname "$traefik")" && pwd)
traefik_name=$(basename "$traefik")
name=hpm-pkgtest-$$
log=$(mktemp)

# shellcheck disable=SC2329 # called by the EXIT trap
cleanup() {
	status=$?
	if [ "$status" -ne 0 ]; then
		echo "--- the test failed; container log (last 120 lines)" >&2
		docker logs "$name" 2>&1 | tail -n 120 >&2 || true
	fi
	docker rm -f "$name" >/dev/null 2>&1 || true
	rm -f "$log" "$log.status"
	exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

echo "== image $image ($fmt packages) on $(uname -m)"
docker version --format 'docker client {{.Client.Version}}, server {{.Server.Version}}' || true
docker info --format 'cgroup version {{.CgroupVersion}}, driver {{.CgroupDriver}}, security options {{.SecurityOptions}}' || true

# $init_script is intentionally one argument for sh -c; without it the image's own
# command (its init) runs.
if [ -n "$init_script" ]; then
	set -- sh -c "$init_script"
else
	set --
fi

# net.ipv4.ip_unprivileged_port_start is 1024 on a real host and in an LXC container,
# but Docker sets it to 0 inside containers, which hid a service that could not bind
# port 81. Set the real value so the test sees what a user sees.
docker run -d --name "$name" \
	--privileged --cgroupns=host \
	--sysctl net.ipv4.ip_unprivileged_port_start=1024 \
	--tmpfs /tmp --tmpfs /run --tmpfs /run/lock \
	-v /sys/fs/cgroup:/sys/fs/cgroup:rw \
	-v "$here":/ci/test:ro \
	-v "$fixtures":/ci/fixtures:ro \
	-v "$traefik_dir":/ci/traefik:ro \
	-e TRAEFIK_VERSION="$TRAEFIK_VERSION" \
	"$image" "$@" >/dev/null

# Wait for systemd to finish booting: "running" or "degraded" (a failed unit that
# has nothing to do with the test, such as a mount a container cannot do, is
# normal in a container).
i=0
state=
while [ "$i" -lt "$wait_seconds" ]; do
	if [ "$(docker inspect -f '{{.State.Running}}' "$name")" != true ]; then
		echo "the container stopped before systemd was up" >&2
		exit 1
	fi
	state=$(docker exec "$name" systemctl is-system-running 2>/dev/null || true)
	case $state in
	running | degraded) break ;;
	esac
	i=$((i + 1))
	sleep 1
done
case $state in
running | degraded) echo "systemd is $state after ${i}s" ;;
*)
	echo "systemd did not reach running or degraded in ${wait_seconds}s (last state: '${state}')" >&2
	exit 1
	;;
esac

# The test's own exit status is the job's. A pipe to tee would hide it (POSIX sh has
# no pipefail), so the status goes through a file.
{
	rc=0
	docker exec -e TRAEFIK_VERSION="$TRAEFIK_VERSION" "$name" \
		sh /ci/test/install-test.sh "$fmt" /ci/fixtures "/ci/traefik/$traefik_name" || rc=$?
	echo "$rc" >"$log.status"
} 2>&1 | tee "$log"
status=$(cat "$log.status")
rm -f "$log.status"

if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
	{
		echo "### $image ($fmt, $(uname -m))"
		echo
		if [ "$status" = 0 ]; then echo "passed"; else echo "FAILED"; fi
		echo
		echo '```'
		grep '^FINDING ' "$log" | sed 's/^FINDING //' || true
		echo '```'
		echo
	} >>"$GITHUB_STEP_SUMMARY"
fi

exit "$status"
