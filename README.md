# homelab-proxy-manager

A web panel for [Traefik](https://traefik.io/), in the spirit of Nginx Proxy Manager.
You describe your sites in a browser; the Panel writes the Traefik configuration and
keeps it up to date. Traefik does the routing, SQLite stores the state, and the whole
thing is one small Go binary with the web interface built in.

> **Status: release candidate.** The newest published version is
> [`0.0.2-rc.2`](https://github.com/mitto98/homelab-proxy-manager/releases/tag/v0.0.2-rc.2),
> a GitHub prerelease. There is no stable release yet, so the Docker tag `latest` does
> not exist: use an exact tag such as `0.0.2-rc.2`. In the guides, `X.Y.Z` stands for
> the version you install (for now `0.0.2-rc.2`, and `v0.0.2-rc.2` where the guide
> says `vX.Y.Z`).

![Proxy Hosts page of the Panel](docs/images/hosts.png)

## What it does

- **Proxy Hosts**: forward one or more domain names to an upstream service
  (`http` or `https`, any host and port), with an on/off switch and a live status.
- **Redirection Hosts**: send visitors of a domain to another URL (301 or 302),
  optionally keeping the path.
- **HTTPS**: free certificates from Let's Encrypt over the HTTP-01, TLS-ALPN-01 or
  DNS-01 challenge (DNS-01 also gives wildcard certificates), or your own
  certificate and key. Force HTTPS and HSTS per host.
- **Your own certificate authority**: create a CA in the Panel, or upload one, and sign
  certificates for names that only exist on your network (`nas.home.lan`).
- **Access Lists**: restrict a Proxy Host to given networks, to users with a
  password (basic authentication), or both.
- **Users with roles**: `admin` can change everything, `viewer` can only look.
- **Update notices** when a newer version of the Panel or of Traefik is released (can be
  turned off), and on the Linux packages a button that updates Traefik, with a way back.
- **Backup and restore** from the command line.
- Routing keeps working while the Panel is stopped or crashed: Traefik runs as its
  own process and reads the files the Panel wrote.

Not in version 1: TCP/UDP streams, load balancing across several upstreams,
free-form per-host configuration, single sign-on, API tokens. See
[the architecture](docs/architecture.md), section 1, for the full list.

## Install

Pick the channel that fits the machine. All three need ports 80 and 443 for the sites
you proxy and port 81 for the Panel.

| Channel | Guide | Traefik |
|---|---|---|
| Docker Compose (the Docker image) | [docs/user/install-docker.md](docs/user/install-docker.md) | included in the image |
| `.deb` (Debian, Ubuntu) | [docs/user/install-packages.md](docs/user/install-packages.md) | you install it |
| `.rpm` (Fedora, AlmaLinux, Rocky Linux) | [docs/user/install-packages.md](docs/user/install-packages.md) | you install it |

### Docker Compose in short

```sh
curl -fLO https://raw.githubusercontent.com/mitto98/homelab-proxy-manager/vX.Y.Z/packaging/docker-compose.example.yml
mv docker-compose.example.yml compose.yaml
# edit compose.yaml: set the image tag to X.Y.Z (see the Docker guide)
docker compose up -d
```

Then open `http://<this host>:81` and create the administrator account. The
[Docker guide](docs/user/install-docker.md) explains each line, including the
placeholder `X.Y.Z`.

### Packages in short: one command

On a Debian, Ubuntu, Fedora, AlmaLinux or Rocky Linux host or container with systemd
(for example a Proxmox LXC container), as root:

```sh
curl -fsSL https://raw.githubusercontent.com/mitto98/homelab-proxy-manager/main/packaging/linux/install.sh | sh
```

It installs the newest release and the tested Traefik, checking both against their
checksums, and starts the services. Read the script first if you like; the
[package guide](docs/user/install-packages.md) explains it and has every step by hand,
and [docs/verifying-releases.md](docs/verifying-releases.md) shows how to check the
signature of a release.

### Supported systems

| | |
|---|---|
| Docker image | `linux/amd64` and `linux/arm64` |
| `.deb` | Debian 12 and later, Ubuntu 22.04 and later, with systemd |
| `.rpm` | Fedora (current), AlmaLinux 9 and later, Rocky Linux 9 and later, with systemd |
| Architectures | amd64 and arm64 |
| Traefik | any v3.x; the tested version is v3.7.19 |

The packages are tested by installing, upgrading and removing them on Debian 12,
Ubuntu 22.04, AlmaLinux 9, Rocky Linux 9 and Fedora 45 on both architectures. SELinux
confinement has not been tested (see [troubleshooting](docs/user/troubleshooting.md)).

## Using the Panel

1. [First run and where things live](docs/user/getting-started.md): the setup page,
   ports, data directories, what upgrades and removal keep.
2. [Proxy Hosts and Redirection Hosts](docs/user/hosts.md)
3. [HTTPS: Let's Encrypt, DNS challenge and custom certificates](docs/user/https.md)
4. [Access Lists](docs/user/access-lists.md)
5. [Users, roles and Settings](docs/user/users-and-settings.md)
6. [Backup and restore](docs/user/backup-restore.md)
7. [Upgrading](docs/user/upgrading.md)
8. [Verifying releases](docs/verifying-releases.md)
9. [Troubleshooting](docs/user/troubleshooting.md)
10. [Security notes](docs/user/security.md)

## Documentation for developers

These are for people who change the code, not for people who run it:

- [CONTRIBUTING.md](CONTRIBUTING.md): how to contribute.
- [docs/development.md](docs/development.md): building, testing, the Docker image,
  the release pipeline, the packages.
- [docs/architecture.md](docs/architecture.md): the design and the decisions behind it.
- [GLOSSARY.md](GLOSSARY.md): the vocabulary (Panel, Proxy Engine, Proxy Host, ...).

## License and contributions

homelab-proxy-manager is free software under the [MIT License](LICENSE). By contributing
you agree that your contribution is released under the same license.

Traefik is a separate program under its own license (MIT) and is not part of this
project's source; the Docker image contains an unmodified Traefik binary.

The program contains third-party software (Go modules and the web interface's JavaScript
packages), and the Docker image more (Traefik, s6-overlay, Alpine Linux). Their licenses
are in [THIRD-PARTY-NOTICES](THIRD-PARTY-NOTICES) and, for the image,
[packaging/THIRD-PARTY-NOTICES.docker](packaging/THIRD-PARTY-NOTICES.docker); every
release archive, package and image carries them next to `LICENSE`.
