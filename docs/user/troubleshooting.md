# Troubleshooting

Where to look first:

| | Docker | Packages |
|---|---|---|
| Logs of the Panel | `docker compose logs homelab-proxy-manager` | `journalctl -u homelab-proxy-manager` |
| Logs of Traefik | The **Logs** page (admins), or `/data/logs/traefik.log` and `access.log` | The **Logs** page (admins), or `/var/lib/homelab-proxy-manager/logs/` |
| Status | `docker compose ps` (health check) | `systemctl status homelab-proxy-manager homelab-proxy-manager-traefik homelab-proxy-manager-traefik.path` |
| Panel answers? | `curl http://<host>:81/api/status` | same; it prints `{"setupRequired":...,"version":"..."}` |

## The Panel does not start

| Message | Cause and fix |
|---|---|
| `data directory is locked by another process: another Panel (or a restore) is using ...` | A second Panel, or a restore, uses the same data directory. Stop the other one. |
| `secret.key ... must be exactly 32 bytes; refusing to start. Restore it from a backup; do not delete it` | The key file is damaged or truncated. Restore it from a [backup](backup-restore.md). Deleting it would orphan every stored secret. |
| `secrets: cannot read .../secret.key` or a permission error on the data directory | The service user cannot read or write the data directory. Packages: the directory must be owned by `homelab-proxy-manager`; Docker: the container re-owns `/data` to uid 10001 on start; check its log for `init-data: warning`. |
| `listen tcp :81: bind: address already in use` | Something else uses port 81. Packages: set another `HPM_LISTEN` in the settings file. Docker: publish a different host port. |
| `listen tcp :81: bind: permission denied` | The service user may not bind a port below 1024. Packages released after `0.0.2-rc.1` grant `CAP_NET_BIND_SERVICE` in the unit; with `0.0.2-rc.1` or older add a systemd drop-in with `[Service]` and `AmbientCapabilities=CAP_NET_BIND_SERVICE` (`systemctl edit homelab-proxy-manager`), or set `HPM_LISTEN=:8081` in the settings file. |
| `write Traefik config: ...` | The Panel could not write its generated files (read-only or full disk, wrong owner). It refuses to serve a state it could not publish. |
| `unknown HPM_TRAEFIK_CONTROLLER "...": supported values are "none" and "s6"` | The variable has another value. Remove it (packages) or leave it at `s6` (Docker). |

## Traefik does not start

- **Packages: `homelab-proxy-manager-traefik` is "inactive" or "skipped" after boot.**
  Normal until the Panel has written `/var/lib/homelab-proxy-manager/traefik.yml`. Start
  the Panel, then `sudo systemctl start homelab-proxy-manager-traefik`.
