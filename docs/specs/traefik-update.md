# Spec: update Traefik from the Panel

Approved behaviour. Reasons are in `docs/adr/0005-update-traefik-from-the-panel.md`.

## Behaviour

- Only on the `.deb` and `.rpm` installs. In Docker, Traefik still comes with the image: no button there, today's text stays.
- An **admin** presses **Update Traefik** (update banner, and Settings, Updates). A dialog names both versions, links the release notes and says that the proxied sites are interrupted for a few seconds. Viewers see the progress in Settings and no buttons. Nothing is ever installed without a click.
- Only the version the daily check offers (newest 3.x, newer than the running one). Check off: no button.
- The Panel downloads the official tarball, checks it against Traefik's published sha256, runs the binary once, and only then switches. `/usr/local/bin/traefik` (`TRAEFIK_BIN`) is never written.
- If the new Traefik does not come up, the Panel returns to the one that ran before by itself, also when the Panel was restarted halfway.
- After a successful update, **Revert to X** in Settings goes one step back, with its own confirmation.
- A Traefik installed by hand that is newer than the download wins.

## Contract

`api/openapi.yaml` (`/system/traefik-update`, `TraefikUpdate`), and the exported names with their comments in `internal/traefikupdate` and `internal/api/traefik_update.go`. The doc comments are part of the spec. Do not change exported signatures.

### Files in `<data dir>/traefik-bin/`

`<version>/traefik` (0755), `active`, `update.json`. `active` and `update.json` are written atomically (temporary file in the same directory, fsync, rename). `active` holds a version and a newline, or is empty for the installed Traefik. A version read from any file or argument is used in a path only if it is a strict three-part semantic version without `v`, prerelease allowed (`3.8.0`, `3.9.0-rc.1`), never `../x`, `3.8` or an empty string.

## Subtask A: engine

Owns `internal/traefikupdate/` (tests in `*_test.go`).

**Select** as in its comment. Missing or invalid `active`, missing or non-executable download, download not newer than installed: the installed one. Compare as semantic versions (3.10.0 is newer than 3.9.0).

**BinaryVersion** parses the line `Version:      3.7.19`. Bounded to 15 s; a child that keeps the pipe open does not hang it. Retries briefly on "text file busy" (ETXTBSY: another goroutine may fork while the file is written).

**Update**, checked in this order: `ErrBusy` while one runs; `ErrVersion` when the version is malformed or not major 3; `ErrUnreachable` when `Running` fails; `ErrVersion` when not newer than the running one. Two simultaneous calls: exactly one wins.

**The update job**
1. *Downloading.* Remove `<version>/` directories that are neither active nor the revert target. Get `<BaseURL>/v<V>/traefik_v<V>_checksums.txt` (at most 1 MiB) and `.../traefik_v<V>_linux_<arch>.tar.gz` (at most 300 MiB), user agent `homelab-proxy-manager`, bounded to 15 minutes in total. A status other than 200, a missing checksum line for exactly that file name, or a different sha256 fails. Extract only the regular file `traefik` (at most 600 MiB), only after the checksum matched.
2. *Verifying.* `BinaryVersion` of the new file must equal V.
3. *Restarting.* Persist the phase **before** writing `active`, write `active`, call `Restart`, then poll `Running` every `PollInterval`. Success is 3 polls in a row that answer the expected version, within `Timeout`.
4. *Done*, or *RollingBack*: restore the previous `active`, call `Restart`, wait the same way for the version that this starts (the one that ran before, unless the installed Traefik was replaced meanwhile), then *Failed*.

A failure in 1 or 2 goes straight to Failed with `active` untouched and `Restart` never called. An error from `Restart` in 3 counts as not coming up. Failed always has a non-empty `Error`; when the rollback did not come up either, `Error` says that Traefik is not answering. A failed update leaves no download of that version and no temporary file, and keeps an earlier revert target.

**Revert.** `RevertTo` is what the revert would run now, and empty when that is not older than `RevertFrom` (the installed Traefik was replaced since). `ErrBusy` first, then `ErrNothingToRevert`. The target's version is what Select would run with the target's `active`, so an installed Traefik that was upgraded since is waited for under its present version. Works while Traefik is unreachable. Same steps 3 and 4, back to the version reverted from on failure. After success there is no revert target; after a failure it stays, so that the admin can try again. `RevertTo` survives a Panel restart.

**Run** at start, from the journal: Downloading or Verifying becomes Failed ("interrupted by a restart of the Panel") and its files are removed; Restarting continues with step 3; RollingBack continues with step 4. A corrupt journal is logged and treated as Idle; it never stops the Panel. When ctx ends during step 3 or 4 the journal keeps its phase.

