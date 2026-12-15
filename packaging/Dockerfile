# The homelab-proxy-manager image: the Panel and a pinned Traefik, both
# supervised by s6-overlay, on Alpine.
#
#   docker build -f packaging/Dockerfile -t homelab-proxy-manager .
#
# The build context is the repository root. docs/development.md explains how to
# run and smoke-test the image and how to bump each pinned version below.
#
# Every base image is pinned by tag AND digest. The digest is what Docker
# resolves; the tag is there for people and for Dependabot-style tools. To bump
# one, look up the digest of the multi-arch index (not of one platform) and
# change the line.

# ---- Pins: the one place to change a version -------------------------------
# Traefik. Keep in step with internal/traefiktest/pin.go (CI checks this).
ARG TRAEFIK_IMAGE=traefik:v3.7.19@sha256:a6c0194dda77bcb804824580f36fa7edc56e315b1acfe933366c8b52844a78a4
ARG ALPINE_IMAGE=alpine:3.24@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
ARG NODE_IMAGE=node:22-bookworm-slim@sha256:be979e5523c76fa4d5ca4ebd3099078f220aa47ec39c48ad5b5df9314debd6eb
ARG GO_IMAGE=golang:1.26-alpine@sha256:ecb67f987aa1a57794c91d19ade7ae0209f2f0f5496aaef9e6ae85ddf92d02ab
# s6-overlay and the sha256 of each tarball of that release (taken from the
# release's *.sha256 files and checked against a second download).
ARG S6_OVERLAY_VERSION=3.2.3.2
ARG S6_OVERLAY_SHA256_NOARCH=5379750ed30a84bbd2e2dd74847ba6b5bd29cd0b2e3ea2ec58049b57eb2eda12
ARG S6_OVERLAY_SHA256_X86_64=e6befcc96a437a3831386ecfc51808c5d3e939dc5fe3c02ae9284599e8aa2408
ARG S6_OVERLAY_SHA256_AARCH64=b17f17a82e7a515c682a91edaf2ffdabb73f891981b6c1fd712115693a2f8b4c

# ---- Stage 1: the frontend --------------------------------------------------
# The output is plain files, so it is built once on the build machine whatever
# the target architecture is.
FROM --platform=$BUILDPLATFORM ${NODE_IMAGE} AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci --no-audit --no-fund
COPY web/ ./
# Type-checks, then writes web/dist, which the Go binary embeds.
RUN npm run build

# ---- Stage 2: the Panel binary ----------------------------------------------
# Cross-compiled on the build machine (CGO is off, SQLite is pure Go), so an
# arm64 image is not built under emulation.
FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS panel
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY migrations ./migrations
COPY web/embed.go ./web/embed.go
COPY --from=web /src/web/dist ./web/dist
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath \
      -ldflags "-s -w -X github.com/mitto98/homelab-proxy-manager/internal/version.Version=${VERSION}" \
      -o /out/homelab-proxy-manager ./cmd/homelab-proxy-manager

# ---- Stage 3: Traefik --------------------------------------------------------
# Only /usr/local/bin/traefik is taken from the official image.
FROM ${TRAEFIK_IMAGE} AS traefik

# ---- Stage 4: s6-overlay, downloaded and verified ----------------------------
FROM --platform=$BUILDPLATFORM ${ALPINE_IMAGE} AS s6
ARG TARGETARCH
ARG S6_OVERLAY_VERSION
ARG S6_OVERLAY_SHA256_NOARCH
ARG S6_OVERLAY_SHA256_X86_64
ARG S6_OVERLAY_SHA256_AARCH64
RUN apk add --no-cache xz
RUN set -eu; \
    case "${TARGETARCH}" in \
      amd64) arch=x86_64;  arch_sha256="${S6_OVERLAY_SHA256_X86_64}" ;; \
      arm64) arch=aarch64; arch_sha256="${S6_OVERLAY_SHA256_AARCH64}" ;; \
      *) echo "unsupported TARGETARCH: ${TARGETARCH}" >&2; exit 1 ;; \
    esac; \
    base="https://github.com/just-containers/s6-overlay/releases/download/v${S6_OVERLAY_VERSION}"; \
    wget -q -O /tmp/s6-noarch.tar.xz "${base}/s6-overlay-noarch.tar.xz"; \
    wget -q -O /tmp/s6-arch.tar.xz "${base}/s6-overlay-${arch}.tar.xz"; \
    echo "${S6_OVERLAY_SHA256_NOARCH}  /tmp/s6-noarch.tar.xz" | sha256sum -c -; \
    echo "${arch_sha256}  /tmp/s6-arch.tar.xz" | sha256sum -c -; \
    mkdir /out; \
    xz -dc /tmp/s6-noarch.tar.xz | tar -x -p -C /out; \
    xz -dc /tmp/s6-arch.tar.xz | tar -x -p -C /out

