#!/bin/sh
# Smoke test for the Docker image. Needs a Docker daemon and curl.
#
#   packaging/test/smoke.sh [IMAGE]        (IMAGE defaults to $IMAGE, then
#                                           homelab-proxy-manager:smoke)
#
# It starts the image on a fresh volume and a private network, creates the admin
# and a Proxy Host that points at a second container (traefik/whoami), and checks:
#   - the container becomes healthy, and Traefik and the Panel run as "hpm"
#   - Traefik carries cap_net_bind_service, and the Panel's user can reach the
#     s6 service it must restart
#   - a request for the host on port 80 reaches the upstream
#   - a changed static config makes the Panel restart Traefik through s6, and
#     the host still routes afterwards
#   - with the access log on, the Logs API shows the request and Traefik's log
#   - disabling the host makes Traefik answer 404 (dynamic file reload)
# Everything it creates is removed on exit, success or not. Ports are chosen by
# Docker on 127.0.0.1, so the test never needs a fixed free port.
set -eu

IMAGE=${1:-${IMAGE:-homelab-proxy-manager:smoke}}
# Pinned like the base images in the Dockerfile; bump together with the others.
WHOAMI_IMAGE=${WHOAMI_IMAGE:-traefik/whoami:v1.12.0@sha256:c4717a8d1f0134a7444e24f881160e033991f23027c6c5a9a3f8fd22e70d1d44}
HEALTH_SECONDS=${HEALTH_SECONDS:-120}

here=$(cd "$(dirname "$0")" && pwd)
suffix=$$
net=hpm-smoke-net-$suffix
vol=hpm-smoke-data-$suffix
panel=hpm-smoke-panel-$suffix
upstream=hpm-smoke-upstream-$suffix
state=$(mktemp -d)

fail() {
	echo "FAIL: $*" >&2
	exit 1
}

cleanup() {
	status=$?
	if [ "$status" -ne 0 ]; then
		echo "--- smoke test failed; container logs follow" >&2
		docker logs "$panel" 2>&1 | tail -n 150 >&2 || true
		docker logs "$upstream" 2>&1 | tail -n 20 >&2 || true
	fi
	docker rm -f "$panel" "$upstream" >/dev/null 2>&1 || true
	docker network rm "$net" >/dev/null 2>&1 || true
	docker volume rm "$vol" >/dev/null 2>&1 || true
	rm -rf "$state"
	exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

# mapped_port CONTAINER CONTAINER_PORT: the host port Docker picked.
mapped_port() {
	docker port "$1" "$2/tcp" | head -n 1 | sed 's/.*://'
}

# traefik_pid: the pid s6 reports for the Traefik service ("up (pid 123 ...").
traefik_pid() {
	docker exec "$panel" s6-svstat /run/service/traefik | sed -n 's/^up (pid \([0-9][0-9]*\).*/\1/p'
}

docker network create "$net" >/dev/null
docker volume create "$vol" >/dev/null

echo "== starting $IMAGE"
# No `--init`: s6-overlay is PID 1. No capability changes: the defaults are what
# a compose file gets.
# PANEL_PLATFORM (for example linux/arm64) runs the image under emulation.
docker run -d --name "$panel" --network "$net" -v "$vol:/data" \
	${PANEL_PLATFORM:+--platform "$PANEL_PLATFORM"} \
	-p 127.0.0.1::80 -p 127.0.0.1::81 "$IMAGE" >/dev/null
docker run -d --name "$upstream" --network "$net" "$WHOAMI_IMAGE" >/dev/null

i=0
while :; do
	health=$(docker inspect -f '{{.State.Health.Status}}' "$panel")
	[ "$health" = healthy ] && break
	[ "$(docker inspect -f '{{.State.Running}}' "$panel")" = true ] || fail "the container exited before it became healthy"
	i=$((i + 1))
	[ "$i" -le "$HEALTH_SECONDS" ] || fail "not healthy after ${HEALTH_SECONDS}s (status: $health)"
	sleep 1
done
echo "ok: container healthy"

# --- how the image is put together ------------------------------------------
docker exec "$panel" getcap /usr/local/bin/traefik | grep -q cap_net_bind_service ||
	fail "traefik has no cap_net_bind_service file capability"
echo "ok: traefik carries cap_net_bind_service"

# Wait for the Traefik process itself: the service is "up" while it still waits
# for the Panel's traefik.yml, so s6-svstat alone does not prove it started.
i=0
while ! docker exec "$panel" ps -o user,args | grep -q '/usr/local/bin/traefik '; do
	i=$((i + 1))
	[ "$i" -le 60 ] || fail "the traefik process did not start"
	sleep 1
done
ps_out=$(docker exec "$panel" ps -o user,args)
echo "$ps_out" | grep -E '^hpm +/usr/local/bin/traefik ' >/dev/null ||
	fail "traefik is not running as hpm; ps shows: $ps_out"
echo "$ps_out" | grep -E '^hpm +/usr/local/bin/homelab-proxy-manager' >/dev/null ||
	fail "the Panel is not running as hpm; ps shows: $ps_out"
echo "ok: traefik and the Panel run as hpm"

docker exec "$panel" s6-setuidgid hpm s6-svstat /run/service/traefik >/dev/null ||
	fail "user hpm cannot read the traefik s6 service (the grant from s6-svperms is missing)"
echo "ok: user hpm can reach the traefik s6 service"

# --- the proxy path ------------------------------------------------------------
export PANEL_URL="http://127.0.0.1:$(mapped_port "$panel" 81)"
export TRAEFIK_URL="http://127.0.0.1:$(mapped_port "$panel" 80)"
export UPSTREAM_HOST=$upstream UPSTREAM_PORT=80 STATE_DIR=$state

echo "== creating a Proxy Host that points at $upstream"
sh "$here/flow.sh" create

# --- a static config change restarts Traefik through s6 -------------------------
echo "== changing the static config"
if docker logs "$panel" 2>&1 | grep -q 'restart traefik failed'; then
	fail "the Panel failed to restart Traefik during start-up"
fi
before=$(traefik_pid)
[ -n "$before" ] || fail "no traefik pid before the change"
# Make the file differ from what the Panel renders, then restart only the Panel
# service (not the container). Its start-up rewrites traefik.yml, sees the
# difference and calls the s6 controller, which is what restarts Traefik.
docker exec "$panel" sh -c "echo '# smoke test: force a static config change' >> /data/traefik.yml"
docker exec "$panel" s6-svc -r /run/service/panel
i=0
while :; do
	after=$(traefik_pid)
	[ -n "$after" ] && [ "$after" != "$before" ] && break
	i=$((i + 1))
	[ "$i" -le 60 ] || fail "traefik pid is still $before after the static config changed"
	sleep 1
done
echo "ok: traefik restarted by s6 (pid $before -> $after)"
# Two writes that changed traefik.yml: the first start and this one.
changed=$(docker logs "$panel" 2>&1 | grep -c 'static_changed=true' || true)
[ "$changed" -ge 2 ] || fail "expected the Panel to log static_changed=true twice, saw $changed"
if docker logs "$panel" 2>&1 | grep -q 'restart traefik failed'; then
	fail "the Panel reported a failed Traefik restart"
fi
echo "ok: the Panel restarted Traefik without error"

sh "$here/flow.sh" routed

# --- Traefik's logs reach the Panel (files under /data/logs, ADR 0001) -----------
echo "== turning the access log on"
sh "$here/flow.sh" logs

# --- a change to the host reaches Traefik --------------------------------------------
echo "== disabling the host"
sh "$here/flow.sh" disable

echo "SMOKE TEST PASSED for $IMAGE"
