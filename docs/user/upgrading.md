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
shows administrators a notice with a link to the release notes. Nothing is installed
unless an administrator asks for it. A dismissed notice stays away, in that browser, until a newer version.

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

### The quick way: the install script

The [install script](install-packages.md#the-quick-way-one-command) also upgrades. Run it
again, as root:

```sh
curl -fsSL https://raw.githubusercontent.com/mitto98/homelab-proxy-manager/main/packaging/linux/install.sh | sh
```

It installs the newest release of the Panel (prereleases included; `HPM_VERSION` picks
another) and then looks at Traefik:

- An older Traefik is replaced with the version the project tests. The old binary stays
  beside it as `traefik.old`, and is put back if the new one does not stay up.
- The same version, or a newer v3, is left alone.
- A Traefik that [the Panel downloaded](#update-traefik-from-the-panel) is not touched, and
  keeps running while it is the newer of the two.

For a Traefik version of your choice, give the version and the sha256 of its
`linux_amd64` or `linux_arm64` tarball, from `traefik_v<version>_checksums.txt` on
[Traefik's release page](https://github.com/traefik/traefik/releases):

```sh
curl -fsSL https://raw.githubusercontent.com/mitto98/homelab-proxy-manager/main/packaging/linux/install.sh | TRAEFIK_VERSION=3.X.Y TRAEFIK_SHA256=... sh
```

### By hand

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

The package does not contain Traefik and does not upgrade it: see the next section.

## Traefik

**In Docker** there is nothing to do: Traefik is part of the image and is upgraded with
it ([Docker](#docker)). A newer Traefik arrives with a later release of the image.

**With the packages** there are three ways, and none needs an upgrade of the Panel at the
same time: [from the Panel](#update-traefik-from-the-panel), with the
[install script](#the-quick-way-the-install-script), which upgrades the Panel too, or
[by hand](#update-traefik-by-hand).

Any Traefik v3.x is accepted. The project tests one exact version per release, named in
[the install guide](install-packages.md#3-install-traefik), and that is the safest choice.
Outside 3.x (for example a future v4) the Panel logs a warning and shows a banner: it
"may work, but is untested". Read the
[release notes](https://github.com/traefik/traefik/releases) of the version you move to.

### Update Traefik from the Panel

When a newer Traefik 3.x is out, an administrator sees **Update Traefik** in the notice and
in **Settings**, **Updates**. The Panel downloads the release from GitHub, checks it
against Traefik's published sha256, runs it once to see that it works, and then restarts
Traefik with it. The proxied sites are interrupted for a few seconds.

- If the new version does not come up within a minute, the Panel returns to the previous
  one and says why.
- **Revert** in the same place goes back to the version that ran before the update, one
  step.
- The download is kept in `/var/lib/homelab-proxy-manager/traefik-bin/`.
  `/usr/local/bin/traefik` is not changed, and whichever of the two is newer runs. So a
  newer Traefik that you install by hand is used after the next restart.
- The button needs the daily check to be on. It is not available in Docker.
- To stop using the download altogether, empty the file that selects it and restart
  Traefik, which then runs `/usr/local/bin/traefik`:

```sh
sudo truncate -s 0 /var/lib/homelab-proxy-manager/traefik-bin/active
sudo systemctl restart homelab-proxy-manager-traefik
```

### Update Traefik by hand

1. Download the new version and its checksums, in an empty directory:

   ```sh
   TRAEFIK_VERSION=3.X.Y   # the new version, without "v"
   ARCH=amd64              # or arm64
   curl -fLO https://github.com/traefik/traefik/releases/download/v${TRAEFIK_VERSION}/traefik_v${TRAEFIK_VERSION}_linux_${ARCH}.tar.gz
   curl -fLO https://github.com/traefik/traefik/releases/download/v${TRAEFIK_VERSION}/traefik_v${TRAEFIK_VERSION}_checksums.txt
   ```

2. Check the file; this must print `OK`. For the version the project tests, compare with
   the sha256 in the install guide too.

   ```sh
   sha256sum --check --ignore-missing traefik_v${TRAEFIK_VERSION}_checksums.txt
   ```

3. Keep the old binary, put the new one in its place and restart Traefik. If `TRAEFIK_BIN`
   in the settings file names another path, use that instead of `/usr/local/bin/traefik`.
   Your sites are unreachable for the moment the restart takes.

   ```sh
   tar -xzf traefik_v${TRAEFIK_VERSION}_linux_${ARCH}.tar.gz traefik
   sudo cp -p /usr/local/bin/traefik /usr/local/bin/traefik.old
   sudo install -m 0755 traefik /usr/local/bin/traefik
   sudo systemctl restart homelab-proxy-manager-traefik
   ```

4. Check that it runs and that the version is the new one. The hosts should return to
   **active** in the Panel.

   ```sh
   systemctl status homelab-proxy-manager-traefik
   /usr/local/bin/traefik version
   ```

Your hosts, certificates and settings are not touched. If the new version does not work,
go back to the old one, then see [troubleshooting](troubleshooting.md):

```sh
sudo install -m 0755 /usr/local/bin/traefik.old /usr/local/bin/traefik
sudo systemctl restart homelab-proxy-manager-traefik
```

## Pre-releases

A release candidate (`X.Y.Z-rc.N`) is published as a GitHub prerelease. Its image carries
only its own tag, and `latest` and `X.Y` stay on the last stable release. The version
inside its packages is `X.Y.Z~rc.N` (the file names say `X.Y.Z.rc.N`), which sorts before
`X.Y.Z`, so the final release upgrades it normally.
