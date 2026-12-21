#!/bin/sh
# The API half of the image smoke test (packaging/test/smoke.sh): talks to a
# running Panel and to Traefik's web entrypoint with curl, nothing else. It is
# separate so it can be tried against a Panel and Traefik running outside Docker.
#
#   flow.sh create    create the admin, create a Proxy Host, wait until a request
#                     on the web entrypoint reaches the upstream
#   flow.sh routed    assert such a request still reaches the upstream
#   flow.sh logs      turn the access log on (INFO level), send a request, and wait
#                     until the Panel's Logs API shows it and Traefik's own log
#   flow.sh disable   disable the host and wait until the same request gets 404
#
# Environment (all required):
#   PANEL_URL     the Panel, e.g. http://127.0.0.1:8081
#   TRAEFIK_URL   Traefik's web entrypoint, e.g. http://127.0.0.1:8080
#   UPSTREAM_HOST host name or IP the *Traefik* process uses to reach the upstream
#   UPSTREAM_PORT its port
#   STATE_DIR     a directory for the cookie jar and the host id
# Optional: DOMAIN (default smoke.example.test), WAIT_SECONDS (default 60).
set -eu

: "${PANEL_URL:?}" "${TRAEFIK_URL:?}" "${UPSTREAM_HOST:?}" "${UPSTREAM_PORT:?}" "${STATE_DIR:?}"
DOMAIN=${DOMAIN:-smoke.example.test}
WAIT_SECONDS=${WAIT_SECONDS:-60}
jar=$STATE_DIR/cookies
out=$STATE_DIR/response

fail() {
	echo "FAIL: $*" >&2
	exit 1
}

# api METHOD PATH [JSON]: prints the HTTP status and leaves the body in $out.
# Every non-GET request needs Content-Type: application/json, even without a
# body, or the Panel answers 415.
api() {
	method=$1
	path=$2
	if [ $# -ge 3 ]; then
		curl -sS -o "$out" -w '%{http_code}' -X "$method" -b "$jar" -c "$jar" \
			-H 'Content-Type: application/json' --data "$3" "$PANEL_URL$path"
	else
		curl -sS -o "$out" -w '%{http_code}' -X "$method" -b "$jar" -c "$jar" \
			-H 'Content-Type: application/json' "$PANEL_URL$path"
	fi
}

# through_traefik: the status of a request for $DOMAIN on the web entrypoint,
# body in $out.
through_traefik() {
	curl -sS -o "$out" -w '%{http_code}' -H "Host: $DOMAIN" "$TRAEFIK_URL/" || true
}

# wait_until DESCRIPTION CONDITION: runs CONDITION (a shell function name) once a
# second for WAIT_SECONDS seconds.
wait_until() {
	desc=$1
	cond=$2
	i=0
	while [ "$i" -lt "$WAIT_SECONDS" ]; do
		if "$cond"; then
			echo "ok: $desc"
			return 0
		fi
		i=$((i + 1))
		sleep 1
	done
	fail "timed out after ${WAIT_SECONDS}s waiting for: $desc (last response: $(head -c 300 "$out" 2>/dev/null))"
}

# whoami (and the stand-in used outside Docker) echoes the request's Host header.
reaches_upstream() {
	[ "$(through_traefik)" = 200 ] && grep -q "Host: $DOMAIN" "$out"
}

# The access log names the router that served the request: host-<id>-ep-<n>-http.
access_logged() {
	through_traefik >/dev/null
	[ "$(api GET /api/logs/access)" = 200 ] && grep -q "host-$(cat "$STATE_DIR/host_id")-ep-1-http" "$out"
}

traefik_logged() {
	[ "$(api GET /api/logs/traefik)" = 200 ] && grep -q '"lines":\["' "$out"
}

is_not_found() {
	[ "$(through_traefik)" = 404 ]
}

case "${1:-}" in
create)
	status=$(api GET /api/status)
	[ "$status" = 200 ] || fail "GET /api/status returned $status"
	grep -q '"setupRequired":true' "$out" || fail "expected a fresh instance, got $(cat "$out")"

	status=$(api POST /api/setup '{"username":"admin","password":"smoke-test-password"}')
	[ "$status" = 201 ] || fail "POST /api/setup returned $status: $(cat "$out")"
	echo "ok: admin created"

	body=$(printf '{"domains":["%s"],"entrypointIds":[1],"upstreamScheme":"http","upstreamHost":"%s","upstreamPort":%s}' \
		"$DOMAIN" "$UPSTREAM_HOST" "$UPSTREAM_PORT")
	status=$(api POST /api/hosts "$body")
	[ "$status" = 201 ] || fail "POST /api/hosts returned $status: $(cat "$out")"
	sed -n 's/.*"id":\([0-9][0-9]*\).*/\1/p' "$out" | head -n 1 >"$STATE_DIR/host_id"
	[ -s "$STATE_DIR/host_id" ] || fail "no host id in $(cat "$out")"
	echo "ok: host $(cat "$STATE_DIR/host_id") created for $DOMAIN"

	wait_until "a request for $DOMAIN reaches the upstream through Traefik" reaches_upstream
	;;
routed)
	wait_until "a request for $DOMAIN reaches the upstream through Traefik" reaches_upstream
	;;
logs)
	status=$(api PUT /api/settings/logs '{"traefikLogLevel":"INFO","accessLog":true}')
	[ "$status" = 200 ] || fail "PUT /api/settings/logs returned $status: $(cat "$out")"
	echo "ok: access log on, level INFO"
	wait_until "the access log shows a request for $DOMAIN on the Logs API" access_logged
	wait_until "Traefik's own log is readable on the Logs API" traefik_logged
	;;
disable)
	id=$(cat "$STATE_DIR/host_id")
	body=$(printf '{"domains":["%s"],"entrypointIds":[1],"upstreamScheme":"http","upstreamHost":"%s","upstreamPort":%s,"enabled":false}' \
		"$DOMAIN" "$UPSTREAM_HOST" "$UPSTREAM_PORT")
	status=$(api PUT "/api/hosts/$id" "$body")
	[ "$status" = 200 ] || fail "PUT /api/hosts/$id returned $status: $(cat "$out")"
	echo "ok: host $id disabled"
	wait_until "a request for $DOMAIN gets 404 from Traefik" is_not_found
	;;
*)
	echo "usage: flow.sh create|routed|logs|disable" >&2
	exit 2
	;;
esac
