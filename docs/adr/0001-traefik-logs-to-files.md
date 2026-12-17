# Traefik writes its logs to files the Panel tails

Traefik's own log and its access log go to `logs/traefik.log` and `logs/access.log` under the data directory (`log.filePath` and `accessLog.filePath` in the generated `traefik.yml`), and the Panel reads those files for its Logs page (`GET /api/logs/{source}`, polled with a byte offset). We chose files because they are the one mechanism that works the same on both installs: under systemd Traefik's stdout goes to journald, which the unprivileged Panel user cannot read without extra group membership, and in the Docker image it goes straight to the container's stdout, which no process inside the container can read back. Traefik and the Panel run as the same user on both, so a file under the data directory needs no new permissions, and a byte offset makes "the tail, then what is new" a stateless poll that fits the REST API (no SSE or websocket plumbing).

The level (`ERROR` by default, or `WARN`, `INFO`, `DEBUG`) and the access log switch are settings (`GET/PUT /api/settings/logs`, in their own sections of the Settings page; viewers read them, admins change them). Both are static config, so a change rewrites `traefik.yml` and goes through the existing restart path. Reading the logs is admin only: the access log holds client addresses and full request paths, and a `DEBUG` log can hold configuration details.

How the Logs page reads the files, as a sequence diagram: `docs/architecture.md` section 7.8.

## Size

- `traefik.log` is rotated by Traefik itself: `maxSize: 10` (MB) and `maxBackups: 1`.
- Traefik never rotates the access log (it only reopens it on `USR1`). The Panel checks it every minute and, past 10 MiB, copies it to `access.log.1` and truncates it in place. Traefik opens the file with `O_APPEND`, so it keeps writing at the new end without a signal. Lines written between the copy and the truncate are lost; that is accepted.

## Consequences

- `journalctl -u homelab-proxy-manager-traefik` and `docker logs` now show only what Traefik prints before it reads its config (and the supervisor's own lines). The Logs page, or the files, are where Traefik's log is read.
- Upgrading rewrites `traefik.yml` once (it gains the `log` section), so Traefik restarts once at the first Panel start after the upgrade.
- The log files are not part of a backup; they are disposable like the rest of the generated files.

## Considered

- **Panel supervises Traefik and pipes its stdout.** Breaks the rule that the two are separate processes under a supervisor and that routing survives a Panel crash.
- **Read journald / `docker logs`.** Two mechanisms, each needing privileges the Panel does not have.
- **Server-sent events.** Nothing else in the API streams; a 2-second poll with an offset is simpler and good enough for a log viewer.
