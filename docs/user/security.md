# Security notes

## Who can reach what

- **The Panel (port 81) has a login but no TLS of its own.** Passwords and the session
  cookie cross the network in clear text if you open it over plain `http://`. Do not
  expose port 81 to the internet. Keep it on a trusted network, bind it to the machine
  (`HPM_LISTEN=127.0.0.1:81` for packages, `"127.0.0.1:81:81"` in the compose file) and use
  an SSH tunnel, or serve it through a Proxy Host with HTTPS and an
  [Access List](access-lists.md) that allows only your networks
  ([hosts](hosts.md#serving-the-panel-itself-on-a-domain)).
- **The session cookie** is `HttpOnly` and `SameSite=Lax`, and lasts 14 days. It is marked
  `Secure` when the request arrived over HTTPS: either the Panel itself saw TLS, or a
  proxy on the same machine (Traefik, connecting from `127.0.0.1` or `::1`) sent
  `X-Forwarded-Proto: https`. Over plain `http://` it is not `Secure`, so the Panel still
  works without TLS.
- **Which proxy is trusted.** Only a connection from a loopback address. The Panel
  ignores `X-Forwarded-Proto` and `X-Forwarded-For` from any other address, because
  anyone can send those headers. In the standard install Traefik and the Panel share a
  machine (or a container) and talk over loopback, so this works with no setting. If
  Traefik reaches the Panel from another address (a separate Docker container, another
  host), the cookie is not marked `Secure` and all sign-in failures are counted against
  that one address; nothing is weakened, but put the Panel and Traefik on loopback to
  get the `Secure` flag.
- **Failed sign-ins are limited.** After 5 failed attempts for a username (any case),
  that username is locked for 15 minutes, from every address, and after 20 failed
  attempts from one client address (as the trusted proxy reports it, otherwise the
  connecting address) that address is locked for 15 minutes. While locked, the Panel
  answers `429 Too Many Requests` with a `Retry-After` header, even for the correct
  password. Failures older than 15 minutes are forgotten, and a successful sign-in
  resets the username's count. Unknown usernames are counted the same way, so the limit
  does not show which usernames exist. The counters live in memory only: restarting the
  Panel clears them. A side effect: someone who keeps failing as `admin` can keep the
  real admin locked out; restarting the Panel clears the lock, and an Access List in
  front of the Panel avoids it.
- **Unknown domains.** An entrypoint can forward requests for unknown domains, or pass their TLS connections, to a service
  ([hosts](hosts.md#requests-for-unknown-domains)). No Access List applies, so choose one
  that may be seen by everybody who reaches the entrypoint. The fallback page is served by
  the Panel, but Traefik replaces the path of those requests, so the login and the API
  cannot be reached that way.
- **First-run setup is open to whoever reaches port 81 first.** Create the administrator
  immediately after installing.
- **Traefik's API** listens on `127.0.0.1:8899` only and is unauthenticated, so it must
  stay on loopback; the Panel declares that address explicitly. Do not publish port 8899.

## Secrets

- `secret.key` encrypts, with AES-256-GCM, the private keys of custom certificates and certificate authorities and the
  DNS provider credentials stored in the database. It is created with mode 0600 on first
  start and never regenerated. **A backup contains it**, so a backup is as sensitive as
  the key ([backup and restore](backup-restore.md)). Losing it makes the encrypted secrets
  unrecoverable.
- Key rotation is not part of version 1.
- User passwords and Access List passwords are stored as bcrypt hashes, never encrypted
  and never returned by the API. Passwords have at least 12 characters.
- Traefik needs the plaintext of what it uses: DNS credentials sit in `traefik.env` (mode
  0600) and custom certificate keys of enabled hosts in `certs/` (directory 0700, files
  0600), both in the data directory. Whoever can read the data directory can read them,
  so keep it readable by the service user only (packages: mode 0750, owned by
  `homelab-proxy-manager`; Docker: the volume).
- Values saved in the DNS provider form are write-only in the interface and the API.
- Anyone who can read `panel.db` together with `secret.key` has everything, so protect
  disk images and snapshots of the volume as you would the backup.

## Processes and privileges

- **Docker**: the Panel and Traefik run as the unprivileged user `hpm` (uid 10001).
  Traefik can bind ports 80 and 443 through one file capability
  (`cap_net_bind_service`). The container's init (s6-overlay) runs as root, and the Panel
  user may restart only the Traefik service of the container.
- **Packages**: both run as the system user `homelab-proxy-manager`; Traefik gets
  `CAP_NET_BIND_SERVICE` through systemd's ambient capabilities and nothing else, with
  `NoNewPrivileges`, a private `/tmp`, read-only `/usr` and `/etc` (`ProtectSystem=full`)
  and no access to `/home`. The Panel needs no privileges: Traefik is restarted by a
  systemd path unit.
- A Panel crash does not stop routing; Traefik keeps serving the last configuration.

## Things the Panel does for you

- Domain names, upstreams, redirect targets and usernames are validated, and strings
  containing `{{` are refused everywhere they would reach Traefik's configuration,
  because Traefik would treat them as templates.
- State-changing API calls must be JSON and cookies are `SameSite=Lax`, which blocks
  cross-site form posts.
- Roles are enforced on the server for every call ([users](users-and-settings.md)).
- Uploaded private keys must be unencrypted PEM and match the certificate; nothing is
  stored if they do not.

## Connections the Panel makes

The daily [update check](upgrading.md#knowing-when-there-is-something-new) reads two public
release lists from `api.github.com`. The request carries no version, identifier or other
data about your installation, but GitHub sees your public IP address and the name
`homelab-proxy-manager`. Turn it off in **Settings**, **Updates**. If the machine is
offline, the check fails quietly and tries again an hour later.

[Updating Traefik from the Panel](upgrading.md#update-traefik-from-the-panel) downloads the
release from `github.com`, only when an administrator starts it. Traefik does not sign its
releases: the sha256 the Panel checks comes from the same place as the download, so it
detects a damaged file, not a compromised release. The new binary runs as the same
unprivileged user as before.

## Things you must do

- Use HTTPS on every host that has an Access List with users (basic authentication sends
  the password with each request).
- Keep Docker and the host updated, and [upgrade](upgrading.md) the Panel and Traefik.
  Verify what you download ([verifying releases](../verifying-releases.md)).
- Keep your DNS API token as narrow as the provider allows (only TXT records of one zone).
- Remember that HSTS cannot be undone quickly: browsers remember it for a year.

## Not covered in version 1

No two-factor login, single sign-on, API tokens, audit log, per-object permissions or
password reset by email. See [the architecture](../architecture.md), section 1.
