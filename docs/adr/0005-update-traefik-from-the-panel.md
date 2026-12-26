# The Panel can update Traefik on package installs

An admin can press **Update Traefik** and the Panel downloads the newest Traefik 3.x, checks it, switches to it and restarts Traefik. This replaces the part of ADR 0004 that says the Panel does not update anything. The Panel itself, and Traefik in the Docker image, are still upgraded from outside.

The Panel's user cannot write `/usr/local/bin/traefik`, and it should stay that way. So downloads go to `traefik-bin/` in the data directory, and the Traefik unit starts `homelab-proxy-manager run-traefik`, which picks the newer of the installed and the downloaded binary and replaces itself with it. The restart uses the existing path unit: the Panel replaces `traefik.yml` with the same content, as in ADR 0003. Nothing gains a privilege.

If the new version does not answer on Traefik's API within a minute, the Panel switches back. The progress is written to disk first, so a Panel that restarts halfway finishes the job.

## Trust

Traefik signs nothing. The sha256 comes from the same GitHub release as the tarball, so it detects corruption, not a compromised release. The alternative, installing only versions whose hash is built into the Panel, would delay each Traefik security fix until the next Panel release. We chose the newest 3.x and an admin's click over that delay.

## Consequences

- Starting Traefik now needs the Panel's binary, though not a running Panel. `run-traefik` opens no database and falls back to the installed binary whenever anything about the download is wrong.
- A process that takes over the Panel's user could already change Traefik's configuration; now it can also change the Traefik binary that runs, as that same user.
- Up to three extra binaries (about 200 MB each) stay in the data directory. They are not part of a backup.
- The data directory must allow execution. On a `noexec` mount the check before the switch fails and nothing changes.

## Considered

- **A root helper that replaces `/usr/local/bin/traefik`.** One binary in one place, but a root service that installs what an unprivileged user asks for.
- **Docker too.** The image is a tested pair of Panel and Traefik; pulling an image is already the way to upgrade it.
- **Automatic updates.** An unattended restart of the proxy, with unsigned downloads.
- **A path unit that also watches `traefik-bin/active`.** That file is missing until the first update. While a watched path is missing, systemd re-arms all watches of the unit on every new file in the data directory, and it then missed every rename of `traefik.yml` in our tests (systemd 252 on Debian 12 and AlmaLinux 9).
