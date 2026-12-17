# Users, roles and Settings

## Roles

| Role | Can |
|---|---|
| **admin** | everything: hosts, certificates, resolvers, Access Lists, users, the DNS provider |
| **viewer** | look at everything (hosts, status, certificates, Access Lists, settings) and change nothing. Forms open read-only. Cannot see the Users page |

Every signed-in user can change their own password. The first account, created in the
[setup](getting-started.md), is an admin. Roles are enforced by the server, not only by
the interface: a viewer who calls the API directly is refused with `403`.

## The Users page (admins)

![The Users page](../images/users.png)


**Users**, **Add User**:

- **Username**: 1 to 64 characters, trimmed, unique ignoring case. It **cannot be
  changed** later.
- **Role**: Viewer (read only) or Admin.
- **Password**: at least 12 characters and at most 72 bytes (counted in bytes, a limit of
  the hashing method; a longer one is refused, never cut). There is **no email reset**:
  an admin sets a new password and tells the user.

Editing a user changes the role and, if you type one, the password. Setting a new password
signs that user out of every device. Deleting a user signs them out everywhere too.

Rules that protect you from locking yourself out:

- The **last admin** can be neither deleted nor demoted, not even by themselves.
- When you change **your own** password (**Change password** in the sidebar, which asks
  for the current one) or edit your own account, your other sessions end and the current
  one stays signed in.

A password set under an older rule still signs in: the length rule applies when a password
is set, never at sign-in. Sessions last 14 days.

## Settings: the DNS challenge provider

![The Settings page](../images/settings.png)


The DNS provider is the first section of **Settings**: the provider whose API Traefik uses to
prove domain ownership for wildcard certificates. It is described in
[HTTPS](https.md#wildcards-and-the-dns-challenge). Only admins can change it; viewers
see which provider and which variable names are set, never a value.

If it says "The saved credentials cannot be read (the secret key changed)", the
`secret.key` of this installation is not the one that encrypted them: enter the values
again, or put the right key back ([backup and restore](backup-restore.md)).

## Settings: Traefik's log and the access log

![The Traefik log and Access log sections of Settings](../images/settings-logs.png)

Two more sections, each with its own **Save**:

- **Traefik log**: how much Traefik records about itself (configuration, certificates,
  errors). `ERROR` is the default; `WARN`, `INFO` and `DEBUG` add more, and `DEBUG` is
  verbose.
- **Access log**: on or off (off by default). When on, Traefik writes one line per
  request it routes: client address, request, status, size and the router that served it.

Saving either one restarts Traefik, which takes a second or two. Only admins can change
them. The logs themselves are on the **Logs** page ([troubleshooting](troubleshooting.md#reading-traefiks-logs)).

## Where other settings are

| What | Where |
|---|---|
| Default Let's Encrypt email and default resolver | **Certificates**, **Resolvers**, the Defaults card |
| Where the Panel listens, the data directory, the Traefik binary | the environment: `HPM_LISTEN`, `HPM_DATA_DIR`, `TRAEFIK_BIN` ([packages](install-packages.md#settings-file), [Docker](install-docker.md)) |
| Ports 80 and 443 | fixed in version 1 |
