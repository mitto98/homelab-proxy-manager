# Security notes

## Who can reach what

- **The Panel (port 81) has a login but no TLS of its own, and it does not limit sign-in
  attempts.** Passwords and the session cookie cross the
  network in clear text if you open it over plain `http://`. Do not expose port 81 to the
  internet. Keep it on a trusted network, bind it to the machine
  (`HPM_LISTEN=127.0.0.1:81` for packages, `"127.0.0.1:81:81"` in the compose file) and use
  an SSH tunnel, or serve it through a Proxy Host with HTTPS and an
  [Access List](access-lists.md) that allows only your networks
  ([hosts](hosts.md#serving-the-panel-itself-on-a-domain)).
- **The session cookie** is `HttpOnly` and `SameSite=Lax`, and lasts 14 days. It is marked
  `Secure` only when the Panel itself is reached over TLS; the Panel has no TLS, so when it
  sits behind Traefik the cookie is not marked `Secure`. Browsers still send it only to
  the site that set it, but do not rely on the flag.
- **First-run setup is open to whoever reaches port 81 first.** Create the administrator
  immediately after installing.
- **Traefik's API** listens on `127.0.0.1:8899` only and is unauthenticated, so it must
  stay on loopback; the Panel declares that address explicitly. Do not publish port 8899.

## Secrets

- `secret.key` encrypts, with AES-256-GCM, the private keys of custom certificates and the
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