- **"Traefik not found or not executable at /usr/local/bin/traefik"** in the journal:
  install Traefik ([guide](install-packages.md#3-install-traefik)) or set `TRAEFIK_BIN`.
- **A Traefik update from the Panel failed**: **Settings**, **Updates** says why, and the
  previous version keeps running. "Permission denied" during the check usually means that
  `/var` is mounted `noexec`; [update by hand](upgrading.md#update-traefik-by-hand) then. If every update "did not
  come up", check that your own systemd drop-ins do not replace `ExecStart` of
  `homelab-proxy-manager-traefik` or the paths of `homelab-proxy-manager-traefik.path`.
- **Ports 80 or 443 in use** (a web server on the same machine): stop the other service
  or free the port; the log of Traefik shows `address already in use`.
- **Docker: Traefik cannot bind 80/443 or the container fails to start after adding
  `cap_drop` or `no-new-privileges`**: remove them or keep `NET_BIND_SERVICE`
  ([Docker guide](install-docker.md)).
- Traefik's API is at `127.0.0.1:8899`. If another program uses that port Traefik cannot
  start; ports are not configurable in version 1.
- After a manual change of `HPM_DATA_DIR` the units still point at the default directory
  (`ConditionPathExists`, `--configFile`, the path unit); you need a systemd drop-in for
  each of them.

## Banners in the web interface

| Banner | Meaning |
|---|---|
| "Traefik's API is not reachable on 127.0.0.1:8899. Host statuses are unknown until it is back." | Traefik is stopped or starting. Routing of existing hosts may still work if Traefik runs without its API; check its log. Hosts show `unknown`. |
| "Traefik X is outside the supported range (3.x); it may work, but is untested." | Install a v3 release. |
| "Files the Panel does not own are in .../dynamic: ..." | Another file in the `dynamic/` directory. Traefik reads every file there, and one malformed YAML file stops later changes from being applied. Remove or fix those files; the Panel never deletes them. |

## A site does not work

1. Look at the host's **status** and its message ([hosts](hosts.md#status)).
2. `404 page not found` from Traefik, or the answer you chose for
   [unknown domains](hosts.md#requests-for-unknown-domains): no route matches the name. Check the spelling of
   the domain, that the host is **Enabled**, and that DNS points at this machine. A host
   in status `failed` shows Traefik's error (for example a certificate or rule problem).
3. `502 Bad Gateway` or `504`: Traefik could not reach the upstream. The host shows
   `warning` ("upstream not reachable") after at most 30 seconds. Check the upstream host,
   port and scheme from the machine or container that runs Traefik (in Docker, from
   inside the container; `127.0.0.1` there is the container itself). For an `https`
   upstream with a self-signed certificate, turn on **Skip upstream TLS verification**.
4. A browser redirect loop: the upstream itself redirects to HTTPS while Traefik talks
   HTTP to it. Use scheme `https` for that upstream (and skip verification if needed).
5. `401` or `403`: an [Access List](access-lists.md) applies.
6. The host is `active` but the browser shows a certificate warning: the host has no
   certificate yet, uses a **staging** resolver (not trusted by browsers), or the
   certificate is Traefik's default one. If you already moved the host to production, the
   old certificate is still in use: see
   [Replacing a certificate](https.md#replacing-a-certificate).

## Certificates are not issued

Traefik gives the Panel no reason; the host stays `warning` ("Certificate not issued
yet") and the reason is in **Traefik's log**. Open the **Logs** page (set the log level
to `INFO` or `DEBUG` under **Settings** for more detail), or read the file:

```sh
docker compose exec homelab-proxy-manager grep -i acme /data/logs/traefik.log      # Docker
grep -i acme /var/lib/homelab-proxy-manager/logs/traefik.log                       # packages
```

Usual causes:

- **HTTP-01**: port 80 of the public address does not reach Traefik (router forwarding,
  firewall, an ISP that blocks 80), or the domain's DNS record points elsewhere.
- **TLS-ALPN-01**: the same for port 443.
- **DNS-01**: wrong or missing provider variables, a token without rights on the zone, a
  domain that is not in the provider's zone. Set the credentials again in Settings.
- **Rate limits**: Let's Encrypt limits repeated attempts for the same names. Try with
  **Use the Let's Encrypt staging environment** first.
- A wildcard with the HTTP or TLS challenge: not possible; use a DNS resolver.

Look at the **Issued** tab to see what Traefik holds. If it says the issued-certificates
file is "missing" or "unreadable", that tab only reports it; nothing else depends on it.

## I forgot the admin password

There is no email reset. Another **admin** can set a new password on the Users page. If
you were the only admin, there is no command for it in version 1. As a last resort, with the Panel
stopped and after a [backup](backup-restore.md), delete the users from the database so
that the first-run setup appears again:

```sh
sudo systemctl stop homelab-proxy-manager
sudo -u homelab-proxy-manager sqlite3 /var/lib/homelab-proxy-manager/panel.db 'DELETE FROM users;'
sudo systemctl start homelab-proxy-manager
```

This removes **all** user accounts (hosts, certificates and Access Lists stay); open the
Panel and create the administrator again. The project verified the effect (setup
reappears when no user exists) on a development build with an equivalent SQL statement;
the `sqlite3` command-line tool itself is not installed by the package. In Docker, stop
the container and run the same SQL against `panel.db` in the volume with a tool of
your choice, then start it again.

## SELinux and other things that are not verified

These could not be checked and are listed so you know:

- **SELinux** (Fedora, AlmaLinux, Rocky): the automated install tests run on a kernel
  without SELinux. If a service does not start or cannot write after installing on a host
  with SELinux enforcing, check `getenforce` and `ausearch -m avc -ts recent`. A Traefik
  binary copied to `/usr/local/bin` gets the type `bin_t`, which services may execute.
  Please report what you find.
- **DNS CNAME delegation** of `_acme-challenge` and certificate **renewal** have not been
  tested by the project (issuance over HTTP-01, TLS-ALPN-01 and DNS-01 has, against a
  local test ACME server).
- The Docker image and the packages come from a release pipeline that had not run on
  GitHub when this was written.
