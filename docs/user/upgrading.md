# Upgrading

Take a [backup](backup-restore.md) first, and read the release notes of the version you
move to. Database migrations run automatically when the new Panel starts; they are never
run by package scripts. **Downgrading is not supported**: a database that a newer Panel
migrated may not work with an older one. To go back, restore the backup you took before
the upgrade into the older version.

The installed version: `homelab-proxy-manager version` (in Docker:
`docker compose exec homelab-proxy-manager homelab-proxy-manager version`).

## Knowing when there is something new

Once a day the Panel asks GitHub which versions of itself and of Traefik are released, and
shows administrators a notice with a link to the release notes. It never downloads or
installs anything. A dismissed notice stays away, in that browser, until a newer version.

- Stable installations hear about stable releases only; a pre-release also hears about
  newer pre-releases.
- Only Traefik v3.x versions are announced.
- In Docker, Traefik is part of the image, so its newer versions are listed in
  **Settings**, **Updates**, without a notice.

An administrator turns the check off in **Settings**, **Updates**. See
[what it sends](security.md#connections-the-panel-makes).

## Docker

Change the tag in `compose.yaml` (`ghcr.io/mitto98/homelab-proxy-manager:X.Y.Z`, where
`X.Y.Z` is the new release), then:

```sh
docker compose pull
docker compose up -d
docker compose logs --tail 50 homelab-proxy-manager
```

The volume `/data` is kept. The new image brings its own Traefik (the project pins and
tests one Traefik version per release), so you do not upgrade Traefik separately. At
start the Panel rewrites every generated file from its database; if Traefik's static
configuration changed, it restarts Traefik.

If you use `latest` or `X.Y`, `docker compose pull` fetches the newest release of that
tag. An exact tag makes the moment of upgrade your decision, which is why the guide
recommends it. To check a new image first, see [verifying releases](../verifying-releases.md).

## Packages

Verify the new package like the first one, then install it over the old one:

```sh
# Debian, Ubuntu
sudo dpkg --force-confold -i homelab-proxy-manager_X.Y.Z-1_amd64.deb

# Fedora, AlmaLinux, Rocky Linux
sudo rpm -U --nosignature --define '_pkgverify_level none' homelab-proxy-manager-X.Y.Z-1.x86_64.rpm
```

What happens:

- The binary and the units are replaced, the system user, the data directory and the
  secret key are untouched.
- The **settings file** `/etc/homelab-proxy-manager/homelab-proxy-manager.env` keeps your
  edits. If the new version ships a different default file, the new one is written
  beside yours as `homelab-proxy-manager.env.dpkg-dist` (deb) or
  `homelab-proxy-manager.env.rpmnew` (rpm); nothing reads those files. Compare and copy
  any new setting you want. Without `--force-confold`, dpkg asks what to do with the
  changed file and fails when it has no terminal, so use the option in scripts.
- Units that were running are restarted (`try-restart`) on the new version; stopped ones
  stay stopped. First installs do not start anything; upgrades do.

**Traefik is not part of the package**, so upgrading it is separate. Download the new
release as in [the install guide](install-packages.md#3-install-traefik), replace
`/usr/local/bin/traefik` (or the file `TRAEFIK_BIN` names) and restart it:

```sh
sudo install -m 0755 traefik /usr/local/bin/traefik
sudo systemctl restart homelab-proxy-manager-traefik
```

Any Traefik v3.x is accepted. The project tests one exact version per release; the
Panel logs a warning and shows a banner when Traefik is outside 3.x (for example a future
v4), where it "may work, but is untested".

## Pre-releases

A release candidate (`X.Y.Z-rc.N`) is published as a GitHub prerelease. Its image carries
only its own tag, and `latest` and `X.Y` stay on the last stable release. The version
inside its packages is `X.Y.Z~rc.N` (the file names say `X.Y.Z.rc.N`), which sorts before
`X.Y.Z`, so the final release upgrades it normally.
