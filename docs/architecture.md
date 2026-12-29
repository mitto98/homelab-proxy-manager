# Architecture: homelab-proxy-manager

A web panel in the spirit of Nginx Proxy Manager whose proxy engine is Traefik and whose storage is SQLite. It ships as a Docker image and as `.deb` and `.rpm` packages.

This document is the destination of the wayfinder map in `docs/wayfinder/map.md`. Every decision here was made there, in order, with the reasoning kept in the conversation history that produced it. Terms are defined in `GLOSSARY.md`. Facts about Traefik were checked against the Traefik v3.7.19 documentation (see `docs/research/traefik-distribution.md`).

## 1. Goals and non-goals

**v1 goals**
- Manage Proxy Hosts, Redirection Hosts, TLS certificates (Let's Encrypt and uploaded), Access Lists and Users from a web UI.
- Keep routing alive when the Panel is down.
- One small artifact per channel: a Docker image, a `.deb`, an `.rpm`.

**Non-goals for v1**
- TCP/UDP streams, 404 hosts, an audit log.
- Multiple upstreams or load balancing per host.
- Free-form "advanced config" per host.
- Access List "satisfy any" (login or IP) semantics. Traefik chains middlewares, so both checks apply together.
- OIDC login, API tokens, per-object permissions, translations.
- Hosted apt/yum repositories.

## 2. System overview

```
                 browser
                    |
             :81    v
        +------------------------+        writes          +-----------------------+
        |   homelab-proxy-manager| ---------------------> |  /data (or /var/lib)  |
        |   (Go, single binary)  |   dynamic.yml           |  panel.db  (SQLite)   |
        |  REST API + embedded   |   traefik.yml           |  secret.key           |
        |  Vue SPA               |   traefik.env (0600)    |  dynamic/panel.yml    |
        +-----------+------------+   certs/                |  traefik.yml          |
                    |  reads                               |  traefik.env          |
                    |  Traefik API (loopback)              |  acme.json            |
                    v                                      +-----------+-----------+
        +------------------------+   file provider watch               |
        |        Traefik         | <-----------------------------------+
        |  :80  :443             |   env file at process start
        |  API on 127.0.0.1 only |
        +------------------------+
```

- The Panel and Traefik are **separate processes under a supervisor**: s6-overlay in the Docker image, systemd on packages. Neither is PID 1 for the other, and a Panel crash does not stop routing.
- **SQLite is the only source of truth.** All Traefik files are derived, disposable, and regenerated in full at Panel startup.
- Traefik is an **external dependency** and is never bundled in the Panel binary.

## 3. Technology

| Area | Choice |
|---|---|
| Backend language | Go 1.26 (required by the current `modernc.org/sqlite`) |
| SQLite driver | `modernc.org/sqlite` (pure Go, no CGO, cross-compiles to arm64) |
| Migrations | Embedded `.sql` files, applied in order at Panel start |
| API | JSON REST under `/api`, described by an OpenAPI 3 spec in the repo |
| Go types from spec | `oapi-codegen` |
| Frontend | Vue 3, TypeScript, Vite |
| UI components | shadcn-vue on Tailwind, light and dark themes |
| Routing and state | Vue Router; Pinia only for the signed-in user and UI preferences |
| Server data | TanStack Query for Vue over a client typed by `openapi-typescript` |
| Tables | TanStack Table for Vue via shadcn-vue's Data Table |
| Forms | vee-validate with Zod; the server is the final validator |
| Frontend tests | Vitest and Vue Test Utils; a few Playwright end-to-end tests on the built binary |
| Lint and format | ESLint and Prettier; CI blocks on type-check, lint and tests |
| Language in UI | English only in v1 |
| Build and release | GoReleaser on GitHub Actions per `vX.Y.Z` tag, with nfpm for packages |
| Supported Traefik | v3.x; the Panel warns at startup when the installed version is outside the declared range |

## 4. Repository layout

```
/
├── cmd/homelab-proxy-manager/    main package
├── internal/                     Go packages (see section 6)
├── api/openapi.yaml              API contract, source of generated code
├── migrations/                   embedded .sql migrations
├── web/                          Vue SPA; web/dist is built in CI, never committed
├── packaging/                    nfpm config, systemd units, s6 service scripts, Dockerfile
├── docs/                         this file, research notes, wayfinder map
├── GLOSSARY.md
└── .goreleaser.yaml
```

A placeholder file is committed in `web/dist` so `go build` works from a fresh clone. In development the Vite dev server proxies `/api` to the Go backend.

## 5. Data model

Integer auto-increment keys, `created_at` and `updated_at` on every table, hard deletes, foreign keys enforced. Column lists are the intended shape; exact types and indexes are an implementation detail.

**users**: `id`, `username`, `password_hash`, `role` (`admin` or `viewer`).
The first user is created by the first-run setup flow and is an admin. The login name is a username: trimmed, 1 to 64 characters, unique ignoring case (`COLLATE NOCASE`), and not editable after creation. Rules live in `internal/model/user.go` and `internal/store/users.go`:
- **Passwords** are at least 12 characters (counted as characters) and at most 72 bytes (the bcrypt limit; a longer one is rejected, never truncated), with no composition rule. The minimum applies where a password is *set*: setup, user creation, an admin's reset and a user's own change. **Login never checks length**, so a password set under an older, weaker rule still signs in. There is no email reset in v1: an admin sets a new password.
- **The last admin** can be neither deleted nor demoted, including by themselves (`409`). The check and the write run in one transaction on the store's single connection, so two concurrent attempts cannot both pass.
- **Sessions** are revoked on user deletion (`ON DELETE CASCADE`) and on every password change. An admin resetting someone else's password ends all of that user's sessions. When a user changes their own password (or an admin edits their own account), every *other* session ends and the current one stays signed in, so the change does not log them out of the device they are using.

**sessions**: `id`, `token_hash`, `user_id`, `expires_at`. The cookie holds only the random token; the database holds its hash, so sessions can be revoked on logout, password change or user deletion.

**Sign-in hardening (slice 8.1, `internal/api/clientinfo.go`, `limiter.go`).** Both rules need to know whether a request came through a trusted proxy, and the rule is: forwarding headers are believed only when the TCP peer (`RemoteAddr`) is a loopback address (127.0.0.0/8, `::1`); from any other peer they are ignored. No setting, because loopback cannot be spoofed from another machine; a proxy on another address is simply not trusted, which fails safe.
- **Secure cookie.** The session cookie (set by setup and login, and the one logout clears) is `Secure` when `r.TLS != nil`, or when the peer is trusted and the last `X-Forwarded-Proto` value is `https`. Plain HTTP stays non-Secure so the Panel works without TLS.
- **Failed-sign-in limit.** An in-memory limiter, nothing in the database, lost on restart. A username (trimmed, case-folded) locks for 15 minutes after 5 failures, a client address after 20; the address is the TCP peer, or from a trusted peer the last `X-Forwarded-For` entry (the one the proxy wrote; earlier entries are client-controlled). Failures expire after 15 minutes. A successful sign-in clears the username's counter but not the address's (else one valid account allows unlimited password spraying). The check runs before any password work and applies to unknown usernames the same way, so the timing equalization (`dummyHash`) and the error text stay uniform and a lockout does not reveal which usernames exist. A locked sign-in is `429` with `Retry-After` (seconds) and the standard error body. The map is capped at 10000 entries (expired first, then oldest dropped) so attacker-chosen usernames cannot grow it without bound. Setup is not limited (it works once).

**hosts**
- `id`, `kind` (`proxy` or `redirect`), `enabled`
- Proxy fields: `upstream_scheme` (`http` or `https`), `upstream_host`, `upstream_port`, `upstream_skip_tls_verify`
- Redirect fields: `redirect_target`, `redirect_status_code`, `redirect_preserve_path`
- Options: `force_https`, `hsts_enabled`, `hsts_include_subdomains`
- **Redirection Hosts (slice 5.5, migration `0010_redirection_hosts.sql`).** `redirect_target` (nullable text, 1 to 2048 characters), `redirect_status_code` (`301` default or `302`, a `CHECK`) and `redirect_preserve_path` (`0/1`, default 1) are columns of `hosts`; a Proxy Host keeps the defaults and the store reads them back as zero. The rules live in the model (`internal/model/redirect.go`, `ParseRedirectTarget`; `Host.Validate`): the target rules of section 7.3, status 301 or 302, a target that is not one of the host's own domains, and no HSTS and no Access List on a redirect. The store refuses a target that leads back to the host through other Redirection Hosts (`400`, `field: redirectTarget`, disabled hosts count too). The kind never changes: updating or deleting an id through the other kind's routes is a `404`. Certificate and force HTTPS work as for a Proxy Host; domains stay unique across both kinds.
- The upstream columns are nullable so Redirection Hosts can share the table; a `CHECK` makes `upstream_scheme`, `upstream_host` and `upstream_port` mandatory when `kind` is `proxy`. Domains keep the order the user gave them (insertion order of `host_domains`).
- References, all nullable: `acme_resolver_id`, `custom_certificate_id` (a check constraint allows at most one of them), `access_list_id`
- **HTTPS options (slice 3.2, migration `0005_host_tls.sql`).** `acme_resolver_id` references `acme_resolvers (id)` with no `ON DELETE` action; `force_https`, `hsts_enabled` and `hsts_include_subdomains` are `0/1` columns defaulting to 0. The rules live in the model, not in `CHECK`s (stage 4 changes what "has a certificate" means, and SQLite cannot widen a check without rebuilding the table): `force_https` and `hsts_enabled` need a certificate (today a resolver), `hsts_include_subdomains` needs `hsts_enabled`, a resolver id is positive, and the resolver must exist (`400` with `field: acmeResolverId`, from the store, inside the apply transaction). A host references at most one certificate source by construction: there is one column until custom certificates arrive.

**host_domains**: `id`, `host_id`, `domain` with a unique constraint across all hosts, so a domain can never be both proxied and redirected or belong to two hosts. A domain may start with `*.` (see section 7.5).

**acme_resolvers**: `id`, `name` (unique ignoring case, at most 64 characters), `email`, `challenge` (`http`, `tls` or `dns`), `use_staging`, `created_at`, `updated_at`. A resolver that any host uses cannot be deleted: the store refuses with the hosts' domains (`409` in the API). `hosts.acme_resolver_id` must therefore reference it without a cascading `ON DELETE`; the store's check and the foreign key back each other up.
- **The `dns` challenge (slice 4.5, migration `0009_resolver_dns_challenge.sql`).** SQLite cannot widen a `CHECK`, so the migration rebuilds the table (create, copy with the same ids, drop, rename, carrying the `AUTOINCREMENT` counter over). Two tables reference it, and dropping a referenced table with foreign keys on fails for used resolvers and runs the `ON DELETE SET NULL` of `settings.default_resolver_id`, so the file starts with `-- hpm:foreign-keys-off`: the runner (`store.ForeignKeysOffDirective`) then turns enforcement off around that migration and runs `PRAGMA foreign_key_check` before committing. `TestMigration0009KeepsResolverData` pins rows, references, the default resolver and the id counter.
- **Rules, all in the store because they need other tables.** A `dns` resolver can be created or saved only while `settings.dns_provider` is set (`400`, field `challenge`). A resolver used by a host that has a wildcard domain cannot change its challenge (`409`, field `challenge`, naming the wildcard domains; other fields stay editable). The DNS provider cannot be cleared while a `dns` resolver exists (`400`, field `provider`); switching to another provider is allowed and rewrites `traefik.yml`.

**custom_certificates**: `id`, `name`, `domains`, `certificate_pem`, `encrypted_private_key`, `not_after`.
Built by slice 4.3 (`migrations/0006_custom_certificates.sql`). `name` is unique ignoring case (at most 64 characters). `domains` is a JSON array of the leaf's DNS SANs (for a certificate a local CA issued, the names and IP addresses requested, in that order), `certificate_pem` the leaf and its chain as bare `CERTIFICATE` blocks, `not_after` the leaf's expiry; the server derives all three from the uploaded certificate and ignores anything the client sends for them. `encrypted_private_key` is the `v1:` ciphertext (purpose `custom_certificates.private_key`, a `CHECK` refuses anything else); the key is never in an API response, except the key of a certificate a local CA issued (see `certificate_authorities` and `docs/adr/0002-download-keys-of-locally-issued-certificates.md`). `hosts.custom_certificate_id` references it with no `ON DELETE` action and a `CHECK` allows at most one of it and `acme_resolver_id`.
- **Validation** (`model.ParseCertificate`): every block of the certificate is a `CERTIFICATE`, each is signed by the next (leaf first), the leaf is not expired and has at least one DNS name, and the key is unencrypted, of a type Go parses, and matches the leaf (`tls.X509KeyPair`, the call Traefik makes). Each failure is a `400` on `certificatePem` or `privateKey`.
- **Coverage.** Every domain of a host that picks a certificate must be covered by its names: exact, or `*.x` for exactly one label (not `x`, not `a.b.x`). Checked when the host is saved (`400`, `field: customCertificateId`) and when a `PUT` replaces the certificate under hosts that use it (`409` with the uncovered `domains`, nothing changed).
- **Replace and delete.** A replacement is a `PUT` on the same id; `privateKey` may be omitted to keep the stored key (the new certificate must match it). Deleting a certificate that hosts use is a `409` listing the first domain of each host. Nothing renews automatically; the UI shows an expiry badge (amber within 30 days, red once expired).
**certificate_authorities** (issue #60, `migrations/0013_certificate_authorities.sql`): `id`, `name` (unique ignoring case, at most 64 characters), `subject`, `certificate_pem`, `encrypted_private_key`, `not_after`, `created_at`, `updated_at`. A CA is either generated (`model.GenerateAuthority`: self-signed root, ECDSA P-256, path length 0) or uploaded (`model.ParseAuthority`: a single certificate with `CA:TRUE`, `keyCertSign` when key usage is present, not expired, key unencrypted and matching). The key is the `v1:` ciphertext with purpose `certificate_authorities.private_key`; the API has no type that carries it, and only the issuing handlers decrypt it. `custom_certificates.authority_id` (nullable, no `ON DELETE` action) records which CA signed a certificate, so a CA that signed existing certificates cannot be deleted (`409` listing their names) and `POST /custom-certificates/{id}/reissue` knows whom to ask. `POST /certificate-authorities/{id}/issue` (`model.IssueCertificate`) makes a new ECDSA P-256 key and a server certificate for the given names, never valid past the CA's own expiry, and stores it as an ordinary custom certificate; from then on hosts use it like any other. Replacing a certificate through `PUT /custom-certificates/{id}` clears `authority_id` (it is an upload now), unless it only renames it (see **IP addresses** below). There is no renewal, intermediate CA, CRL or OCSP.
- **IP addresses** (`docs/specs/ip-certificates.md`). `model.NormalizeIssueDomains` accepts IPv4 and IPv6 addresses next to names and stores their canonical form; `model.IssueCertificate` puts them in the IP SANs. `ParseCertificate` still reads only DNS SANs, so a `PUT` of an issued certificate that sends the stored PEM and no key does not go through it: it is a rename (`store.RenameCertificate`) and keeps the names, the addresses, the key and `authority_id`.
- **Downloads, to install a certificate elsewhere** (ADR 0002). `GET /custom-certificates/{id}/certificate` (viewer) serves the chain of any custom certificate: the stored PEM, followed by the authority's certificate when `authority_id` is set, since an issued certificate is stored as its leaf alone. `GET /custom-certificates/{id}/private-key` (admin, `Cache-Control: no-store`) serves the decrypted PKCS #8 key only when `authority_id` is set; an upload is a `400` with `field: authorityId`, and so is a key that can no longer be decrypted. The Custom tab offers both as `<name>-fullchain.pem` and `<name>-key.pem`, the key after a confirmation.

- **What is written.** Only certificates that an enabled Proxy Host uses are decrypted and written to `certs/`; a certificate nobody uses stays encrypted. A key that cannot be decrypted (a replaced `secret.key`) is logged and skipped, so the host is served Traefik's default certificate and the Panel keeps working until the certificate is uploaded again.

**access_lists**: `id`, `name`.
**access_list_users**: `id`, `access_list_id`, `username`, `password_hash` (bcrypt).
**access_list_rules**: `id`, `access_list_id`, `cidr`. Allow-only, because Traefik has no deny-list middleware.
An Access List that any host uses cannot be deleted.
- **Access Lists (slice 5.3, migration `0007_access_lists.sql`).** `access_lists.name` is unique ignoring case (at most 64 characters). Users (unique per list, at most 100 per list) and rules (unique per list after normalisation, at most 200) belong to their list and are deleted with it (`ON DELETE CASCADE`). `hosts.access_list_id` references `access_lists (id)` with no `ON DELETE` action, so a used list cannot disappear and silently leave a host open; `store.DeleteAccessList` checks first and answers `409` with the first domain of every host using it. Rules are stored in canonical masked form (`192.168.1.7/16` becomes `192.168.0.0/16`, a bare address becomes `/32` or `/128`; zones are refused). A basic-auth username is 1 to 64 characters with no colon (it would split Traefik's `user:hash` string), no control character and no `{{`; passwords follow the rules of Panel users (12 characters, 72 bytes) and are bcrypt-hashed before the apply pipeline takes its lock. Updating a list replaces its users and rules: a user left out of the request is removed, and a user kept without a `password` keeps the stored hash. Hashes are never returned by the API. An Access List change only rewrites `panel.yml`, so it never restarts Traefik.

**settings**: one row (`id` is always 1, enforced by a `CHECK`), with typed columns, each stage adding its own by migration. Today: `api_port` (default 8899), the loopback port of Traefik's API, checked to 1..65535. The HTTP and HTTPS ports used to be settings too; migration `0014_default_entrypoint_row.sql` moved them into an `entrypoints` row named `default` (see 7.4). `check_updates` (migration `0015_update_check.sql`, on by default) is the switch of the daily update check (section 7.8). 8899 and not Traefik's own 8080 because upstreams in a homelab often use 8080. Stage 3 added `default_acme_email` (empty means none) and `default_resolver_id` (nullable, references `acme_resolvers(id)` with `ON DELETE SET NULL`, so deleting the default resolver clears it): conveniences for the UI that never change a generated file. Stage 4 (migration `0007_dns_provider.sql`) added `dns_provider` (the lego provider name, empty means none) and `dns_credentials` (the ciphertext of a JSON object of variable name to value, purpose `settings.dns_credentials`, empty means none; see 7.6). `UpdateSettings` never touches them: only `SetDNS` does. Planned: Panel listen port.

**Secrets at rest.** Custom certificate keys and DNS credentials are encrypted with AES-256-GCM by `internal/secrets`. Database columns hold the ciphertext string, never plaintext.

- **Ciphertext format.** `v1:` followed by unpadded URL-safe base64 of `nonce || sealed`, where the nonce is 12 random bytes from `crypto/rand`, fresh for every value, and `sealed` is the GCM output (ciphertext plus 16-byte tag). The version prefix lets a later key rotation tell old values from new ones; rotation itself is not part of v1.
- **Purpose binding.** Every call names a purpose such as `custom_certificates.private_key`, used as GCM additional authenticated data, so a value moved to another field fails to decrypt.
- **Errors.** `ErrMalformed` (empty, not base64, too short), `ErrUnknownVersion` (prefix other than `v1`) and `ErrAuthentication` (wrong key, wrong purpose or tampered value; GCM cannot and should not distinguish these) are distinct. Stores depend on the small `secrets.Cipher` interface, which tests can fake.
- **The key file.** `secret.key` in the data directory (`HPM_DATA_DIR`) holds exactly 32 random bytes, created at first run with mode 0600. It is written to a temporary file and hard-linked into place, so it appears fully written or not at all, an existing file is never overwritten, and two concurrent first starts end with one key. On a file system without hard links (SMB/CIFS shares and some FUSE mounts, as on a NAS) it falls back to creating the final file exclusively (`O_EXCL`): it still never overwrites, but a crash mid-write could leave a file of the wrong size, which the next start rejects with a clear error. A file of the wrong size, a non-regular file or an unreadable file stops startup with an error; the key is never regenerated silently. A file readable by group or others is accepted with a logged warning, because the packaging or Docker user may differ. The file name is `secrets.KeyFileName`, for backup to reuse.
- **If the key is lost,** custom certificate private keys and DNS provider credentials become unrecoverable and must be entered again. Backups must include `secret.key` (see Backup and signing), and a backup is as sensitive as the key itself.

## 6. Backend components

```
internal/
├── api/            HTTP handlers generated against the OpenAPI spec; auth middleware; embedded SPA
├── auth/           password hashing, sessions, first-run setup
├── store/          SQLite access, migrations, transactions
├── secrets/        AES-GCM encryption using secret.key (format and key rules in section 5)
├── model/          domain types and validation rules
├── render/         turns the stored model into Traefik files (pure functions)
├── apply/          the pipeline in 7.1; owns the single writer lock
├── traefik/        TraefikController interface, Traefik API client, acme.json reader
├── update/         daily check of GitHub for newer releases (7.8)
└── version/        embedded version and supported Traefik range
```

`render` is a pure function from model to bytes, so it can be tested with golden files and no Traefik running. `apply` is the only code that touches the generated files.

### TraefikController

The implementation is chosen at startup by the environment variable `HPM_TRAEFIK_CONTROLLER`: `none` (the default) or `s6` (the Docker image sets it). An unknown value stops the Panel at startup with a clear message, so a typo cannot silently turn restarts off.

```go
type TraefikController interface {
    // Called when the static config or env file content changed.
    Restart(ctx context.Context) error
}
```

- `s6` (Docker): runs `s6-svc -r /run/service/traefik` (override the directory with `HPM_S6_SERVICE_DIR`). s6-svc returns once the signal is sent, so the Panel does not wait for Traefik to be back; a failure is logged with the command output and, as in 7.1, does not fail the request. The image grants the Panel user control of that one service (see section 10).
- `none` (the default; also used for development and tests) and systemd: do nothing, because a systemd `.path` unit watches `traefik.yml` and `traefik.env` and restarts the Traefik unit itself. The Panel needs no privileges.

## 7. Traefik integration

### 7.1 Apply pipeline

Every change to hosts, certificates, resolvers, Access Lists or settings goes through one pipeline, serialized by a mutex:

1. Open a database transaction and apply the change.
2. Render dynamic config, static config and env file from the transaction's view of the data.
3. Validate the rendered model (unique routers, every reference resolves, wildcard rules in 7.5). On failure, roll back and return the error to the caller.
4. Commit.
5. Write each file to a temporary name, then rename it into place.
6. If the static config or env file content hash changed, call `TraefikController.Restart`.

The pipeline reports whether it restarted Traefik (`apply.Result.Restarted`), and the API passes that on to the client on every successful mutation as the `X-Traefik-Restarted: true|false` response header (see section 8). A host change leaves `traefik.yml` byte-identical, so it reports `false`; changing a resolver's email, challenge or staging flag, or adding or deleting a resolver, reports `true`. Renaming a resolver alone reports `false`, because Traefik addresses resolvers as `resolver-<id>`, so nothing it reads changes. The default ACME email and default resolver never touch a generated file and report `false`.

At Panel startup (`Applier.Start`) the pipeline renders everything once from the database, so a restored backup or hand-deleted or corrupted file is repaired automatically. A failure there is fatal: the Panel does not serve a state it cannot publish. Start restarts Traefik too if the static config on disk differs.

**Failure semantics.** Until commit everything is atomic: a failing change, rendering or validation rolls back, stores nothing and touches no file (validation matters because one invalid file in `dynamic/` freezes all Traefik reloads). After commit the database is the truth and files are derived. A failure to write them is returned as an error although the change is stored, and the next apply or the next Panel start rewrites every file whose content differs. A failed `Restart` does not fail the request: it is logged and reported in the apply result, and the new static config is already on disk. Files are only rewritten when their content differs, so a change that does not alter a file does not wake Traefik's watcher.

The `traefik.yml` content comparison is against the file currently on disk; a missing file counts as changed.

### 7.2 Files

| File | Purpose | Reload |
|---|---|---|
| `dynamic/panel.yml` | Routers, services, middlewares, serversTransport, custom-certificate TLS entries. A single file. | Hot, by Traefik's file provider watch; no restart |
| `traefik.yml` | Static config: entrypoints, file provider, certificate resolvers, API | Restart on content change |
| `traefik.env` | DNS provider credentials, mode 0600 | Restart on content change |
| `acme.json` | Written by Traefik, holds issued certificates | Panel reads it; its only write is deleting a certificate on request, which restarts Traefik (ADR 0003) |
| `logs/traefik.log`, `logs/access.log` | Written by Traefik (its log, and the access log when on); the Panel tails them for the Logs page and caps `access.log` at 10 MiB (ADR 0001) | Panel reads them, never rewrites them except to cap `access.log` |

One dynamic file means every reload sees a consistent snapshot; writing one file per host would expose half-regenerated states.

**Data directory layout** (`HPM_DATA_DIR`): `traefik.yml` and `traefik.env` at its root, `dynamic/panel.yml`, and `certs/` for custom-certificate PEMs (section 7.3). Directories are mode 0750 and generated files 0640, except `certs/` (0700) and its files (0600), which hold private keys, and `traefik.env` (0600), which holds DNS credentials. Only `panel.yml` is owned by the Panel; other files in `dynamic/` are never touched or deleted. Files are written to a temporary name in the same directory that ends in `.tmp` (never `.yml`, `.yaml` or `.toml`, which Traefik would load half-written) and renamed into place.

### 7.3 Dynamic config shape

**Template syntax is rejected.** Traefik's file provider executes Go templates in dynamic files, so `{{ env "HOME" }}` in a rendered string would leak the environment and a malformed one freezes every reload. The apply pipeline refuses any rendered `panel.yml` containing `{{` (an `InvalidConfigError`; the transaction rolls back).

Names are derived from IDs, such as `host-12`. A Proxy Host with HTTPS, forced redirect, HSTS and an Access List renders roughly as:

```yaml
http:
  routers:
    host-12-ep-1-https:
      rule: Host(`app.example.com`) || Host(`www.example.com`)
      entryPoints: [ep-1-websecure]
      service: host-12
      middlewares: [access-list-3-ip, access-list-3-auth, host-12-hsts]
      tls:
        certResolver: resolver-1
    host-12-ep-1-http:
      rule: Host(`app.example.com`) || Host(`www.example.com`)
      entryPoints: [ep-1-web]
      service: noop@internal                  # with force_https off: service host-12 and no redirect middleware (access middlewares added)
      middlewares: [ep-1-redirect-https]
  middlewares:
    ep-1-redirect-https:                      # one per entrypoint, shared by its hosts
      redirectScheme: { scheme: https, permanent: true }   # plus port: "<public HTTPS port>" when that port is not 443
    host-12-hsts:
      headers: { stsSeconds: 31536000, stsIncludeSubdomains: false, forceSTSHeader: true }
    access-list-3-ip:
      ipAllowList: { sourceRange: ["192.168.0.0/16"] }
    access-list-3-auth:
      basicAuth: { users: ["alice:$2y$..."] }
  services:
    host-12:
      loadBalancer:
        servers: [{ url: "https://10.0.0.5:8443" }]
        serversTransport: skip-tls-verify   # only when upstream_skip_tls_verify
  serversTransports:
    skip-tls-verify: { insecureSkipVerify: true }
```

Rules:
- With no enabled host the file is `{}`. Checked against Traefik 3.7.19: `http: {}` is rejected ("http cannot be a standalone element") and would freeze all reloads.
- Disabled hosts are left out of the file entirely.
- A host is served on each entrypoint it chose (`hosts` ↔ `entrypoints` through `host_entrypoints`, at least one); the routers below are repeated per entrypoint `<n>` with that entrypoint's names, `ep-<n>-web` and `ep-<n>-websecure`. An entrypoint without an HTTP port gets no `http` router. A host without TLS gets only an `http` router. A host with a certificate (an ACME resolver) gets two: `host-<id>-ep-<n>-https` on `ep-<n>-websecure` with `tls.certResolver: resolver-<id>` ([`render.ResolverName`]), the host's rule and service, and, when HSTS is on, the `host-<id>-hsts` middleware; and `host-<id>-ep-<n>-http` on `ep-<n>-web`, which either redirects (force HTTPS) or forwards to the upstream exactly as a host without TLS does. Without force HTTPS and HSTS the two routers share one rule and service and carry no middleware. The renderer's validation refuses a router that names a resolver missing from `traefik.yml`, which would load and never get a certificate. Hosts never change `traefik.yml`.
- An Access List renders an `ipAllowList` (only if it has rules) and a `basicAuth` middleware (only if it has users). Both must pass. **An empty list (no users, no rules) renders no middleware at all**; the UI says "no restriction active". Middlewares are named `access-list-<id>-ip` and `access-list-<id>-auth`, are rendered once however many enabled hosts share the list, and run first on a router (address check, then credentials, then HSTS). A host that references a list the renderer was not given fails validation, because writing it would silently drop the restriction. **A force-HTTPS host's plain-HTTP router carries only the redirect**: asking for a password over plain HTTP would send it unencrypted, and the redirect reveals nothing; the restriction applies on the HTTPS router the visitor lands on. Without force HTTPS both routers are restricted. Verified live against Traefik 3.7.19 by `TestAccessListEnforcedByTraefik` (`internal/api/accesslists_test.go`): no credentials gives `401`, a wrong password `401`, an address outside the allowed range `403`, and the right credentials from an allowed address reach the upstream; Traefik accepts the `$2a$` bcrypt hashes Go produces. User strings (usernames) are validated in the model and also covered by the apply pipeline's `{{` check.
- Redirection Hosts render one `redirectRegex` middleware and routers that point at Traefik's internal `noop@internal` service. Verified live against Traefik 3.7.19 (spike 5.4; tests in `internal/traefiktest/redirect_test.go`, findings in that package's `doc.go`). The exact shape and the validation rules are in "Redirection Host rendering" below.
- Custom certificates are rendered into the dynamic file's `tls.certificates` section as **file paths**, one combined PEM file per certificate under `certs/` (see below). Verified live against Traefik 3.7.19 (spike 4.2; tests in `internal/traefiktest/certs_*_test.go`, findings in that package's `doc.go`). A router needs no `certResolver` for it: `tls: {}` is enough, and Traefik picks the certificate by SNI from every stored certificate, including a wildcard (`*.example.com` covers `a.example.com`, not `example.com` or `a.b.example.com`). A name no certificate covers gets Traefik's own default certificate (`CN=TRAEFIK DEFAULT CERT`).

**Proxy Host HTTPS rendering (verified by slice 3.2).** `internal/render/tls_live_test.go` starts a real Traefik 3.7.19 on the Panel-generated `traefik.yml` (with resolvers; the only edit is every `caServer` pointing at an unreachable address so no test talks to Let's Encrypt) and loads the generated `panel.yml`. Traefik reports every router and middleware enabled with no errors, and:

- **Redirect.** `redirectScheme: {scheme: https, permanent: true}` answers `301` to GET and `308` to other methods, keeping path and query. **The port is the trap:** with no `port` Traefik drops the request's port (`Host: app.test:8080` redirects to `https://app.test/...`, the default 443), and `port: "443"` behaves the same. So the renderer sets `port` to the entrypoint's public HTTPS port (its HTTPS port unless set) whenever it is not 443 and the `Location` is then `https://<host>:<port><path>`; the client's own port in the `Host` header is ignored. `TestRedirectSchemePortBehaviour` pins all three variants with hand-written files so a Traefik change shows up there, and `TestPanelTLSConfigLoadsInTraefik` asserts the right `Location` on the harness's non-default ports.
- **Service of the redirecting router.** `noop@internal` and a real service both load and redirect (the redirect answers before the service). The renderer uses `noop@internal`, as Redirection Hosts do: the redirect then does not depend on the upstream definition. Validation allows `noop@internal` as a service name.
- **HSTS.** The `headers` middleware (`stsSeconds: 31536000`, `forceSTSHeader: true`, `stsIncludeSubdomains` from the flag) serves `Strict-Transport-Security: max-age=31536000` (plus `; includeSubDomains`) on the HTTPS router, and the plain HTTP router sends none. Until a certificate is issued Traefik serves its default certificate; the slice 3.2 tests skip verification.
- **HTTP-01 and force HTTPS.** Traefik registers an internal router `acme-http@internal` for `/.well-known/acme-challenge/` on the resolver's `httpChallenge.entryPoint` (`pkg/provider/traefik/internal.go`, see `docs/research/pebble-acme-ci.md`), so the challenge is answered before any user router. Live: a request for that path on a force-HTTPS host gets Traefik's own challenge answer (an unknown token is a 404 and "Cannot retrieve the ACME challenge" in its log), never the `301`. Real issuance is tested in slice 3.3 (below).

**Custom certificate rendering (decided by the spike).** Both forms work. Traefik's `certFile` and `keyFile` accept a path or the PEM text itself (`pkg/tls/certificate.go` `FileOrContent.Read`: a value that `os.Stat`s as a path is read from disk, anything else is taken as content), for the file provider as well. The Panel uses files:

```yaml
tls:
  certificates:
    - certFile: /data/certs/7-3fa9c1d2.pem   # leaf, then intermediates, then the private key
      keyFile:  /data/certs/7-3fa9c1d2.pem   # the same file: tls.X509KeyPair finds each PEM block by type
```

- `certs/` is a sibling of `dynamic/`, mode 0700, files 0600, written atomically (temp name, rename). It must **not** be inside `dynamic/`: a file or a subdirectory there is either a stray file for the slice 6.1 warning or invisible to the watcher (see below).
- The file name is `<id>-<first 8 hex of the sha256 of the file content>.pem`. Traefik reads the files only while it rebuilds the configuration, and only events inside `dynamic/` trigger that, so replacing a file under `certs/` changes nothing by itself. A new name changes the text of `panel.yml`, so the "write only if changed" rule of the pipeline writes it and the reload happens. The apply pipeline writes the new file first, then `panel.yml`, then deletes files no longer referenced (deleting is invisible to Traefik).
- Why not inline: an inline PEM works and gives the simplest reload (one file, one atomic snapshot, nothing to clean up), but it puts the plaintext private key into `panel.yml`, which is mode 0640 and is the file people are most likely to paste into a bug report. Keys are encrypted at rest in the database (section 4); the plaintext copy Traefik needs should live in the one place that is 0600 and never displayed. Traefik does not leak inline keys itself (`/api/rawdata` has none, and its log excerpts only 16 characters from each end of a value it fails to parse), so inline remains the fallback if files ever become a problem; its YAML is a literal block scalar (`certFile: |` with the PEM indented below).
- An invalid certificate does **not** freeze Traefik, unlike an invalid YAML file. The file is valid, so the whole new configuration is applied, but Traefik rebuilds its certificate store from scratch on every reload and skips what it cannot parse: the previous certificate of that name is gone and the name falls back to the default certificate. The only signal is one `ERR Unable to parse certificate ...` log line (`tls: private key does not match public key`, or `tls: failed to find any PEM data in certificate input` for garbage or a missing file); the API shows every router enabled, no router error and no certificate error. The Panel must therefore parse and match every certificate and key (`tls.X509KeyPair`) before it stores or renders them, and must never render one it could not parse.

**Redirection Host rendering (decided by the spike).** Verified on Traefik 3.7.19 with real requests that are not followed. A Redirection Host `host-7` with domains `old.example` and `www.old.example`, target `https://new.example:8443/base/`, preserve path on, permanent (301):

```yaml
http:
  routers:
    host-7-ep-1-http:
      rule: Host(`old.example`) || Host(`www.old.example`)
      entryPoints: [ep-1-web]
      service: noop@internal
      middlewares: [host-7-redirect]
    host-7-ep-1-https:       # only when the host has TLS; same middleware
      rule: Host(`old.example`) || Host(`www.old.example`)
      entryPoints: [ep-1-websecure]
      service: noop@internal
      middlewares: [host-7-redirect]
      tls: {}                # or the resolver, as for a Proxy Host
  middlewares:
    host-7-redirect:
      redirectRegex:
        regex: '^https?://[^/]+(.*)$'
        replacement: 'https://new.example:8443/base${1}'
        permanent: true
```

With preserve path off the regex is `^https?://[^/]+.*$` and the replacement is the target itself (the path **and the query** of the request are dropped). `permanent: false` is omitted or false.

- **Middleware**: `redirectRegex`. `redirectScheme` changes only scheme and port, never the host; the `headers` redirect options are deprecated and did not redirect. Traefik matches the regex against `scheme://host[:port]` plus the request URI and sends `Location` = the re-serialised result.
- **Status**: `permanent: false` answers 302 to GET and 307 to other methods, `true` answers 301 and 308 (the method is kept). `redirect_status_code` is therefore validated as 301 or 302 only; the file provider ignores a `statusCode` key, so no other code can be had. Path preserved: path and query are kept byte for byte.
- **Regex without user input**: the router rule already limits the host, so the regex never contains a domain, and nothing needs `regexp.QuoteMeta`; it accepts a Host header with a port or in capitals. A domain-anchored regex works with `QuoteMeta` but turns any request it does not cover into a silent 418. The renderer must never emit an empty regex (it matches everywhere and produces a garbage `Location`).
- **Replacement escaping**: the target is placed inside a Go `regexp` replacement, where only `$` is special. Double it (`$` becomes `$$`); an unescaped `$name` silently disappears. Always write the group as `${1}`. Everything else (`+ ( ) ? & % \`) is literal. YAML quoting is the YAML library's job (the renderer marshals; it does not build text).
- **Validation of `redirect_target`** (the rules that matter; each was observed to break otherwise): an absolute `http` or `https` URL of at most 2048 characters; no whitespace or control characters; a host that is a plain ASCII DNS name (internationalised names as punycode: Traefik percent-encodes Unicode hosts into an invalid `Location`); an optional port from 1 to 65535; no user info; **no fragment** (the request path would end up inside it); **no query** (it breaks path preservation; dropping the path would allow it but the rule is kept simple); valid percent-escapes (`url.Parse` must succeed, or the host answers 502 per request). The path is taken from `url.EscapedPath()`, which percent-encodes spaces, Unicode, quotes and braces. With preserve path, trailing `/` characters of the target path are trimmed (else `Location` has `//`); without it the target is used as given.
- **Go templates in dynamic files**: the file provider executes `{{ ... }}` in every dynamic file (`{{ env "HOME" }}` returned the process environment; an invalid template froze all reloads). Encoding braces through `EscapedPath` keeps them out of the target, and the renderer must guarantee the same for every other user string it writes (a domain, an upstream host, a username), for example by rejecting `{{` in input.
- **Service**: `noop@internal` loads, the router is `enabled`, and when nothing redirects it answers 418 with an empty body. A router without any service is `disabled` ("router has no service and no child routers") and its host answers 404.
- **Loops**: Traefik skips a redirect to an identical URL (418), so a self-target does not spin, but it cannot detect a cycle between hosts. Validation rejects a target whose host equals one of the host's own domains (a wildcard covers its subdomains, not the apex) and should reject a cycle across Redirection Hosts.
- **Invalid regex**: the middleware and every router using it become `disabled` with the regexp error in `/api/http/middlewares` and `/api/http/routers`; the host answers 404. This is not an invalid file, so nothing else freezes and later changes apply. The renderer compiles the regex (it is a constant, so this is a test) and the status poller shows the router error.

**Router priority.** Traefik orders overlapping rules by length unless told otherwise, which let a host with `*.example.com` and `example.com` win over `nas.example.com`. So routers fall in three tiers: exact names have no `priority` (the default is the rule's length, at least 9), wildcard names have 2, the catch-all has 1. Priority belongs to a router, so a host with both kinds of names gets two per listener: `host-<id>-ep-<n>-http(s)` for the exact names and `host-<id>-ep-<n>-wildcard-http(s)` for the wildcards, with the same service, middlewares and TLS block (one certificate). A host with only wildcards keeps the normal names. A domain belongs to one host and a wildcard matches one label, so two routers of the same tier never match the same request.

**Catch-all** ([ADR 0006](adr/0006-catch-all-without-redirect.md)). An entrypoint whose `catchAll` is `page` or `forward` gets `ep-<n>-catchall-http` (if it has an HTTP port) and `ep-<n>-catchall-https`, with the rule ``PathPrefix(`/`)`` and `tls: {}`, so no certificate is ever requested. `forward` points at the service `ep-<n>-catchall`. `page` points at the shared service `fallback-page`, which is the Panel's own listener (derived from `HPM_LISTEN`), through a `replacePath` middleware that turns every path into `/fallback-page`; nothing else of the Panel is reachable through it. `passthrough` ([ADR 0007](adr/0007-tls-passthrough-for-unknown-domains.md)) has no `-https` router, because Traefik prefers any HTTPS router over a TCP one that matches every name. Instead the file gets a `tcp` section with the router `ep-<n>-catchall-tls` (``HostSNI(`*`)``, `tls.passthrough`) and the TCP service `ep-<n>-catchall`, with the shared transport `proxy-protocol` when asked; `ep-<n>-catchall-http` only redirects to HTTPS, temporarily. HTTPS routers with a host name still win. Traefik's own router for the HTTP-01 challenge has the highest possible priority and is not affected.

### 7.4 Static config

Generated from `settings` and `acme_resolvers`:
- One entrypoint pair per `entrypoints` row `<n>`: `ep-<n>-web` on its HTTP port (when it has one) and `ep-<n>-websecure` on its HTTPS port, each on the row's bind address or every interface. No pair is assumed: with no rows Traefik listens only on its API. A new database gets one row, `default` (80 and 443, every interface), from migration `0014_default_entrypoint_row.sql`, which also moved the old `http_port`/`https_port` settings into it and linked every existing host to it; it is deletable like any other row once no host uses it. Plus the `traefik` entrypoint for the API, declared as `127.0.0.1:<api_port>`. Without that explicit address Traefik would serve its unauthenticated API on all interfaces. `api.insecure` is true and `api.dashboard` false.
- `providers.file.directory` pointing at `dynamic/` with `watch: true`.
- `log` with the `traefik_log_level` setting (`ERROR` by default) and `filePath` `logs/traefik.log` (absolute), rotated by Traefik at 10 MB with one backup; `accessLog` with `filePath` `logs/access.log` only when the `access_log` setting is on. Both are static, so changing them restarts Traefik. Why files: `docs/adr/0001-traefik-logs-to-files.md`.
- One `certificatesResolvers` entry per `acme_resolvers` row, named `resolver-<id>`, with `acme.storage` set to the absolute path of `acme.json` in the data directory (all resolvers share the file), `acme.email`, `acme.caServer` set to Let's Encrypt's staging directory (`https://acme-staging-v02.api.letsencrypt.org/directory`) only when `use_staging` is set, and exactly one challenge: `httpChallenge: {entryPoint: ep-<n>-web}` for `http`, where `<n>` is the first entrypoint whose HTTP port is 80, else the first with any HTTP port (the CA always dials port 80, so another port only works behind a forward). An `http` resolver cannot be saved while no entrypoint has an HTTP port, and the last such entrypoint cannot be removed or lose its HTTP port while an `http` resolver exists (`409`/`400`); `tlsChallenge: {}` for `tls` (TLS-ALPN-01 names no entrypoint), `dnsChallenge: {provider: <settings.dns_provider>}` for `dns` (the credentials come from `traefik.env`, 7.6; the same provider serves every `dns` resolver). The keys were verified against Traefik v3.7.19 (`docs/research/pebble-acme-ci.md`). With no resolvers the section is omitted, so the file is identical to the one written before resolvers existed. Rendering validation rejects a resolver without an email, with a relative storage path, without exactly one challenge, or a `dns` resolver while no provider is set, because Traefik refuses to start on the last two.

**Real issuance (verified by slice 3.3).** `internal/api/acme_pebble_test.go` starts Traefik 3.7.19 on this generated file, changed only by `caServer` and `caCertificates` (native keys; the `LEGO_CA_*` variables are not used) pointing at a local Pebble v2.10.3, and a host created through the API gets a certificate over HTTP-01 and over TLS-ALPN-01. Pebble validates on `<domain>:<httpPort>` and `<domain>:<tlsPort>`, not on 80 and 443, so the test sets the ports of the `default` entrypoint row to those ports; its generated `ep-1-web` and `ep-1-websecure` entry points then are the challenge listeners and nothing else is needed. The served leaf is issued by Pebble, carries the host's SAN and chains to Pebble's root. Findings and the Pebble pins are in `internal/traefiktest/doc.go` and `docs/development.md`. Renewal is not tested.

### 7.5 Wildcard domains

A host domain such as `*.example.com` renders as ``Host(`*.example.com`)`` (which matches exactly one label, never `example.com` itself) plus an explicit `tls.domains` entry. The Panel validates that:
- the host's resolver uses the DNS challenge (`400`, field `domains`; a host with a wildcard and no resolver, or a custom certificate, is refused too, and `PUT` re-checks it),
- the wildcard is a single leading label with a dot-separated zone behind it (`*.*.example.com`, `a.*.example.com`, `*.com` and `*example.com` are rejected),
- the apex `example.com` is added as a separate domain if wanted, because the wildcard does not match it. The host form suggests it, without forcing it.

**Verified shape (Traefik 3.7.19, `internal/api/wildcard_traefik_test.go`).** `domains` sits inside the router's `tls` block, not in a top-level `tls:` section (that section is for certificates and options):

```yaml
host-1-ep-1-https:
  rule: Host(`*.example.com`) || Host(`example.com`)
  entryPoints: [ep-1-websecure]
  service: host-1
  tls:
    certResolver: resolver-3
    domains:
      - main: '*.example.com'
        sans: [example.com]
```

Traefik loads it (router `enabled`, the block returned by `/api/http/routers`) and its certificate request log line names `["*.example.com","example.com"]`: one order, so one certificate with both names. Once `domains` is set Traefik stops deriving names from the rule, so the renderer lists every domain of the host: a wildcard is one item, its apex (when the host lists it) is that item's `sans`, a plain domain that no wildcard of the host covers gets an item of its own, and `a.example.com` next to `*.example.com` needs none. A host without a wildcard gets no `domains` key, so existing output is byte for byte unchanged.

**The apex as a second `domains` item** (`- main: '*.example.com'`, `- main: example.com`) is accepted by Traefik too, but each item is its own certificate request: the log shows `["*.two.test"]` and `["two.test"]` as separate orders. That means two certificates and two issuances per renewal, which is why the renderer uses `sans`. Only the loading was checked there.

**Real wildcard issuance (verified by slice 4.6).** `internal/api/acme_pebble_dns_test.go` creates a `dns` resolver and the host `*.example.test` plus `example.test` through the API and has Traefik 3.7.19 obtain the certificate from Pebble over DNS-01: one `acme.json` entry `domain: {main: "*.example.test", sans: ["example.test"]}`, one leaf with both SANs that verifies against Pebble's root for `foo.example.test` and for the apex. The provider is lego's `httpreq` (the Panel refuses `exec`, 7.6), whose `HTTPREQ_ENDPOINT` in `traefik.env` points at a test relay that publishes the TXT records to `pebble-challtestsrv`. The test edits the generated `traefik.yml` only for the mock DNS (see `docs/development.md`). Renewal, CNAME-delegated `_acme-challenge` and a GitHub-hosted runner are not tested.

### 7.6 DNS challenge credentials

Traefik supports one DNS challenge provider per instance, so the provider and its credentials are instance settings, not per-resolver. Users with domains at another provider use CNAME delegation, which the user docs explain.

- The provider is a name plus key/value environment pairs, validated against lego's provider list. The UI offers presets (Cloudflare, DigitalOcean, Hetzner, Route 53) and an "Other" option with a provider picker and manual variables.
- **The provider list** is `internal/dnsprovider/providers_gen.go`, generated by `scripts/generate-dns-providers.sh` from the lego version in Traefik's `go.mod` (Traefik v3.7.19 requires lego v5.6.0): the `case` labels of lego's `NewDNSChallengeProviderByName`, so aliases such as `acme-dns` are included. `TestGeneratedFileIsCurrent` (in `internal/dnsprovider/gen`) regenerates it from the module proxy and fails when the checked-in file differs; `TestTraefikVersionMatchesImage` fails when `packaging/Dockerfile` ships another Traefik. The Panel additionally refuses `exec` (it would run a program named in a variable, as Traefik's user) and `manual` (it waits for a person at a terminal).
- **Variable names** must match `[A-Z_][A-Z0-9_]*` (a leading digit is not a valid shell name; slightly stricter than the original `[A-Z0-9_]+`) and may not be `PATH`, `LD_*` or `TRAEFIK_*`. At most 32 variables.
- **Variable values** are 1 to 4096 characters with no control characters, no leading or trailing space, and none of `"`, `'` and `\`: systemd's `EnvironmentFile=` interprets quotes and backslashes while Docker's `--env-file` and the container's run script take the text literally, so those characters would mean different things to each reader and are refused rather than escaped.
- **Write-only.** The API (`GET/PUT /settings/dns`) returns the provider and variable *names* with `set: true`, never a value; no API type has a field for one. A `PUT` lists the variables to keep: one without `value` keeps the stored value under that name (400 if none), one with `value` replaces it, an unlisted one is removed. Errors never echo a value.
- The Panel writes `traefik.env` (mode 0600, atomically, in the data directory root) from the decrypted database copy, sorted by name, one `NAME=value` line each under a header comment; the file always exists, with only the header when nothing is configured. The pipeline restarts Traefik when its content changes, exactly as for `traefik.yml`. The container's run script (`traefik/run`) reads it line by line and exports each line as one quoted word; it never sources it, because a value is data. The systemd unit's `EnvironmentFile=` reads it directly.
- **Lost or replaced `secret.key`.** Credentials that cannot be decrypted do not block the Panel: the pipeline logs it, renders `traefik.env` without them, and `GET /settings/dns` reports `credentialsUnreadable: true` with the provider name and no variables, so the user can enter the values again. The database keeps the old ciphertext, so putting the right key back restores them at the next apply.
- The provider name goes into the static config as `dnsChallenge.provider` of every resolver whose challenge is `dns` (slice 4.5, 7.4), read by the pipeline through `Tx.DNSProvider` (name only, so an unreadable `secret.key` cannot block it). Changing the provider changes `traefik.yml`, and the pipeline restarts Traefik as for any static change.

### 7.7 Status and certificates in the UI

- Traefik's API listens on loopback only (`http://127.0.0.1:<api_port>`). `internal/traefik` reads it: routers, services, middlewares, certificates, entrypoints, `/api/version` (no `v` prefix) and `/api/overview`. Every listing sends `per_page=1000` and follows `X-Next-Page` (default page size is 100 and truncates silently; the header wraps to `1` on the last page), with a 3 s timeout. Errors are typed: unreachable (refused, timeout), unexpected status, undecodable body. The Panel only reads; it never changes Traefik through the API.
- **Host status.** One pass over the router and certificate lists (two requests however many hosts exist) gives every host's status through the pure function `traefik.HostStatus`. Five states: `active` (router enabled, and a certificate loaded if the host has a resolver; it means "loaded by Traefik", not "the upstream answers"), `warning` (router enabled but Traefik raised a router warning, the certificate is not issued yet, or, from slice 6.2, the upstream probe fails), `failed` (Traefik reports the router `disabled`, message = its real `error` strings, one per line; or the expected router never loaded: "router not loaded"), `disabled` (switched off by the user, no router is generated, so the API is not consulted) and `unknown` (Traefik's API unreachable, so hosts are not all shown as failed). Precedence: disabled, unknown, failed, applying, warnings, active.
- **Router names.** The renderer names routers `host-<id>-ep-<n>-http` and `-https`; Traefik lists them as `host-<id>-ep-<n>-http@file`. A host with both exact and wildcard names also has `host-<id>-ep-<n>-wildcard-http` and `-https`; catch-all routers (`ep-<n>-catchall-...`) belong to no host. A host is expected to have an `http` router only when one of its entrypoints has an HTTP port. The matcher also accepts the `<entrypoint>-conflicted-` prefix Traefik gives routers when TLS options conflict.
- **Applying.** `apply.Applier.LastApply()` (in memory, set whenever a file was written) lets a router missing within 15 s of the last apply count as "applying": the API answers `state: active`, `applying: true`, message "Applying changes". After 15 s it is `failed` with "router not loaded". The window is never open after a Panel restart that wrote nothing.
- **Certificate pending.** A host that has a resolver is `warning` ("Certificate not issued yet; ACME failure reasons appear only in Traefik's logs") when some domain has no matching SAN in `/api/certificates` (a wildcard SAN covers exactly one label; a wildcard domain needs the same wildcard SAN). Traefik gives no reason and no distinction between pending and failed. The inputs `HTTPS` and `WantsCertificate` of `traefik.StatusInput` are set in `internal/api/status.go` from `acme_resolver_id` (a host with a resolver has an `-https` router and needs a certificate). If `/api/certificates` cannot be read the check is skipped.
- **Upstream probe.** Traefik reports a dead upstream as healthy (router enabled, server `UP`) unless a `healthCheck` is configured, and the Panel deliberately configures none (it changes traffic behaviour, needs an HTTP path). So `internal/probe` runs a background loop: every 30 s it opens a TCP connection (timeout 2 s, at most 10 at once) to each distinct `upstreamHost:upstreamPort` of the enabled hosts and caches the result by address. TCP only: no HTTP request and no TLS handshake, even for `https` upstreams. `StatusInput.Upstream` (nil: not probed, for example before the first cycle) is filled from that cache; the status endpoints never dial. A failed probe turns an otherwise active host into `warning` with `upstream not reachable: <dial error>`. The loop re-reads the host list every cycle, and host create, update and delete ask it for a cycle at once, so the probe set follows the hosts (disabled and deleted hosts drop out of the cache). On shutdown the loop is cancelled and the Panel waits for in-flight dials.
- **System warnings** (`GET /system/status`): `traefik_unreachable`; `traefik_version` (outside `traefik.SupportedRange`, 3.x); `stray_files` (any file in `dynamic/` other than `panel.yml`, subdirectories such as `certs/`, and the Panel's own `.tmp` files), because one malformed YAML there stops later edits from being applied and the API does not show it. Warnings only; nothing is deleted.
- The Panel reads `acme.json`, best effort, to show each issued certificate's domains and expiry. If parsing fails it shows "unknown". The file format is not a public contract, so this feature must never block anything else.
- **Issued certificates (slice 3.4).** `traefik.ReadIssuedCertificates` (`internal/traefik/acme.go`), with `acme_delete.go` next to it, is the only code that knows the shape of `acme.json`: `{"<resolver>": {"Certificates": [{"domain": {"main", "sans"}, "certificate": <base64 PEM bundle>}]}}`. It opens the file read-only, never decodes the key or the account, caps the read at 32 MiB, and takes `notAfter` from the first certificate of the bundle. `GET /certificates/issued` returns `{status, certificates}` and is never an error because of the file: `status` is `ok`, `missing` (no file) or `unreadable` (cannot be read or is not that JSON shape), and the latter two give an empty list. An empty file or `{}` is `ok` (Traefik creates the file empty). A certificate whose leaf cannot be decoded is still listed with `notAfter: null`, shown as "unknown". Each item has an `id` (a hash of the entry, for deleting it), the file's `resolver` key and `resolverName`, the Panel's name for `resolver-<id>` (null if that resolver no longer exists). The list is ordered by expiry, soonest first, unknown last. The Certificates page has an Issued tab with a table of domains (main, then SANs), resolver and expiry; the badge turns amber at the same 30 days as custom certificates (`EXPIRY_WARNING_DAYS`) and red once expired, though Traefik renews these on its own, so amber there suggests a renewal is late or failing. The tab explains when the file is missing or unreadable instead of showing a bare empty list.
- At startup the Panel checks the Traefik version in the background (up to 5 tries, 2 s apart, because Traefik starts alongside it) and logs a warning when it is outside the supported range. It never blocks startup, and nothing polls in the background: the UI polls the status routes.

### 7.8 Update notices

`internal/update` runs a background loop that, while `settings.check_updates` is on, reads the public release lists of `mitto98/homelab-proxy-manager` and `traefik/traefik` from GitHub's API: at start, then every 24 h (every hour after a failure). The result is kept in memory; `GET /system/updates` compares it with the running versions and never waits for GitHub. Reasons: `docs/adr/0004-update-notices.md`.

- **Which release counts.** The highest semantic version, not the most recently published (Traefik publishes 2.11 backports after 3.x releases). Prereleases count only when the installed version is one. Traefik stays within `traefik.SupportedMajor`. A development build, or an unreachable Traefik, has no version to compare and so no notice.
- **Who sees what.** Admins get a banner on every page, dismissed per version in that browser (`localStorage`). The Settings page shows both versions to everyone. In the Docker image Traefik is upgraded with the Panel, so its update is shown in Settings but not as a banner (`traefikBundled`, true for the `s6` controller).
- **Failure** (offline, rate limit) logs a warning, is shown in Settings and keeps the last known answer.
- `HPM_UPDATE_API` replaces `https://api.github.com`; the e2e run uses it.

### 7.9 Updating Traefik

On package installs (`HPM_TRAEFIK_UPDATE=1` in the Panel's unit) an admin can install the offered Traefik from the Panel and go back one step. Reasons and trust: `docs/adr/0005-update-traefik-from-the-panel.md`. The detailed behaviour: `docs/specs/traefik-update.md`.

- **Files**, in `traefik-bin/` under the data directory: `<version>/traefik`, `active` (the version to run, empty for the installed one) and `update.json` (the journal). None is in a backup.
- **`internal/traefikupdate`** does the work in one background loop: download, sha256, run the binary once, write `active`, wait until Traefik's API answers three times in a row with the expected version, otherwise restore the previous `active`. Each phase is persisted before it acts, so a restarted Panel finishes or cleans up.
- **`run-traefik`**, the command the Traefik unit starts, chooses the binary with `traefikupdate.Select` and `exec`s it, keeping the unit's capability and environment. It opens no database. Anything wrong with a download means the installed binary.
- **Restart**: after writing `active` the Panel replaces `traefik.yml` with the same content, which fires the path unit. The unit must not watch `active` itself: a watched path that does not exist yet makes systemd lose events for `traefik.yml` (ADR 0005). The Traefik unit has `StartLimitIntervalSec=0`, because `try-restart` ignores a failed unit and a rollback could then not start Traefik.
- **API**: `GET /system/traefik-update` (viewer), `POST` to start with the version the user confirmed, `POST .../revert` (admin). The work is asynchronous; the UI polls.
- `HPM_TRAEFIK_DOWNLOAD` replaces the download location; the e2e run uses it.

## 8. HTTP API and authentication

All routes are under `/api` and defined in `api/openapi.yaml`.

| Area | Routes |
|---|---|
| Setup and auth | `POST /setup` (only while no user exists), `POST /auth/login` (`429` with `Retry-After` while locked), `POST /auth/logout`, `GET /auth/me` |
| Hosts | `GET/POST /hosts`, `GET/PUT/DELETE /hosts/{id}`, `GET /hosts/{id}/status`, `GET /hosts/status` (all hosts of both kinds in one call, for polling; `/hosts` itself lists Proxy Hosts only) |
| Redirection Hosts | `GET/POST /redirection-hosts`, `GET/PUT/DELETE /redirection-hosts/{id}` (domains, `redirectTarget`, `redirectStatusCode` 301 or 302, `redirectPreservePath`, certificate and `forceHttps`; no Access List, no HSTS). A host's status is read with `/hosts/{id}/status` |
| TLS | `/acme-resolvers` (CRUD), `/custom-certificates` (CRUD, `POST /{id}/reissue`, `GET /{id}/certificate`, `GET /{id}/private-key` for one a local CA issued), `/certificate-authorities` (list, upload, `POST /generate`, get, delete, `GET /{id}/certificate`, `POST /{id}/issue`), `GET /certificates/issued` (from `acme.json`), `DELETE /certificates/issued/{id}` (ADR 0003) |
| Access Lists | `/access-lists` (CRUD, with their users and rules) |
| Users | `GET/POST /users`, `GET/PUT/DELETE /users/{id}` (admin only; `PUT` changes the role and optionally sets a password, the username is fixed), `POST /auth/password` (any signed-in user, needs the current password) |
| Settings | `GET/PUT /settings` (stage 3: `defaultAcmeEmail`, `defaultResolverId` or `null`; the ports are not editable through the API yet), `GET/PUT /settings/dns` (provider and write-only variables, admin to change; see 7.6), `GET /dns-providers` (the accepted provider names) |
| System | `GET /status` (public, minimal: `setupRequired`, `version`), `GET /system/status` (viewer: Traefik reachable, version, warnings), `GET/PUT /system/updates` (installed and newest versions, viewer; the switch of the daily check, admin; see 7.8), `GET/POST /system/traefik-update` and `POST /system/traefik-update/revert` (see 7.9) |
| Logs | `GET/PUT /settings/logs` (`traefikLogLevel` `ERROR`/`WARN`/`INFO`/`DEBUG`, `accessLog`; viewer to read, admin to change, a change restarts Traefik; edited in two sections of the Settings page), `GET /logs/{source}` (`traefik` or `access`, admin only): without `after` the last lines and the offset `next`, with `after=<next>` the lines written since. The Logs page polls it every 2 seconds |

A host in `GET/POST/PUT /hosts` carries `acmeResolverId` (nullable; absent or `null` means plain HTTP), `forceHttps`, `hstsEnabled` and `hstsIncludeSubdomains` (booleans, default false); the validation rules are in section 5 and every message names its field. Host mutations never restart Traefik.

A wrong current password on `POST /auth/password` is a `400` with `field: currentPassword`, not a `401` (which means "no session" and signs the UI out). Users never expose password hashes: the API type has no such field.

Errors share one JSON shape, `{"error": "message"}`, with an optional `field` naming the request field a validation error is about (for example `domains`). A domain already used by another host is a `409` that names the domain, and so is a resolver name already taken (`field: name`). Refusing to delete a resolver that hosts use is a `409` whose body adds `domains`, the first domain of each such host.

**`traefik_restarted`.** Every successful mutation, whatever it changes, answers with the response header `X-Traefik-Restarted: true` when the pipeline restarted Traefik and `false` otherwise. It is a header rather than a body field so resource schemas stay clean and later slices (DNS credentials, ports) get it for free; it is declared once in `components/headers` and `TestMutationsDeclareTraefikRestartedHeader` fails if a mutation forgets it. With the `none` controller the pipeline still reports `Restarted` (it means "the static config changed and the controller was asked"), so the UI notice works in development and in the e2e tests. The UI shows "Traefik restarted to apply TLS settings" when it is `true`.

Authentication is local users with passwords, cookie sessions and a first-run admin setup. Roles are `admin` (everything) and `viewer` (read-only). Authorization is enforced in one middleware, not per handler. The contract drives it: every operation in `api/openapi.yaml` is either `x-public: true` (no session: status, setup, login, logout) or carries `security` plus `x-role: viewer|admin`, the minimum role (viewer < admin). Reads need `viewer`, writes need `admin`. The middleware answers `401` without a session and `403` (standard error shape) when the role is too low. A contract in which an operation lacks or contradicts these annotations is refused at startup and fails the test run, so a new route cannot be forgotten.

The Panel listens on its own port, default 81, and is not routed through Traefik by default. A user who wants a domain and TLS for the Panel creates an ordinary Proxy Host pointing at it. If Traefik fails, the Panel is still reachable.

## 9. Frontend

The Vue SPA lives in `web/`, is served by the Go binary from `embed.FS`, and talks to `/api` only. Server data lives in TanStack Query's cache. Pinia holds only the signed-in user and UI preferences. The theme follows the system setting with a manual toggle. The typed client is generated from the OpenAPI spec, so a mismatch between backend and frontend is a compile error. The sidebar shell (variant A of the prototype) lists only pages that exist, from one data array. The router guard sends users to `/setup` while no user exists and to `/login` when signed out. Tailwind is v4. The Certificates page (`/certificates`) has tabs; stage 3 adds Resolvers, with the default email and resolver as a card above its table. The Proxy Host slide-over has a Details, an SSL and a "What will happen" section. SSL holds the certificate select (None, then the ACME resolvers with their challenge and "staging"; with no resolvers a hint links to the Certificates page), Force HTTPS, HSTS and Include subdomains. The three switches are disabled and off until a certificate is chosen (subdomains also wait for HSTS), clearing the certificate or HSTS clears what depends on it, and `src/hosts/summary.ts` describes the result ("Requests on HTTP are redirected to HTTPS", "A certificate is issued by <resolver> (Let's Encrypt staging)", "Browsers are told to use HTTPS only for one year, including subdomains"). The hosts table marks hosts with a certificate with a TLS badge. A page-level notice, driven by the `X-Traefik-Restarted` header, appears above the page after a change that restarted Traefik, until it is dismissed or the user navigates. Every page handles its non-happy states the same way (`src/components/feedback/`): a loading skeleton, an empty state with an explanation, an error state with a "Try again" button that refetches, toasts for short-lived feedback (network errors on save or delete show a toast and the form keeps its input), and one confirmation dialog for every delete. Accessibility is a tested requirement, not a polish step: every page meets WCAG 2.1 AA in both themes (axe in Playwright), status is always text or an icon with a name besides colour, the table and the slide-overs work from the keyboard (focus moves into a slide-over and returns to its opener, `Esc` closes it), and the layout works from tablet width (768 px) up: below 1024 px the sidebar is an icon rail whose labels stay as accessible names and tooltips, and no page scrolls horizontally. The sidebar is never taller than the window: it stays in view while the page scrolls, and on a short window its links scroll inside it. A route with `meta.fillHeight` (the Logs page) takes exactly the rest of the window and scrolls inside itself. The Settings page has a "Traefik log" section (the level) and an "Access log" section (on or off), each saved on its own. The Logs page (`/logs`, admins only) shows the Traefik log and the access log in two tabs; each tab reads the tail once and then polls `GET /logs/{source}?after=<next>` every 2 seconds, keeping the last 1000 lines. Unknown routes show a 404 page. A `401` while signed in (an expired or revoked session) clears the user and the cache, shows a toast, and sends the user to `/login?redirect=<current page>`, so signing in returns to that page. See `docs/development.md` for the scripts, the dev server and the end-to-end test.

## 10. Packaging and release

**Naming.** Binary, packages, system user, `/etc/homelab-proxy-manager/` and `/var/lib/homelab-proxy-manager/` all use `homelab-proxy-manager`.

**Pipeline.** GoReleaser on GitHub Actions for each `vX.Y.Z` tag builds linux amd64 and arm64 binaries, nfpm `.deb` and `.rpm` packages and the multi-arch Docker image. The version is embedded in the binary from the tag. The Docker image is built with `docker buildx` from `packaging/Dockerfile` (not with GoReleaser's `dockers_v2`, which expects prebuilt binaries) and pushed to GHCR in a second job of the same workflow. Package file names use `.` where the version has `~` (a prerelease `X.Y.Z~rc.1` is `homelab-proxy-manager_X.Y.Z.rc.1-1_amd64.deb`), because GitHub stores release assets that way and `checksums.txt` must list the names the release really has; the package's own Version keeps the `~`. A snapshot build (`goreleaser release --snapshot --skip=publish,sign`) runs on every pull request.

**Distribution in v1.** Packages are GitHub Release assets with a signed checksums file. The Docker image goes to GitHub Container Registry with the tag `X.Y.Z`, plus `X.Y` and `latest` for tags without a prerelease suffix (`vX.Y.Z-rc.N` moves neither). Hosted package repositories are deferred.

**Targets.** Debian 12+, Ubuntu 22.04+, Fedora (current) and RHEL-family 9+, all with systemd, on amd64 and arm64.

**Docker image**
- Multi-stage build (`packaging/Dockerfile`): build the frontend and the Panel (Go with CGO off, cross-compiled per target architecture), copy `/usr/local/bin/traefik` from the official `traefik` image pinned by tag and digest, and assemble a final Alpine image with s6-overlay (pinned, tarballs verified by sha256). The Traefik version is one pinned `ARG` line in the Dockerfile.
- s6-rc services: a root oneshot that hands `/data` to the `hpm` user, `traefik`, and `panel` (which depends on `traefik`). Traefik waits, without crash-looping, until the Panel has written `/data/traefik.yml`. Both run as `hpm` (uid 10001); s6-overlay's own init is root. Traefik gets `cap_net_bind_service` as a file capability to bind 80 and 443. The `traefik` service grants group `hpm` control of itself with `s6-svperms`, which lets the Panel's `s6` controller run `s6-svc -r`.
- One `/data` volume holds the database, `secret.key`, generated config and `acme.json`, so a copy of that volume is a complete backup. `docker exec -u hpm <container> homelab-proxy-manager backup /data/backup.tar.gz` takes a backup while it runs.
- Ports 80, 443 and 81. A compose example ships with the project. `HEALTHCHECK` requests `/api/status` on the Panel.
- CI builds the image, runs `packaging/test/smoke.sh` against it and builds amd64 and arm64 without pushing. Tags and pushing belong to the release pipeline.

**Packages**
Built by nfpm through GoReleaser's `nfpms:` block in `.goreleaser.yaml`; sources in `packaging/linux/`. Verified facts: `docs/research/packaging-ci.md` (branch `research/packaging-ci`). This section corrects the earlier "three units" design.

- **Four units** in `/usr/lib/systemd/system/`, binary in `/usr/bin`:
  - `homelab-proxy-manager.service`: the Panel as the dedicated user `homelab-proxy-manager`, with `StateDirectory=homelab-proxy-manager` and `StateDirectoryMode=0750`.
  - `homelab-proxy-manager-traefik.service`: Traefik as the same user, `AmbientCapabilities=CAP_NET_BIND_SERVICE` (binds 80 and 443 without root), `ConditionPathExists` on `traefik.yml` (inactive, not failed, until the Panel has written it), `EnvironmentFile=` for the package env file and, optional, the DNS `traefik.env`. `ExecStart` is `homelab-proxy-manager run-traefik`, which replaces itself with the newer of `$TRAEFIK_BIN` and the Traefik downloaded by the Panel (7.9); an `ExecStartPre` prints a clear message if `$TRAEFIK_BIN` is missing.
  - `homelab-proxy-manager-traefik.path`: `PathChanged=` on `traefik.yml` and `traefik.env`. It activates the fourth unit, not Traefik: starting an already running service is a no-op, so a path unit pointing at it never restarts it.
  - `homelab-proxy-manager-traefik-restart.service`: a oneshot running `systemctl try-restart homelab-proxy-manager-traefik.service` (a stopped Traefik stays stopped). The Panel's controller stays `none` under systemd.
- **Env file** `/etc/homelab-proxy-manager/homelab-proxy-manager.env` (`HPM_DATA_DIR`, `HPM_LISTEN`, `TRAEFIK_BIN`, the last defaulting to `/usr/local/bin/traefik`) is `type: config|noreplace`. An upgrade can leave `.dpkg-dist` or `.rpmnew` files next to it, so **the Panel never globs `/etc/homelab-proxy-manager/*`**.
- **The package does not own `/var/lib/homelab-proxy-manager`.** A packaged directory is removed by `dpkg -r` and, because the user is created in `postinstall` after unpacking, was created `root:root`. `StateDirectory=` creates it with the right owner. Removal (and purge) keeps `/var/lib`; `/etc` stays until purge; the system user is never deleted.
- **Maintainer scripts** (`postinstall`, `preremove`, `postremove`; nfpm copies them verbatim, so each handles both conventions: deb `$1` is `configure`/`remove`/`upgrade`, rpm `$1` is the number of instances left). `postinstall` creates the user guarded by `getent`, enables the units but does not start them on first install (Traefik is not there yet) and prints Traefik install instructions; on upgrade it `try-restart`s running units. `preremove` stops and disables only on real removal.
- No distro or official Traefik package exists, so the package declares **no `Depends:`** on one (`docs/research/traefik-distro-packages.md`). The instructions point to the upstream release tarball, never to `apt install traefik`.
- Docs shipped: `changelog` (a pointer to the release notes; the deb gets a revision, `-1`, so it is non-native) and `README.Traefik` in both formats, `copyright` in the deb and the MIT license text (`LICENSE`) in both formats; lintian runs non-blocking in CI and rpmlint is informational. Migrations run when the Panel starts, never in package scripts.
- **Tested on real systems** (slice 7.4, `docs/development.md`): a CI matrix installs the packages with systemd as PID 1 in containers of Debian 12, Ubuntu 22.04, AlmaLinux 9, Rocky 9 and Fedora on amd64 and arm64, with the pinned Traefik, and checks install, the Panel and Traefik starting, the path-unit restart, an upgrade that keeps a locally edited env file (deb with `--force-confold`), and removal. On rpm systems `rpm -e` renames a modified env file to `.rpmsave` (dpkg keeps it until purge); the data directory and the user are kept either way.

### Backup and signing

- A backup is exactly `panel.db`, `secret.key` and `acme.json` (only if it exists); everything else is regenerated by `Applier.Start` at the next Panel start. The binary provides `backup <file>` and `restore <file>` subcommands (code in `internal/backup`, CLI in `cmd/homelab-proxy-manager/cli.go`).
- **Subcommands.** `homelab-proxy-manager [serve]` runs the Panel (no arguments means `serve`, which the Docker image relies on), `backup [--force] <file>`, `restore <file>`, `version` (Panel version and the highest schema version the binary supports) and `help`. Exit codes: 0 ok, 1 error, 2 usage. The data directory is `HPM_DATA_DIR`.
- **Archive layout.** One `.tar.gz` with flat, regular-file entries in this order: `manifest.json`, `panel.db`, `secret.key`, `acme.json` (optional). File modes are kept (`secret.key` and `acme.json` are 0600), owners are not recorded. `manifest.json` holds `format` (1), `panelVersion`, `schemaVersion` (highest applied migration number), `createdAt` (UTC) and `files` (`name`, `size`, `sha256` of each other entry).
- **Backup** works while the Panel runs. `panel.db` is copied with `VACUUM INTO` from a second connection (`mode=rw`, so it never creates the database, runs no migrations and writes nothing to it) to a fresh name in a private 0700 directory next to the destination, then checked with `PRAGMA integrity_check` before it is archived. The online backup API is not used: it never finished against a live writer in the research (`docs/research/packaging-ci.md` section 4). The archive is created 0600 (it contains the secret key), written to a temp file, fsynced and renamed, and an existing destination is refused unless `--force` is given.
- **Single-instance lock.** The Panel takes an exclusive `flock` on `panel.lock` in the data directory before it opens anything else and holds it until exit (the kernel drops it on a crash). A second Panel on the same directory fails at once with a clear error. The lock is implemented for Linux only (`internal/lock`; other platforms get an error at startup).
- **Restore** takes the same lock (so it refuses while a Panel runs, without probing a port), then validates everything before changing anything: valid gzip tar, only the allow-listed regular files (no absolute or `..` paths, links, directories or extra files), a well-formed `manifest.json`, every listed file present with matching size and sha256, a 32-byte `secret.key`, a `panel.db` that passes `PRAGMA integrity_check`, and a schema version that matches the manifest and is not newer than the binary's migrations. Then it moves every file it replaces to `<name>.pre-restore` (a timestamped name when one exists; a safety copy is never overwritten or deleted, and the old `panel.db-wal` and `panel.db-shm` are kept too), and renames the new files, staged and fsynced in the data directory, into place. A failure while installing leaves every original under its `.pre-restore` name and says so. Files absent from the archive (`acme.json`) are left alone. Restoring replaces `panel.db` and `secret.key` together.
- **Docker.** `docker exec -u hpm <container> homelab-proxy-manager backup /data/backup.tar.gz` works while the container runs (run as `hpm` so new files are not owned by root). Restore needs the Panel stopped: stop the container, then run the command in a one-off container on the same volume.
- Backup is CLI only in v1. It is not in the web UI or API, so the secret key is never behind a web endpoint.
- Release checksums are signed with cosign in keyless mode using GitHub's OIDC identity from the Actions run, the Docker image is signed by digest the same way, and `docs/verifying-releases.md` documents the verification commands. GPG signing is deferred until a hosted package repository exists.

## 11. Testing strategy

- **Renderer**: golden-file tests over a table of host configurations. No Traefik needed.
- **Store and apply**: tests on a temporary SQLite database, including rollback on validation failure.
- **Integration**: in CI, start a pinned Traefik with generated config, then assert the routes load through its API and requests are routed. This is where the open points flagged "confirm at build time" get settled.
- **Packages**: `scripts/check-packages.sh` unpacks them (slice 7.3); a container matrix with systemd installs, upgrades and removes them on every target distribution and architecture (section 10, slice 7.4).
- **Real ACME**: Pebble, a local ACME test server, runs as a plain loopback process next to the pinned Traefik; a host created through the Panel's API gets a certificate over HTTP-01 and over TLS-ALPN-01 (section 7.4), and a wildcard host with its apex gets one over DNS-01 against the challtestsrv DNS mock (section 7.5); see `docs/development.md`. Renewal is not tested.
- **API**: handler tests against the OpenAPI spec.
- **Frontend**: Vitest for components; Playwright end-to-end tests against the built binary.

## 12. Suggested build order

1. Go skeleton, SQLite store, migrations, OpenAPI spec, first-run setup, login and sessions.
2. Proxy Hosts with HTTP routing, the renderer, the apply pipeline and Traefik supervision in Docker.
3. HTTPS: ACME resolvers with HTTP/TLS challenges, force HTTPS, HSTS, certificate expiry display.
4. Custom certificates, secrets encryption, and wildcard hosts with the DNS challenge.
5. Access Lists, Redirection Hosts and users with roles.
6. Status polling and the full UI polish.
7. `.deb` and `.rpm` packages, systemd units, release pipeline and signing.

Stages 1 and 2 give a working end-to-end slice early. The Docker path comes first because it is the only environment that exercises the supervisor design.

## 13. Open points

These were deliberately left for later and none blocks starting the build:


- **Traefik in Debian, Fedora and EPEL repositories**: settled. None ship a Traefik package, so the external-binary decision stands with no `Depends:` (see `docs/research/traefik-distro-packages.md`).
- **Confirm at build time**: the `tls.domains` shape for wildcard hosts.
- **Redirect middleware for Redirection Hosts**: settled by spike 5.4 on Traefik 3.7.19: `redirectRegex` with `service: noop@internal` (section 7.3, "Redirection Host rendering"). Only 301 and 302 are available, and `{{` in any rendered string must be kept out of the dynamic file.
- **Custom-certificate PEMs inline**: settled by spike 4.2 on Traefik 3.7.19. They can be inline, and also given as file paths; the Panel renders paths to 0600 files under `certs/` (section 7.3 has the reasons and the exact YAML).