Test with `httptest` servers and shell scripts as fake Traefik binaries; `Running` reads what Select chooses. No network.

## Subtask B: API and wiring

Owns `internal/api/traefik_update.go`, `cmd/homelab-proxy-manager/`, tests `internal/api/traefik_update_test.go` and `cmd/homelab-proxy-manager/*_test.go`. Uses a fake `TraefikUpdater`.

- `GET`: without an updater `{supported:false, phase:"idle", action:"update"}` and empty strings. `revertTo` is empty when Traefik answers with a version other than `RevertFrom`; it stays when Traefik is unreachable.
- `POST`: `202` with the state after starting. `409` without an updater; when the check is off, or `version` differs from the offered one or nothing newer is offered (Update is not called); and for each error of `Update`. The messages are for people.
- `POST .../revert`: `202`, or `409` without an updater, for a `revertTo` that `GET` would hide, and for each error of `Revert`. Other errors are `500`.
- Both send `X-Traefik-Restarted: false`.
- `serve` builds the Updater only when `HPM_TRAEFIK_UPDATE` is `1`, `TRAEFIK_BIN` is set, the controller is not `s6` and the architecture is amd64 or arm64. Put that decision in a function `traefikUpdateSupported(getenv func(string) string, bundled bool, arch string) bool` and test it. It passes `HPM_TRAEFIK_DOWNLOAD`, runs `Run` like the other background loops, and waits for it on the way out.
- New command `run-traefik [ARGS...]`: replaces the process with `Select($HPM_DATA_DIR, $TRAEFIK_BIN)`, `argv` = the binary path and then ARGS unchanged, environment unchanged. `cli` gets the field `exec func(path string, argv, env []string) error` (`syscall.Exec` in `main`). No `TRAEFIK_BIN`: exit 1 with a message. It is in the usage text. It must not open the database or take the lock.

## Subtask C: packaging

Owns `packaging/linux/`, `packaging/test/`, `scripts/check-packages.sh`.

- Traefik unit: `ExecStartPre` unchanged; `ExecStart=/usr/bin/homelab-proxy-manager run-traefik --configFile=/var/lib/homelab-proxy-manager/traefik.yml`; `StartLimitIntervalSec=0` in `[Unit]`, because `try-restart` ignores a unit in the failed state and a rollback could then not start Traefik again.
- Path unit: also `PathChanged=/var/lib/homelab-proxy-manager/traefik-bin/active`.
- Panel unit: `Environment=HPM_TRAEFIK_UPDATE=1` (in the unit: the env file is kept on upgrade, so existing installations would not get it).
- `postinstall` on upgrade also runs `systemctl try-restart homelab-proxy-manager-traefik.path`, so a running path unit watches the new path.
- Tests: `scripts/check-packages.sh` (its old ExecStart rule changes), `packaging/test/maintainer-scripts_test.sh`, a new `packaging/test/units_test.sh` that checks the unit files without root or systemd (run by hand; CI checks the same settings in the built packages through `check-packages.sh`), and a step in `packaging/test/install-test.sh` that puts a fake newer Traefik in `traefik-bin/`, writes `active` as the service user, expects a restart into that binary, then empties it and expects the installed one.

## Subtask D: web interface

Owns `web/`.

- `client.ts`: `getTraefikUpdate`, `startTraefikUpdate(version)`, `revertTraefikUpdate`; queries and mutations in `web/src/updates/queries.ts`; poll every second while a phase is running, also when a poll fails, because the Panel may be reached through the Traefik that is restarting; every 15 seconds otherwise, so that other admins and viewers see an update they did not start. When it ends, refresh the updates query.
- Banner: **Update Traefik** beside the release notes when `supported`; "how to upgrade" stays for the Panel and for unsupported installations. While running, the banner shows the progress instead of the button.
- Settings, Updates: **Update Traefik** (admin, supported, update available, nothing running), the progress ("Downloading Traefik 3.8.0…", "Checking the download…", "Restarting Traefik…", "Traefik did not start, returning to 3.7.19…"), the outcome (`role="status"`; a failure is `role="alert"` with the error), and **Revert to 3.7.19**.
- Both actions open an alert dialog (`ui/alert-dialog`) with Cancel and a confirm button. A refused start (`409`) shows its message in the dialog.
- The section's description no longer says that the Panel installs nothing; it says that nothing is installed without an admin.
- Unit tests in `web/src/updates/traefikUpdate.test.ts`; Playwright `web/e2e/15-traefik-update.spec.ts` with a stand-in download in `fake-traefik.mjs`, which reports the version in `traefik-bin/active`: update, progress, done, revert. Existing specs keep passing.
