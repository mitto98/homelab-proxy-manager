# Install with Docker Compose

The Docker image contains the Panel, a pinned Traefik and a small process supervisor
(s6-overlay). One container runs everything; one volume, `/data`, keeps everything
that must survive.

You need Docker with the Compose plugin and the ability to publish ports 80, 443 and
81 on the host (nothing else on the machine may use them).

## 1. The image tag

The image is published to the GitHub Container Registry as
`ghcr.io/mitto98/homelab-proxy-manager`. The newest version today is the release
candidate `0.0.1-rc.2` (tag `v0.0.1-rc.2` in git). A release `vX.Y.Z` has these image tags:

| Tag | Meaning |
|---|---|
| `X.Y.Z` | exactly that release; never changes |
| `X.Y` | the newest patch release of that minor version (stable releases only) |
| `latest` | the newest stable release |

A prerelease (`X.Y.Z-rc.1`) gets only its own tag and never moves `X.Y` or `latest`.
Use an exact tag, `X.Y.Z`, so an upgrade happens when you decide it. Everywhere below,
replace `X.Y.Z` with the release you install. To pin even more strongly, verify the
image and use its digest ([verifying releases](../verifying-releases.md)).

## 2. The compose file

Download the example that belongs to your release (replace `vX.Y.Z` with the release
tag, with the `v`):

```sh
curl -fLO https://raw.githubusercontent.com/mitto98/homelab-proxy-manager/vX.Y.Z/packaging/docker-compose.example.yml
mv docker-compose.example.yml compose.yaml
```

It contains this (comments trimmed):

```yaml
services:
  homelab-proxy-manager:
    image: ghcr.io/mitto98/homelab-proxy-manager:0.0.1-rc.2
    restart: unless-stopped
    ports:
      - "80:80"
      - "443:443"
      - "81:81"
    volumes:
      - hpm-data:/data

volumes:
  hpm-data:
```

The example already names `0.0.1-rc.2`, the newest release; for another release change the
`image:` line to `ghcr.io/mitto98/homelab-proxy-manager:X.Y.Z`. Then:

```sh
docker compose up -d
docker compose logs -f      # Ctrl-C to stop following
```

Open `http://<this host>:81`. The first visit asks you to create the administrator
account ([first run](getting-started.md)).

## What each part does

- **Ports 80 and 443** belong to Traefik: they serve the sites you create. Let's
  Encrypt must reach port 80 (HTTP-01 challenge) or 443 (TLS-ALPN-01 challenge) from
  the internet for those challenges; the DNS-01 challenge needs neither.
- **Port 81** is the Panel (web interface and API). It has a login but no TLS of its
  own. Do not expose it to the internet. To keep it on the machine, publish it as
  `"127.0.0.1:81:81"` and reach it through an SSH tunnel, or serve it through a Proxy
  Host with HTTPS (see [security notes](security.md)).
- **The ports inside the container are fixed** (80, 443, 81). To use other ports on the
  host, change only the left side, for example `"8080:80"`. Let's Encrypt's HTTP-01 and
  TLS-ALPN-01 challenges still arrive on port 80 and 443 of your public address, so a
  router has to forward those to the published ports.
- **The volume `/data`** holds the database, the secret key, the generated Traefik
  configuration and the issued certificates. A named volume (as above) is the simplest.
  You may use a directory instead (`./data:/data`): on every start the container hands
  it to the unprivileged user `hpm` (uid and gid 10001).
- **Processes** run as `hpm`, not as root. Traefik gets the single capability it needs to
  bind ports 80 and 443 (`cap_net_bind_service`, set on its binary).
- **Environment**: the image sets `HPM_DATA_DIR=/data`, `HPM_LISTEN=:81` and
  `HPM_TRAEFIK_CONTROLLER=s6`. You normally change none of them. The container's
  health check requests `http://127.0.0.1:81/api/status`, so keep the Panel on port 81
  inside the container.

Do not add `cap_drop: [ALL]` or `security_opt: ["no-new-privileges:true"]` to the
service. Traefik could then no longer bind ports 80 and 443 as a non-root user. If your
policy requires hardening, keep `NET_BIND_SERVICE` with `cap_add`; `no-new-privileges`
makes the file capability ineffective, so combine it only with published ports that
Traefik can bind without it. The reasons are in "Privileged ports without root" in
[development.md](../development.md).

## Proxying other containers

A Proxy Host needs an upstream host and port. For another container:

- Put it in the same Compose file (or attach the Panel's service to its network) and
  enter the **service name** and its internal port as upstream host and port. Names
  with underscores are accepted.
- Or use the Docker host's address and the port the other service publishes.

`127.0.0.1` inside the Panel's container means the container itself, not the Docker host.

## Logs, restart and stop

```sh
docker compose logs homelab-proxy-manager    # Panel and Traefik logs
docker compose restart                       # restarts both processes; sites are down briefly
docker compose down                          # removes the container, keeps the volume
```

`docker compose down -v` also deletes the volume, that is, **all your data and the
secret key**. Take a [backup](backup-restore.md) first.

## Licenses

The licenses of everything in the image are in `/usr/share/licenses/homelab-proxy-manager/`
inside the container: `LICENSE` (this project), `THIRD-PARTY-NOTICES` (the Panel's
dependencies) and `THIRD-PARTY-NOTICES.docker` (Traefik, s6-overlay and the Alpine base).
Read them with
`docker run --rm --entrypoint cat ghcr.io/mitto98/homelab-proxy-manager:X.Y.Z /usr/share/licenses/homelab-proxy-manager/THIRD-PARTY-NOTICES.docker`.
The license of each Alpine package is in the container's `/lib/apk/db/installed`.

## Next

- [First run and where things live](getting-started.md)
- [Backup and restore](backup-restore.md), also for Docker
- [Upgrading](upgrading.md)
