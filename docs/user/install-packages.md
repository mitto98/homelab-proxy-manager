# Install the .deb or .rpm package

The packages install the Panel and four systemd units. They do **not** contain Traefik,
and no distribution (Debian, Ubuntu, Fedora, EPEL) packages it either, so installing
Traefik is a step of its own (section 3). The package declares no dependency on it.

Supported systems: Debian 12 and later, Ubuntu 22.04 and later, Fedora (current),
AlmaLinux 9 and later and Rocky Linux 9 and later, all with systemd, on amd64 and
arm64.

> File names below contain `X.Y.Z`, the version of the release you install (for
> example `1.0.0`). A prerelease such as `X.Y.Z-rc.1` appears in package file names
> as `X.Y.Z.rc.1` (for example `homelab-proxy-manager_X.Y.Z.rc.1-1_amd64.deb`); inside
> the package its version is `X.Y.Z~rc.1`, which sorts before `X.Y.Z`. Copy the exact
> name from the release page.

## The quick way: one command

[`packaging/linux/install.sh`](https://github.com/mitto98/homelab-proxy-manager/blob/main/packaging/linux/install.sh)
does sections 1 to 4 in one run, as root, on a Debian, Ubuntu, Fedora, AlmaLinux or
Rocky Linux host or container (for example a Proxmox LXC container) with systemd:

```sh
curl -fsSL https://raw.githubusercontent.com/mitto98/homelab-proxy-manager/main/packaging/linux/install.sh | sh
```

It finds the newest release on GitHub (prereleases included), downloads the package and
`checksums.txt`, checks the package against the list (and the signature too, if cosign is
installed), installs it, installs the Traefik that the project tests after checking its
pinned sha256, and starts the services. Open `http://<this host>:81` afterwards.

Running a script from a pipe means trusting its source, so read it first; it is short:

```sh
curl -fsSL https://raw.githubusercontent.com/mitto98/homelab-proxy-manager/main/packaging/linux/install.sh -o install.sh
less install.sh
HPM_DRY_RUN=1 sh install.sh        # downloads and checks everything, installs nothing
sh install.sh
```

To install another release, set `HPM_VERSION` (`curl ... | HPM_VERSION=X.Y.Z sh`). The script
does not open ports and does not touch your data; on an existing installation it
[upgrades the Panel and Traefik](upgrading.md#the-quick-way-the-install-script) and keeps
your settings file. If the installed Panel unit cannot bind port 81 as a
normal user (packages released before the fix; see [troubleshooting](troubleshooting.md)),
it adds a systemd drop-in. The sections below are the same steps by hand.

## 1. Download and verify

Pick your architecture: `amd64` or `arm64` (Debian names), which are `x86_64` and
`aarch64` in rpm names. `uname -m` shows `x86_64` or `aarch64`.

```sh
# Debian, Ubuntu
curl -fLO https://github.com/mitto98/homelab-proxy-manager/releases/download/vX.Y.Z/homelab-proxy-manager_X.Y.Z-1_amd64.deb

# Fedora, AlmaLinux, Rocky Linux
curl -fLO https://github.com/mitto98/homelab-proxy-manager/releases/download/vX.Y.Z/homelab-proxy-manager-X.Y.Z-1.x86_64.rpm

# the signed checksums, for both
curl -fLO https://github.com/mitto98/homelab-proxy-manager/releases/download/vX.Y.Z/checksums.txt
curl -fLO https://github.com/mitto98/homelab-proxy-manager/releases/download/vX.Y.Z/checksums.txt.sigstore.json
```

The packages themselves are not GPG-signed (a hosted package repository and GPG signing
are future work). Their integrity is proven through `checksums.txt`, which is signed
with [cosign](https://docs.sigstore.dev/cosign/overview/). Verify both the signature
and the checksum before you install, with the commands in
[verifying releases](../verifying-releases.md):

```sh
cosign verify-blob \
  --certificate-identity 'https://github.com/mitto98/homelab-proxy-manager/.github/workflows/release.yml@refs/tags/vX.Y.Z' \
  --certificate-oidc-issuer 'https://token.actions.githubusercontent.com' \
  --bundle checksums.txt.sigstore.json checksums.txt
sha256sum --check --ignore-missing checksums.txt
```

The first command must print `Verified OK` and the second `OK` for your file.

## 2. Install the package

Debian and Ubuntu:

```sh
sudo dpkg -i homelab-proxy-manager_X.Y.Z-1_amd64.deb
```

Fedora, AlmaLinux and Rocky Linux:

```sh
sudo rpm -i --nosignature --define '_pkgverify_level none' homelab-proxy-manager-X.Y.Z-1.x86_64.rpm
```

The two extra options on rpm are needed because the rpm file carries no signature of
its own and current rpm versions (Fedora 45) refuse an unsigned package by default.
You verified the file in step 1, which is the check that matters. These are the
commands the project's install tests run on every supported system. `apt install ./file.deb`
and `dnf install ./file.rpm` have not been tested.

Installing:

- creates the system user and group `homelab-proxy-manager` (no login shell; its home
  is the data directory),
- installs `/usr/bin/homelab-proxy-manager`, four units in `/usr/lib/systemd/system/`
  and the settings file `/etc/homelab-proxy-manager/homelab-proxy-manager.env`,
- **enables** the Panel, Traefik and the path unit so they start at boot, but **starts
  nothing**: Traefik is not installed yet.

It prints the same instructions as section 3 and 4 and ships them in
`/usr/share/doc/homelab-proxy-manager/README.Traefik`.

## 3. Install Traefik

Traefik must be a v3 release. The project tests v3.7.19; other 3.x versions are
accepted, and the Panel warns (in its log and in the web interface) when the version
is outside 3.x. The default location is `/usr/local/bin/traefik`.

```sh
TRAEFIK_VERSION=3.7.19
ARCH=amd64            # or arm64
curl -fLO https://github.com/traefik/traefik/releases/download/v${TRAEFIK_VERSION}/traefik_v${TRAEFIK_VERSION}_linux_${ARCH}.tar.gz
```

Check the file. For v3.7.19 these are the sha256 values that the project pins in
`internal/traefiktest/pin.go` and tests against:

| File | sha256 |
|---|---|
| `traefik_v3.7.19_linux_amd64.tar.gz` | `97534a68335a087137d0f2adecefe37c8216ac10114dc7e5b510f2a8a12f89be` |
| `traefik_v3.7.19_linux_arm64.tar.gz` | `6d796c41b8d3c8c31bb2faf1bfff1b5fcf603676ad9a773b29ffa7efa678881a` |

```sh
echo "97534a68335a087137d0f2adecefe37c8216ac10114dc7e5b510f2a8a12f89be  traefik_v3.7.19_linux_amd64.tar.gz" | sha256sum -c -
```

For another version, compare with `traefik_v<version>_checksums.txt` on
[Traefik's release page](https://github.com/traefik/traefik/releases); that file sits
next to the tarball and detects a damaged download, not a replaced one. Then:

```sh
tar -xzf traefik_v${TRAEFIK_VERSION}_linux_${ARCH}.tar.gz traefik
sudo install -m 0755 traefik /usr/local/bin/traefik
/usr/local/bin/traefik version
```

**A different location.** If Traefik lives elsewhere, set `TRAEFIK_BIN` in the settings
file `/etc/homelab-proxy-manager/homelab-proxy-manager.env`:

```ini
TRAEFIK_BIN=/opt/traefik/traefik
```

The Traefik unit refuses to start with a clear message in the journal when
`$TRAEFIK_BIN` is missing or not executable. Do not give the binary
extra capabilities yourself: the unit grants it `CAP_NET_BIND_SERVICE`, which is what
lets it bind ports 80 and 443 without root.

On SELinux systems (Fedora, AlmaLinux, Rocky) a file copied to `/usr/local/bin` gets the
type `bin_t`, which services may execute. This has not been tested with SELinux
enforcing (see [troubleshooting](troubleshooting.md)).

## 4. Start

```sh
sudo systemctl start homelab-proxy-manager homelab-proxy-manager-traefik.path
```

The Panel starts and writes `/var/lib/homelab-proxy-manager/traefik.yml`. Traefik does
not start by itself the first time (the path unit only restarts a Traefik that is
already running), so start it once:

```sh
sudo systemctl start homelab-proxy-manager-traefik
```

From then on both start at boot, and every change you make in the Panel that alters
Traefik's static configuration (a certificate resolver, the DNS provider) restarts
Traefik through the path unit. Host changes need no restart; Traefik reloads them by
itself.

Open `http://<this host>:81` and create the administrator account
([first run](getting-started.md)). To look at the services:

```sh
systemctl status homelab-proxy-manager homelab-proxy-manager-traefik
journalctl -u homelab-proxy-manager -u homelab-proxy-manager-traefik -f
```

Traefik writes its own log and the access log to `/var/lib/homelab-proxy-manager/logs/`, not to the journal; read them on the Panel's **Logs** page. The log level and the access log are set under **Settings**.

## Settings file

`/etc/homelab-proxy-manager/homelab-proxy-manager.env` is read by the units as plain
`NAME=value` lines (no quoting, no `export`). After editing run
`sudo systemctl restart homelab-proxy-manager`.

| Variable | Default | Meaning |
|---|---|---|
| `HPM_DATA_DIR` | `/var/lib/homelab-proxy-manager` | Where the database, secret key, generated Traefik files and `acme.json` live. Change it only together with a systemd drop-in for the units (the unit's `StateDirectory=` creates the default). |
| `HPM_LISTEN` | `:81` | Address and port of the Panel. For example `127.0.0.1:81` to listen on the machine only. |
| `TRAEFIK_BIN` | `/usr/local/bin/traefik` | The Traefik binary. A newer one [downloaded by the Panel](upgrading.md#update-traefik-from-the-panel) runs instead. |

The file is kept on upgrade (see [upgrading](upgrading.md)). Ports 80 and 443 for the
sites are not set here; they are fixed.

## Remove

Debian and Ubuntu:

```sh
sudo dpkg -r homelab-proxy-manager     # keep the settings file
sudo dpkg -P homelab-proxy-manager     # purge: also removes /etc/homelab-proxy-manager
```

Fedora, AlmaLinux and Rocky Linux:

```sh
sudo rpm -e homelab-proxy-manager
```

Removal stops and disables the units and deletes the binary and the units. It **keeps**
`/var/lib/homelab-proxy-manager` (database, secret key, certificates) and the system
user. On rpm systems a settings file you edited is renamed to
`/etc/homelab-proxy-manager/homelab-proxy-manager.env.rpmsave`. To erase everything
afterwards: `sudo rm -rf /var/lib/homelab-proxy-manager` and `sudo userdel homelab-proxy-manager`.
Reinstalling later starts on the kept data. Traefik at `/usr/local/bin/traefik` is not
part of the package and stays.

## Licenses

`/usr/share/doc/homelab-proxy-manager/LICENSE` is the license of the Panel and
`/usr/share/doc/homelab-proxy-manager/THIRD-PARTY-NOTICES` lists the third-party software
inside the binary with its license texts. The same two files are in the `.tar.gz`
archives. Traefik is not part of the package; it comes from Traefik under Traefik's own
license (MIT).

## Next

- [First run and where things live](getting-started.md)
- [Backup and restore](backup-restore.md)
- [Upgrading](upgrading.md)
