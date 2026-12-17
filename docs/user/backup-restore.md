# Backup and restore

Backup and restore are command-line only. They are not in the web interface or the API,
so the secret key is never behind a web endpoint.

## What a backup contains

One `.tar.gz` file with:

| File | |
|---|---|
| `panel.db` | the database: hosts, users, resolvers, Access Lists, encrypted secrets |
| `secret.key` | the key that encrypts custom-certificate private keys and DNS credentials |
| `acme.json` | issued Let's Encrypt certificates (only if the file exists) |
| `manifest.json` | the Panel version, the database schema version, the time, a size and sha256 of each file |

Everything else (`traefik.yml`, `traefik.env`, `dynamic/`, `certs/`) is regenerated from
the database when the Panel starts, so it is not saved.

> **Warning: `secret.key` is part of the backup, and a backup is as sensitive as the
> key.** Anyone holding the archive can read the custom certificate and certificate authority private keys and the
> DNS provider credentials in it. Store it like a password database, and never in a place
> the people you protect the sites from can read. **If you lose `secret.key` and have no
> backup of it, the custom certificate private keys and DNS credentials become
> unrecoverable**: you have to upload the certificates and enter the credentials again.
> The Panel itself keeps running. The archive is created with mode 0600 for this reason.

The backup works **while the Panel runs** (the database is copied consistently and
checked with an integrity test before it is archived). Restoring needs the Panel stopped.
There is no scheduled backup: run the command yourself or from cron. Take one before every
upgrade.

## Docker

Backup, in a running container (run it as the user `hpm`, so the new file is not owned
by root):

```sh
docker compose exec -u hpm homelab-proxy-manager homelab-proxy-manager backup /data/backup.tar.gz
docker compose cp homelab-proxy-manager:/data/backup.tar.gz ./hpm-backup-$(date +%F).tar.gz
docker compose exec -u hpm homelab-proxy-manager rm /data/backup.tar.gz
```

With plain Docker, replace `docker compose exec ... homelab-proxy-manager` with
`docker exec -u hpm <container>` and `docker compose cp` with `docker cp`:

```sh
docker exec -u hpm <container> homelab-proxy-manager backup /data/backup.tar.gz
```

The command prints what it wrote. It refuses to overwrite an existing file unless you add
`--force` (`backup --force FILE`). Copy the archive off the machine, and remove the copy in
the volume as above, since it contains the secret key.

Restore. The Panel must not be running, so stop the container and run the command in a
one-off container on the same volume:

```sh
docker compose stop
docker volume ls                        # find the volume, usually <project>_hpm-data
docker run --rm --entrypoint homelab-proxy-manager -u hpm \
  -v <project>_hpm-data:/data -v "$PWD":/backup:ro \
  ghcr.io/mitto98/homelab-proxy-manager:X.Y.Z restore /backup/hpm-backup.tar.gz
docker compose up -d
```

`--entrypoint homelab-proxy-manager` matters: the image's normal entrypoint would start
the Panel and Traefik instead of running the command. Use the same or a newer image
version than the one that took the backup (see below). If you restore into a fresh
volume, mount the new volume and the restore creates all files in it.

## Packages (.deb, .rpm)

The Panel's data directory is `/var/lib/homelab-proxy-manager`, owned by the system user
`homelab-proxy-manager`. Run the commands as that user, with the data directory named
(without `HPM_DATA_DIR` the command looks in `./data` and says
"no database at ... is ... the right data directory").

Backup (the service user writes the file into its own directory; then move it away):

```sh
sudo -u homelab-proxy-manager env HPM_DATA_DIR=/var/lib/homelab-proxy-manager \
  homelab-proxy-manager backup /var/lib/homelab-proxy-manager/backup.tar.gz
sudo mv /var/lib/homelab-proxy-manager/backup.tar.gz ~/hpm-backup-$(date +%F).tar.gz
sudo chown "$USER" ~/hpm-backup-$(date +%F).tar.gz
```

Restore (only the Panel needs to be stopped; Traefik keeps serving the old configuration
meanwhile and is restarted by the path unit when the Panel rewrites its files):

```sh
sudo systemctl stop homelab-proxy-manager
sudo install -m 0600 -o homelab-proxy-manager ~/hpm-backup-2026-01-01.tar.gz /var/lib/homelab-proxy-manager/restore.tar.gz
sudo -u homelab-proxy-manager env HPM_DATA_DIR=/var/lib/homelab-proxy-manager \
  homelab-proxy-manager restore /var/lib/homelab-proxy-manager/restore.tar.gz
sudo rm /var/lib/homelab-proxy-manager/restore.tar.gz
sudo systemctl start homelab-proxy-manager
```

Running as the service user keeps the restored files owned by it; the command does not
change owners, so running it as root would leave root-owned files that the Panel cannot
write.

## What restore does

It checks the whole archive before changing anything: a valid archive, only the expected
files, a manifest, every file with the right size and sha256, a 32-byte key, a database
that passes the integrity check, and a database schema that matches the manifest and is
**not newer than this binary supports**. So restore a backup into the same or a newer
version of the Panel, never an older one. `homelab-proxy-manager version` prints the
Panel version and the highest schema it supports.

Then it moves the files it replaces to `<name>.pre-restore` (for example
`panel.db.pre-restore` and `secret.key.pre-restore`), never deleting them, and puts the
new ones in place. It restores `panel.db` and `secret.key` **together**. A file the
archive does not have (`acme.json`) is left as it is. Delete the `.pre-restore` files once
you are sure the restore is good; they contain the old secret key.

At the next start the Panel rebuilds all Traefik files from the restored database, which
also repairs files you deleted or damaged. If the Panel is running, restore refuses with
a message ("the Panel is running on ... stop it first"); only one Panel can use a data
directory at a time.

## Restoring onto a new machine

1. Install the same or a newer version of the Panel (and Traefik, for packages).
2. Make sure the Panel is stopped. On a freshly installed package, start it once and
   stop it again so that systemd creates the data directory (the service user cannot
   create it under `/var/lib` itself). That first start writes a new `secret.key` and
   database, which the restore then replaces together. With Docker, use the one-off
   container above on the new, empty volume.
3. Run the restore as above, then start.
4. Point DNS at the new machine. If you restored `acme.json`, the certificates are reused.

## Exit codes and help

`homelab-proxy-manager help` lists the commands. Exit code 0 means success, 1 an error,
2 a usage mistake.
