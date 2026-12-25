# First run and where things live

## Create the administrator

Open the Panel at `http://<this host>:81`. While no user exists, every page sends you
to the setup page ("Welcome, create the first administrator account to get started").
Enter a username, a password (at least 12 characters) and the confirmation. That account
is an **admin** and you are signed in at once.

Until you finish this step, anyone who can reach port 81 can create the administrator.
Do the setup straight after installing, from a machine you trust.

The setup page is available only once: after the first user exists, the Panel answers
the setup request with an error and every visitor must sign in. Sessions last 14 days.

![The first-run setup page](../images/setup.png)


## What you see

The sidebar lists:

| Page | What it is for |
|---|---|
| Proxy Hosts | domains forwarded to an upstream ([guide](hosts.md)) |
| Redirection Hosts | domains redirected to another URL ([guide](hosts.md)) |
| Certificates | Let's Encrypt resolvers, your own certificates and the issued ones ([guide](https.md)) |
| Access Lists | who may reach a host ([guide](access-lists.md)) |
| Users | accounts and roles; only admins see it ([guide](users-and-settings.md)) |
| Settings | the DNS challenge provider ([guide](users-and-settings.md)) |

The bottom of the sidebar has a theme switch (system, light, dark) and, next to your
username, icons for **Change password** and **Sign out**. A banner appears when something needs attention, for
example when Traefik cannot be reached or runs a version outside 3.x.

![The Proxy Hosts page with a few sites](../images/hosts.png)


## A first site in five steps

1. **Proxy Hosts**, then **Add Proxy Host**. Enter the domain name (for example
   `app.example.com`), the scheme, the upstream host and its port.
2. Leave Enabled on and save. The host appears in the table with a status.
3. Point the domain's DNS record at this machine.
4. For HTTPS, create a resolver first (**Certificates**, **Resolvers**) and choose it in
   the host's **Certificate** field ([HTTPS guide](https.md)).
5. Open `http://app.example.com` (or `https://`).

Traefik applies a host change within moments and without a restart.

## Ports

| Port | Used by | Notes |
|---|---|---|
| 80 | Traefik | HTTP for your sites; the HTTP-01 challenge arrives here |
| 443 | Traefik | HTTPS for your sites; the TLS-ALPN-01 challenge arrives here |
| 81 | the Panel | web interface and API; login, but no TLS |

Traefik's own API listens on `127.0.0.1:8899` only (not reachable from the network). Make
sure nothing else on the machine uses 8899. Ports 80, 443 and 8899 are not configurable
in version 1. The Panel's port is `HPM_LISTEN` (default `:81`); in Docker, change the
published port instead.

## Where the data lives

| | Docker | Packages |
|---|---|---|
| Data directory (`HPM_DATA_DIR`) | `/data` (the volume) | `/var/lib/homelab-proxy-manager` |
| Owner | `hpm` (uid 10001) | `homelab-proxy-manager` |
| Settings | environment of the container | `/etc/homelab-proxy-manager/homelab-proxy-manager.env` |

Inside the data directory:

| File | What it is | Needed in a backup? |
|---|---|---|
| `panel.db` | the database: hosts, users, resolvers, Access Lists, encrypted secrets. **The only source of truth.** | yes |
| `secret.key` | 32 random bytes that encrypt custom-certificate private keys and DNS credentials | **yes, and keep it safe** |
| `acme.json` | certificates issued by Let's Encrypt (written by Traefik) | yes (avoids re-issuing) |
| `traefik.yml`, `traefik.env`, `dynamic/panel.yml`, `certs/` | generated Traefik files | no, regenerated at every Panel start |
| `panel.lock` | makes sure only one Panel uses the directory | no |

The generated files are disposable: edit hosts in the Panel, never in these files. The
Panel rewrites them from the database when it starts, and `dynamic/` must not contain
any file besides `panel.yml` that you put there (a malformed one stops Traefik from
applying later changes; the Panel shows a warning when it finds one).

## What upgrades and removal keep

| Action | Docker | Packages |
|---|---|---|
| Upgrade (new image or package) | the volume is kept; the database is migrated when the new Panel starts | data kept; your settings file is kept; running units restart on the new binary |
| Remove (`docker compose down`, `dpkg -r`, `rpm -e`) | the volume is kept (`down -v` deletes it) | `/var/lib/homelab-proxy-manager` and the system user are kept; units and binary are removed |
| Purge (`dpkg -P`) | not applicable | also removes `/etc/homelab-proxy-manager`; data and user are still kept |

Details: [upgrading](upgrading.md) and the removal sections of the install guides.

## If you lose the secret key

`secret.key` is created on the first start and never regenerated. If it is lost or
replaced, the Panel still works, but **custom certificate private keys and the DNS
provider credentials can no longer be decrypted**: the affected hosts are served
Traefik's default certificate until you upload the certificate again, and the Settings
page asks you to enter the DNS credentials again. A damaged key file (wrong size) stops
the Panel from starting with an error that says to restore it from a backup. Back it up
([backup and restore](backup-restore.md)).