# ---- Final image -------------------------------------------------------------
FROM ${ALPINE_IMAGE}

# s6-overlay: init (/init), the s6 tools (/command) and its defaults.
COPY --from=s6 /out/ /

# libcap-setcap gives Traefik the right to bind ports 80 and 443 (below);
# libcap-getcap lets `docker exec <c> getcap /usr/local/bin/traefik` show it.
RUN apk add --no-cache libcap-setcap libcap-getcap

# One unprivileged user for both services. A fixed id lets someone chown a bind
# mount to match. The home directory is the data volume.
RUN addgroup -S -g 10001 hpm \
    && adduser -S -D -H -u 10001 -G hpm -h /data -s /sbin/nologin hpm \
    && mkdir /data \
    && chown hpm:hpm /data

COPY --from=traefik /usr/local/bin/traefik /usr/local/bin/traefik
COPY --from=panel /out/homelab-proxy-manager /usr/local/bin/homelab-proxy-manager

# Privileged ports without root: grant Traefik, and only Traefik, the one
# capability it needs. File capabilities are applied when the binary is exec'd,
# so they survive the switch to uid 10001 that s6-setuidgid makes. This needs the
# container's bounding set to contain NET_BIND_SERVICE, which Docker's default
# does; a container started with `cap_drop: ALL` or `no-new-privileges` cannot
# exec the binary (docs/development.md covers the options).
RUN setcap cap_net_bind_service=+ep /usr/local/bin/traefik \
    && getcap /usr/local/bin/traefik

# The s6-rc service definitions and the oneshot script (packaging/rootfs).
COPY packaging/rootfs/ /
# The licenses of everything in the image: the project's own, the Panel's
# dependencies, and what only the image has (Traefik, s6-overlay, Alpine). Both
# notice files are generated by `go run ./scripts/notices` and checked in CI.
COPY LICENSE THIRD-PARTY-NOTICES packaging/THIRD-PARTY-NOTICES.docker /usr/share/licenses/homelab-proxy-manager/
RUN chmod 0755 /etc/s6-overlay/scripts/init-data \
      /etc/s6-overlay/s6-rc.d/traefik/run \
      /etc/s6-overlay/s6-rc.d/panel/run

# S6_KEEP_ENV=1: services see the container's environment (HPM_*), not only
# what `with-contenv` would pass on.
# S6_BEHAVIOUR_IF_STAGE2_FAILS=2: if a service definition is broken, stop the
# container instead of running a half-started one.
ENV S6_KEEP_ENV=1 \
    S6_BEHAVIOUR_IF_STAGE2_FAILS=2 \
    PATH=/command:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin \
    HPM_DATA_DIR=/data \
    HPM_LISTEN=:81 \
    HPM_TRAEFIK_CONTROLLER=s6

# Everything that must survive: panel.db, secret.key, traefik.yml, dynamic/ and
# acme.json. A copy of this volume is a complete backup.
VOLUME /data
EXPOSE 80 443 81

# busybox wget exits non-zero on an HTTP error status. /api/status is public.
HEALTHCHECK --interval=15s --timeout=5s --start-period=30s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:81/api/status || exit 1

ENTRYPOINT ["/init"]
