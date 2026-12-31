# Development

## The API contract

`api/openapi.yaml` is the single source of truth for the HTTP API. Everything
derived from it is generated and committed:

| Output | Generator | Purpose |
|---|---|---|
| `internal/api/api.gen.go` | [`oapi-codegen`](https://github.com/oapi-codegen/oapi-codegen) (pinned as a `tool` in `go.mod`) | Go types, `/api` routing, the strict server interface, and the embedded spec |
| `web/src/api/schema.d.ts` | [`openapi-typescript`](https://github.com/openapi-ts/openapi-typescript) (pinned in `web/package.json`) | Types for the SPA's API client |

**Changing the API starts in `api/openapi.yaml`.** Then regenerate and commit
the result:

```bash
scripts/generate.sh
```

CI runs the same script and fails if it leaves a diff, so a hand-edited or stale
generated file cannot be merged. Never edit `api.gen.go` or `schema.d.ts`.

Handlers live in `internal/api/handlers.go` and implement the generated
`StrictServerInterface`; a contract change that a handler does not follow is a
compile error.

### Conventions

- **Authentication and authorization** are declared in the contract and enforced
  in one middleware (`requireAccess` in `internal/api/api.go`, policy parsing in
  `internal/api/policy.go`); handlers never check sessions or roles themselves.
  Every operation must carry exactly one of:
  - `x-public: true`, with no `security` and no `x-role` (no session needed); or
  - `security: [{ session: [] }]` and `x-role: viewer` (reads) or `x-role: admin`
    (writes), the minimum role. Document a `403` response next to the `401`.

  The middleware answers `401` without a session and `403` when the role is too
  low. An operation missing or contradicting these annotations makes `api.New`
  fail and fails `TestEveryOperationDeclaresAccess`; `TestAuthorizationMatrix`
  then tries every operation in the contract without a session, as a viewer and
  as an admin, so a new route needs no test changes to be covered. Tests get a
  viewer with `store.CreateUser` and `store.CreateSession` (see `sessionFor`).
- **Proxy headers and the sign-in limit.** Never read `X-Forwarded-*` directly:
  use `requestIsHTTPS` and `clientAddr` (`internal/api/clientinfo.go`), which
  believe the headers only from a loopback peer. Tests that need a non-loopback
  peer build the handler with `handlerWithClock` (`signin_test.go`) and set
  `RemoteAddr`, because `httptest.Server` connects from loopback; the same helper
  gives a fake clock for the limiter.
- **Users and passwords.** The rules (username 1 to 64 characters, password at
  least 12 characters and at most 72 bytes, roles) are defined once in
  `internal/model/user.go`. Hash a password that is being set or changed with
  `auth.HashNewPassword`, which validates first; never call `auth.HashPassword`
  on user input without that. The last-admin rule is in `internal/store/users.go`
  (`ErrLastAdmin`, a `409`). Login deliberately has no length check (the
  `Credentials` schema has none, `NewCredentials` has the 12-character minimum).
  Mutations that never touch Traefik still declare `X-Traefik-Restarted` (always
  `false`), because `TestMutationsDeclareTraefikRestartedHeader` requires it.
- **Access Lists.** Rules (`model.ParseCIDR`) and usernames
  (`model.ValidateBasicAuthUsername`) are validated in `internal/model/accesslist.go`;
  never build a `basicAuth` entry from a string that skipped it. Passwords are
  hashed in the handler (`auth.HashNewPassword`) before `Apply`, so bcrypt is not
  paid under the pipeline's lock; the store keeps the stored hash for a user sent
  without one. A new golden file for the renderer is created with
  `go test ./internal/render -run AccessList -update` and must be read before it
  is committed. The web side lives in `web/src/accesslists/`,
  `web/src/components/accesslists/` and the Access section of `HostForm.vue`.
- **Errors** have one shape, `{"error": "message"}`, on every status; validation
  and conflict errors add `field`. The `409` of a refused resolver deletion is
  `ResolverInUse` (for Access Lists `AccessListInUse`), which adds `domains`.
- **`X-Traefik-Restarted`.** Every successful mutation declares and sends this
  response header (`true` when the apply pipeline restarted Traefik), declared
  once as `components/headers/TraefikRestarted`. A handler fills it from
  `apply.Result.Restarted`; `TestMutationsDeclareTraefikRestartedHeader` fails
  for a mutation that does not declare it. The frontend reads it in
  `api/client.ts` (`runApplied`, which returns `{ data, traefikRestarted }`).
- **State-changing requests** must send `Content-Type: application/json`, even
  without a body (for example logout). The server answers `415` otherwise.
- Request bodies are limited to 1 MiB.

## The frontend (`web/`)

Vue 3, TypeScript and Vite, with Tailwind 4 and shadcn-vue components. Versions
are pinned exactly in `web/package.json`; `web/package-lock.json` is committed.
Run everything from `web/` after `npm ci`.

| Script | What it does |
|---|---|
| `npm run dev` | Vite dev server with hot reload; `/api` is proxied to the Panel |
| `npm run build` | Type-checks, then builds into `web/dist` (embedded by `web/embed.go`) |
| `npm run type-check` | `vue-tsc --noEmit` |
| `npm run lint` / `npm run format` / `npm run format:check` | ESLint (flat config), Prettier |
| `npm test` | Vitest and Vue Test Utils (jsdom); the network is mocked at `fetch` |
| `npm run test:e2e` | Playwright against the real binary (see below) |
| `npm run generate:api` | Regenerates `src/api/schema.d.ts`; use `scripts/generate.sh` |

### Developing against the Go backend

Start the Panel on the port the dev server expects, then the dev server:

```bash
HPM_DATA_DIR=./data HPM_LISTEN=127.0.0.1:81 go run ./cmd/homelab-proxy-manager
cd web && npm run dev          # http://localhost:5173, /api proxied to 127.0.0.1:81
```

Set `HPM_DEV_BACKEND=http://127.0.0.1:8081` to proxy elsewhere. The session
cookie is `SameSite=Lax` and same-origin through the proxy, so signing in works
in dev.

### Structure and conventions

- `src/api/client.ts` is the only place that talks to `/api`: an `openapi-fetch`
  client typed from `schema.d.ts`. It sends `credentials: 'same-origin'`, adds
  `Content-Type: application/json` to every non-GET request (logout has no body
  and the server answers 415 without it) and turns `{error, field}` into an
  `ApiError`.
- Server data goes through TanStack Query. Pinia holds only the signed-in user
  (`stores/auth.ts`) and UI preferences (`stores/preferences.ts`, the theme).
- `src/nav.ts` is the sidebar's list of pages (an entry with `adminOnly: true`, like
  Users, is shown to admins only, and its route has `meta.adminOnly` so a viewer
  who types the URL is sent home); a new page adds a route in
  `src/router/index.ts` and an entry there.
- **Roles in the UI.** A viewer reads every page and changes nothing; the server
  already refuses their writes with `403` (`x-role`), so this only keeps the UI
  from offering them. `stores/auth.ts` holds the user and `canWrite` (true for an
  admin only; with nobody signed in it is false). Components use
  `useCanWrite()` (`composables/useCanWrite.ts`), never `user.role`, and follow
  one pattern: hide Add, Save, Delete (and Add user, Remove) with
  `v-if="canWrite"`, wrap the form fields in `components/ReadOnlyFieldset.vue`
  (a `<fieldset disabled>` for a viewer, which disables every native control
  inside it), label the Cancel button Close, and show View instead of Edit on a
  table row. A new page or form must do the same; a viewer test belongs in
  `src/pages/Viewer.test.ts` and the Playwright spec `e2e/11-viewer.spec.ts`.
  Component tests that mount a form on its own need a signed-in admin:
  `signedInPinia()` in `src/test/helpers.ts`. Users is admin-only (`adminOnly`);
  Settings is readable by viewers (`GET /settings/dns` is a viewer read) but its
  form is read-only for them.
- `src/router/index.ts` has the guard: setup required goes to `/setup`, a
  signed-out visitor goes to `/login?redirect=...`, and a signed-in user is
  redirected away from `/login` and `/setup`.
- The theme follows `prefers-color-scheme` with a system/light/dark override
  kept in `localStorage` (key `hpm.theme`; storage errors are ignored). The
  inline script in `index.html` applies it before first paint.
- shadcn-vue components live in `src/components/ui` as copied source. They are
  excluded from Prettier and a few lint rules to stay close to upstream. Add
  more with `npx shadcn-vue@latest add <name>` (the registry host was not
  reachable when these slices were written, so they were copied from the
  `unovue/shadcn-vue` repository by hand, `registry/new-york-v4/ui`, with the
  `cn` and `@/registry/...` imports rewritten to `@/lib/utils` and
  `@/components/ui/...`; `components.json` is the CLI config). Components in use:
  button, card, form, input, label, and since slice 2.7 table, badge, sheet,
  alert-dialog, switch, native-select and tags-input, and since 5.2 dialog
  (the change-own-password form). Sheet, Dialog and AlertDialog need
  `tw-animate-css`, imported in `src/style.css`.

### Loading, empty, error, toasts and confirmations

Shared components live in `src/components/feedback/`; use them instead of ad-hoc text.

- **Loading and error.** A page shows `LoadingSkeleton` while its query has no data, and
  `ErrorState` (title, the error's message, `retrying`, a `retry` event wired to the query's
  `refetch()`) when it failed with no data. A failed background refetch keeps the old data on screen.
  A page with two queries retries only the one that failed.
- **Empty.** `EmptyState` (title, optional description, optional action slot) goes inside the table
  when the list is empty. A search with no match is plain text, not an empty state.
- **Toasts.** `src/toasts.ts` is a plain module (not Pinia): `pushToast(kind, text)`, rendered by
  `ToastViewport` in `App.vue`, so they work on the login page too. Success lasts 4 s, info 5 s and
  errors 8 s; the same text is not stacked. The Traefik-restart `NoticeBanner` is separate and stays
  until dismissed.
- **Network errors.** A save or delete that gets no answer is an `ApiError` with status 0. Call
  `notifyNetworkError(e)` first in a form's error handler: it shows the toast and returns true, and the
  form stays open with its input. Other errors stay on the field or in the form as before.
- **Confirmations.** Every delete uses `ConfirmDialog` (`v-model:open`, title, description,
  confirm and cancel labels, `@confirm`).
- **401.** `api/client.ts` calls the handler set with `setUnauthorizedHandler` for any 401;
  `main.ts` registers `expireSession` (`src/session.ts`), which only acts when a user is signed in
  (a wrong password at login is also a 401 and must not look like an expired session). `AppShell`
  watches the user and replaces the route with `/login?redirect=<fullPath>`; an explicit sign out
  does not carry a redirect.
- **404.** The catch-all route renders `NotFoundPage` outside the shell, for signed-in and signed-out
  visitors.
- e2e `10-ui-states.spec.ts` covers 404, retry, the network-error toast and session expiry (it drops the
  session cookie).

### The Proxy Hosts page

`src/pages/HostsPage.vue` lists hosts (`useQuery(['hosts'])`) in
`components/hosts/HostsTable.vue` and opens `HostSheet.vue`, a right-hand Sheet,
to add or edit one.

- **Table.** TanStack Table for Vue, v9: a table declares the features it uses
  (`tableFeatures`), here only global filtering. The search box filters on a
  Domains column whose text is all the host's domains. Status comes from
  Traefik (see "Host status in the UI" below).
  The Entrypoints column takes its names from `useEntrypointsQuery` and shows a
  dash until that list is loaded.
- **Server data.** `hosts/queries.ts` holds the query and the create, update and
  delete mutations; each invalidates `['hosts']`, so the table refetches. The form
  works on its own copy of the host and never writes to the cache.
- **The form.** `HostForm.vue` uses vee-validate with the Zod schema in
  `hosts/schema.ts`, which mirrors only the simple rules (at least one domain, a
  non-empty host, a port from 1 to 65535). The server is the final validator.
  Save is disabled until `meta.dirty` (vee-validate compares with the initial
  values, so reverting clears it) and while a request runs. Cancel closes and
  discards. Esc, the overlay and the close button go through `HostSheet.vue`,
  which asks "Discard your changes?" when the form is dirty. The form is created
  when the sheet opens, so closing always discards its state.
- **Server errors.** A `400` carries the request field it is about and is shown
  on that field (`setFieldError`; `domains` under the chip input). A `409` (domain
  used by another host) shows on the domains field. Any other 4xx shows its
  message, and anything else a generic "Something went wrong" message, in an alert
  inside the form. The form stays open and keeps its input in every case.
- **Sections.** Each block of the slide-over is a `components/FormSection.vue`
  (heading, short description, bordered card). A later slice adds its block by
  putting another `FormSection` in `HostForm.vue` (the comment marks the spot:
  SSL in [3.2], Access in [5.3]) with its fields added to the Zod schema, the form
  values in `hosts/schema.ts` and the summary in `hosts/summary.ts`.
- **What will happen.** `hosts/summary.ts` (`describeHost`) is a pure function from
  the form values to plain-language lines; it is unit tested and rendered in its
  own section.
- **Chips.** `DomainsInput.vue` wraps the reka-ui TagsInput: Enter, comma, space,
  blur or paste add a domain, trimmed and lower-cased, without duplicates. The chip
  is rendered as a `span` because reka's default nests a button in a button.
- Unit tests render the sheet into `document.body` (it uses portals) and mock
  `fetch`. The form keeps a field's value when its input is unmounted
  (`keepValuesOnUnmount`): the skip-TLS-verify switch is only rendered for
  `https`, and dropping its value would make the schema reject the host.

### Row actions in tables

Actions at the end of a table row are icon buttons (`size="icon-sm"`) inside
`components/ActionTooltip.vue`, with an `aria-label` that names the row ("Edit
nas.example.com"). Every table opens a row with `components/EditAction.vue`, which
shows a pencil (Edit), or an eye (View) to users who cannot write.

### The Redirection Hosts page (slice 5.5)

`src/pages/RedirectionHostsPage.vue` follows the Proxy Hosts page piece by
piece: `components/redirects/RedirectionHostsTable.vue`, `RedirectionHostSheet.vue`
(the discard prompt) and `RedirectionHostForm.vue` (Details, SSL, "What will
happen", the unsaved-changes indicator), with `redirects/queries.ts`,
`redirects/schema.ts` and `redirects/summary.ts` (`describeRedirect`). The
contract has its own routes (`/redirection-hosts`) and schemas, so the Proxy Host
types are untouched; the form's Zod schema only checks that the target starts with
`http://` or `https://`, and the server's message for anything else shows on the
field. Status comes from the shared `/hosts/status` poll. Two traps: a `//` inside
an attribute value of a slotted element (the target placeholder) makes `vue-tsc`
lose the slot's scope, so the placeholder writes the slashes as entities; and
`describeRedirect` says "Visitors" where Proxy Hosts say "Requests".

Backend: `internal/model/redirect.go` (target rules), `internal/render/redirect.go`
(the `redirectRegex` middleware, `$` doubled, `${1}` for the path), the cycle check
in `internal/store/hosts.go`. Tests: `render/redirect_test.go` and the
`dynamic-redirect-*.golden.yml` files, `store/redirect_hosts_test.go`,
`api/redirection_hosts_test.go`, and `api/redirection_traefik_test.go`, which
creates hosts through the API and asserts status and `Location` from a real
Traefik. The upstream probe skips Redirection Hosts (there is nothing to dial).

### Host status in the UI

- **Polling.** `status/queries.ts` has `useHostStatusesQuery` (`GET /hosts/status`, only while the
  Hosts page is mounted) and `useSystemStatusQuery` (`GET /system/status`, used by
  `components/SystemBanner.vue` in the app shell, so on every page). Both poll every 10 s (the
  upstream probe refreshes every 30 s), every 2 s while a host is `applying`, back off
  exponentially to 60 s after consecutive errors (a per-hook failure counter, because TanStack's
  own count restarts with every fetch), do not run while the tab is hidden, and refetch on focus
  (these two queries override the client-wide `refetchOnWindowFocus: false`). Saving, updating or
  deleting a host invalidates `['host-statuses']` too.
- **Display.** `hosts/status.ts` (`statusView`) turns a host plus its status into one of
  `active | applying | warning | failed | disabled | unknown`. Without an answer a disabled host is
  `disabled` and any other `unknown`, never `active`. `StatusBadge.vue` (amber warning, red failed,
  grey disabled and unknown, spinner for applying), an icon with the message as tooltip on
  warning and failed rows, and `StatusBox.vue` at the top of the slide-over showing Traefik's
  error strings unchanged (`whitespace-pre-line`, text interpolation only). A failed status call
  keeps the last data and shows no error of its own.
- **Polling tests** use fake timers and `mockApi` (`status/queries.test.ts`); unmount what you mount,
  or a leftover observer polls the next test's fetch mock.
- **e2e** runs without Traefik, so `e2e/run.mjs` starts `e2e/fake-traefik.mjs`, a stand-in for
  Traefik's API on a free port picked per run (so parallel runs on one machine do not collide);
  the runner seeds the Panel's `api_port` setting with it through `node:sqlite` before the specs
  start, and specs read the URL from `HPM_E2E_TRAEFIK`, never a number. Its routers are the `host-<id>-ep-<n>-http` and `-https` keys of `dynamic/panel.yml`; a
  spec makes a router fail or the API go away through `/__e2e/*` (see the file). The upstream probe
  is the Panel's real one. `06-status.spec.ts` covers a refused upstream (warning), a router Traefik
  disables (failed, real strings) and the banner. Real Traefik behaviour is tested in Go.

### The Certificates page

`src/pages/CertificatesPage.vue` is a `Tabs` page (`components/ui/tabs`, copied
from shadcn-vue like the other primitives). Later slices add tabs (issued and
custom certificates); this one has Resolvers, `components/certificates/ResolversTab.vue`.

- **Pieces.** `ResolversTable.vue` (plain table, "default" badge, "staging"
  badge), `ResolverSheet.vue` and `ResolverForm.vue` (the same sheet and form
  pattern as the hosts: three `FormSection`s, Details, Challenge and Certificate
  authority; unsaved-changes marker; Save disabled until dirty; the discard and
  delete `AlertDialog`s) and `DefaultsCard.vue` (default email and resolver, its
  own small form that resets to the stored values when they change).
- **Server data.** `acme/queries.ts` holds the queries (`['acme-resolvers']`,
  `['settings']`) and the mutations. A resolver mutation refetches both,
  because deleting the default resolver clears it on the server.
- **Errors.** A `400` or `409` naming a field (`name`, `email`, `defaultAcmeEmail`)
  shows on it. A `409` on delete keeps the form open, says the resolver is in
  use and lists `ApiError.domains`, the hosts' domains from the response body.
- **The restart notice.** Mutations read `X-Traefik-Restarted`; the result goes to
  `stores/notices.ts`, and `components/NoticeBanner.vue` (in the app shell, above
  the page) shows "Traefik restarted to apply TLS settings" with a dismiss
  button. A later mutation that did not restart clears it, and so does
  navigating to another page. Host mutations do not touch it. Slice 6.4 replaces
  the banner with toasts; callers only use `show`, `dismiss` and `traefikRestarted`.

### The Custom certificates tab

The Certificates page has a Custom tab (`components/certificates/CustomTab.vue`): a table
with an expiry badge (`ExpiryBadge.vue`, thresholds in `certificates/schema.ts`), and
`CertificateSheet.vue` / `CertificateForm.vue` (same sheet pattern as resolvers) with two
textareas, certificate and private key, pasted as PEM. On an existing certificate the key
field starts empty and an empty key is not sent, so the stored key stays. Server errors
show on the field they name; a `409` lists the hosts' domains (`ApiError.domains`).
`certificates/queries.ts` holds the query (`['custom-certificates']`) and mutations, which
also refetch the hosts. The host SSL section has one `Certificate` select with two
optgroups, ACME resolvers (`acme:<id>`) and Custom certificates (`custom:<id>`).
The e2e spec `07-custom-certificates.spec.ts` needs the `openssl` CLI to make certificates.

### The Issued tab

`components/certificates/IssuedTab.vue` lists what Traefik issued, from
`GET /certificates/issued` (query `['issued-certificates']`), and lets an admin delete one. It reuses
`ExpiryBadge.vue`, which shows a neutral "unknown" for a `null` expiry, and explains a
`missing` or `unreadable` `acme.json` in a notice. The backend side is one helper,
`internal/traefik/acme.go`; its tests build `acme.json` fixtures with `internal/testcert`,
so no Traefik or ACME server is needed. The Panel's only write to
`acme.json` is that deletion (`internal/apply/issued.go`, ADR 0003).

### Custom certificates on the backend

- Parsing and coverage rules: `internal/model/certificate.go`. Storage (the store encrypts
  the key with the `secrets.Cipher` passed to `store.Open(..., store.WithCipher(c))`; a
  store without one refuses with `ErrNoCipher`): `internal/store/certificates.go`. The
  files: `internal/apply` writes `certs/<id>-<8 hex of sha256>.pem` (0600, directory 0700)
  before `panel.yml` and deletes unreferenced ones after it. `certs/` is a sibling of
  `dynamic/`, so the stray-file warning never sees it.
- Tests generate certificates with `internal/testcert` (self-signed, chains, expired,
  no-SAN). `internal/api/certificates_traefik_test.go` serves an uploaded chain from a real
  Traefik, replaces it and checks the served serial.

### Wildcard hosts in the forms (slice 4.5)

`hosts/wildcard.ts` holds the two pure helpers (`hasWildcard`, `missingApexes`). In
`HostForm.vue` a wildcard domain narrows the Certificate select to DNS-01
resolvers (the chosen one stays listed, with a red note, so the select never
blanks silently), hides custom certificates and suggests the apex with an
"Also add" button. `ResolverForm.vue` disables DNS-01 until `GET /settings/dns`
reports a provider. Specs: `HostSheet.test.ts` ("wildcard domains"),
`ResolverSheet.test.ts` ("the DNS challenge"), `e2e/10-wildcard-hosts.spec.ts`.

### The Settings page (DNS provider)

`src/pages/SettingsPage.vue` (admin only, `/settings`) holds one `FormSection` per
group of settings; today `components/settings/DnsProviderSection.vue`. Later slices
add their own sections below it.

- **Presets** live in `dns/schema.ts` (Cloudflare, DigitalOcean, Hetzner, Route 53)
  with their variable names, taken from lego v5.6.0's `providers/dns/*/*.toml`
  (the version in Traefik v3.7.19). Check them again when the Traefik pin moves.
  "Other" takes a provider name (a `datalist` fed by `GET /dns-providers`) and manual
  variables.
- **Write-only values.** A value field is a password input that starts empty and is
  rebuilt empty from the server's answer after every save; a stored variable shows a
  "set" badge and the placeholder says an empty field keeps it. `buildInput` sends a
  stored variable without `value` to keep it. Nothing the user typed is kept in
  component state once the save succeeded, and no test or spec may log one.
- **Tests.** `dns/schema.test.ts` (pure), `pages/SettingsPage.test.ts` (Vitest, the
  mocked API) and `e2e/08-dns-settings.spec.ts` (Playwright, real Panel).

### Traefik status in tests

`internal/traefik` unit tests use handcrafted API responses; `internal/api/status_test.go`
serves the Panel against a fake Traefik API (`api.WithTraefikClient` replaces how the client is
built), and `internal/api/status_traefik_test.go` uses a real Traefik through `internal/traefiktest`.
To make Traefik reject a host's router, store the host without the pipeline and write a router named
`host-<id>-ep-<n>-http` with a missing middleware into a second dynamic file.

### The upstream probe

`internal/probe` (architecture 7.7) dials each enabled host's upstream over TCP and caches the
result; `api.WithUpstreamProbe` feeds it into `traefik.StatusInput.Upstream`. `main.go` starts it
and stops it on shutdown. Tests use `probe.WithDialer` (a fake dialer, or a real local listener and
a released port for open and refused), `WithTimeout` and `WithParallelism`, and call the unexported
`cycle` directly instead of waiting for the 30 s tick. In API tests pass
`newStatusEnv(t, func(st *store.Store) Option {...})` to wire a probe; without one hosts are not probed.

### `web/dist` and the placeholder

`go build` needs at least one file under `web/dist` (`//go:embed all:dist`), so
`web/dist/placeholder.txt` is tracked and everything else in `dist` is ignored
by `.gitignore`. Vite is configured with `emptyOutDir: false` and
`scripts/clean-dist.mjs` empties `dist` before each build except for the
placeholder. A build therefore never changes `git status`. Do not delete the
placeholder and do not commit anything else under `web/dist`.

### The end-to-end smoke test

`npm run test:e2e` (`web/e2e/run.mjs`) builds the frontend (without `vue-tsc`), builds the Go binary
so it embeds the real `web/dist`, starts it with a fresh temporary
`HPM_DATA_DIR` on a free port (no Traefik controller), runs
the specs in `e2e/` and removes the temporary directory. The specs share one
database and run in name order: `01-smoke.spec.ts` covers first-run setup, the
shell, a deep-link reload through the SPA fallback, sign out, sign in and the
theme override; `02-hosts.spec.ts` signs in and creates, edits, searches and
deletes Proxy Hosts, including a `409` for a taken domain and the discard
confirmation; `03-certificates.spec.ts` creates, edits and deletes an ACME
Resolver (server-side email and name errors, the restart notice, the defaults);
`04-https-hosts.spec.ts` creates a resolver, gives a Proxy Host a certificate
with force HTTPS and HSTS through the SSL section, checks the summary and the TLS
indicator, sees the `409` (naming the host) when deleting the resolver in use,
and cleans up after itself;
`06-status.spec.ts` checks host status and the system banner (see "Host status in the UI");
`05-users.spec.ts` creates a viewer through the UI, signs in as them (no Users
entry, `403` on `GET /api/users`), changes their own password, then as admin
promotes and deletes them and meets the last-admin `409`s.
`07-custom-certificates.spec.ts` uploads a certificate (a non-matching key is refused), uses it from a host (an uncovered domain is refused), meets the in-use and narrowing `409`s and cleans up.
`11-viewer.spec.ts` seeds a host, Access List, resolver and viewer through the API, then shows the write controls on every page as admin, a read-only UI as the viewer, and `403` for writes forced past the UI. `12-accessibility.spec.ts` (slice 6.5) runs axe (`@axe-core/playwright`, WCAG 2.0/2.1 A and AA rules, including colour contrast) on every page, tab, slide-over and dialog in the light and the dark theme, drives the hosts table, the slide-over and the theme toggle with the keyboard alone (focus moves into the slide-over, stays inside it, returns to the opener on `Esc`), and checks that no page scrolls horizontally at 360, 768, 1024 and 1280 px, and that the sidebar stays within a short window on the Settings page. A new page or slide-over needs an entry in its `scenarios` list. Axe does not replace a screen-reader pass, which is not part of v1. Add a spec with the next number prefix. The stand-in Traefik of `06-status.spec.ts` listens on the fixed port 8899, so two e2e runs on one machine at the same time collide (`EADDRINUSE`, or a run talking to the other's fake).

- Browser: `PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH` selects an installed Chromium
  (default `/opt/pw-browsers/chromium` when that exists). Otherwise install one
  with `npx playwright install --with-deps chromium`, as CI does.
- Chromium's socket path must be short: if it aborts with "Socket path too
  long", point `TMPDIR` at a short directory.

## Integration tests against a real Traefik

`internal/traefiktest` runs a pinned Traefik (version and tarball hashes in
`internal/traefiktest/pin.go`) against a directory of config, and tests wait for
its API to list the routers they expect. Its package comment records what Traefik
does with invalid files, the API with the dashboard off, and the `@file` names.

- The first run downloads the release tarball, checks it against the committed
  sha256 and caches the binary under `os.UserCacheDir()` (override with
  `HPM_TRAEFIK_CACHE`). Linux only.
- If the binary cannot be obtained, tests that need it skip with the reason. CI
  sets `HPM_REQUIRE_TRAEFIK=1` so they fail instead.
- To bump Traefik, change `Version` and both hashes in `pin.go` (take them from
  the release's `traefik_v<version>_checksums.txt`, and compare with a second
  download) in one pull request, together with the Docker image tag.

### Wildcard hosts (slice 4.5)

`internal/api/wildcard_traefik_test.go` creates a DNS provider (Cloudflare with a
fake token), a `dns` resolver and wildcard hosts through the API, starts Traefik on
the generated `traefik.yml` with the credentials from the generated `traefik.env`
(`traefiktest.WithEnv`) and reads the loaded router back from `/api/http/routers`.
It proves the configuration is accepted, not that a certificate is issued
(that is slice 4.6). The CA is pointed at a closed local port so the test never
reaches Let's Encrypt; Traefik logs "Unable to obtain ACME certificate" lines, which
are expected, and whose `domains=` field shows exactly what it would order. The
Panel-side rules are in `internal/store/wildcard_test.go` and
`internal/api/wildcard_test.go`, the shapes in `internal/render/wildcard_test.go`
with golden files `dynamic-wildcard-*` and `static-dns-resolver`.

### Real ACME issuance with Pebble

`internal/api/acme_pebble_test.go` (`TestPebbleHTTP01`, `TestPebbleTLSALPN01`)
creates an ACME resolver and a host through the Panel's API, starts the pinned
Traefik on the Panel's generated `traefik.yml` and `panel.yml`, and has it obtain a
certificate from [Pebble](https://github.com/letsencrypt/pebble) over HTTP-01 and
over TLS-ALPN-01. Each test waits for the certificate in `acme.json`, checks the
served leaf (issuer is Pebble, SAN is the host, the chain verifies against
Pebble's root, the expiry is about 90 days out), makes a verified HTTPS request
through Traefik to an upstream and waits for the Panel to call the host `active`.

- Pebble v2.10.3 and `pebble-challtestsrv` run as plain processes on loopback
  (no Docker, no root, no hosts-file edit; the DNS mock resolves every name to
  127.0.0.1). The code is `internal/traefiktest/pebble.go`; the pins are in
  `pebble_pin.go`.
- Pebble publishes no checksums or signatures, so the sha256 of each release
  tarball (amd64 and arm64) and of the four source files taken from the same tag
  (config, minica root, the ACME endpoint's certificate and key) are pinned there.
  They are trust-on-first-use values. Cache: `os.UserCacheDir()/homelab-proxy-manager/pebble`
  (override with `HPM_PEBBLE_CACHE`). To bump Pebble, change `PebbleVersion` and
  every hash in one pull request.
- The only edit the test makes to the generated `traefik.yml` is `caServer` and
  `caCertificates` on each resolver. Pebble dials the Panel's `web` and
  `websecure` ports (not 80 and 443), so the test sets the ports of the `default`
  entrypoint row to Pebble's validation ports.
- If Pebble cannot be obtained the tests skip; `HPM_REQUIRE_PEBBLE=1` makes that a
  failure (CI sets it). Run just these with `go test -run Pebble ./internal/api/`.
- Not tested: renewal. It needs a Pebble profile with a short lifetime and a
  Traefik restart (`docs/research/pebble-acme-ci.md`, section 5).

### Wildcard issuance over DNS-01 (slice 4.6)

`TestPebbleDNS01Wildcard` in `internal/api/acme_pebble_dns_test.go` sets a DNS
provider and a `dns` resolver through the API, creates one host with `*.example.test`
and `example.test`, and has Traefik obtain the certificate from Pebble. It asserts one
`acme.json` entry `{main: "*.example.test", sans: ["example.test"]}`, a leaf with both
SANs, a chain that verifies against Pebble's root for `foo.example.test` and the apex,
verified HTTPS requests to both, and the Panel calling the host `active`. It takes about
7 s and runs with the other `Pebble` tests.

- **Provider: `httpreq`, not `exec`.** The issue named lego's `exec`, but the Panel
  refuses it (architecture 7.6), and a test should configure Traefik as a user can.
  The DNS settings are `httpreq` with `HTTPREQ_ENDPOINT=<url>`, which reaches Traefik
  through the Panel's own `traefik.env`. `traefiktest.Pebble.StartTXTRelay` is the
  endpoint: `/present` becomes challtestsrv's `/set-txt` and `/cleanup` becomes
  `/clear-txt` (the route is `set-txt`, not `add-txt`; it appends, `clear-txt` removes
  all values of the name, so one relay serves one issuance). `exec`'s 60 s
  `EXEC_SEQUENCE_INTERVAL` wait does not exist for `httpreq`, which solves both
  authorizations in parallel.
- **Edits to the generated `traefik.yml`**, besides `caServer` and `caCertificates`:
  `dnsChallenge.resolvers: [<challtestsrv DNS address>]` and
  `dnsChallenge.propagation.disableANSChecks: true`. challtestsrv answers `SOA` queries
  with `NOTIMP`, so the default authoritative-nameserver check retries until its 60 s
  timeout (removing the second edit makes the test fail after 90 s). Pebble itself runs
  with `-dnsserver` pointing at the same mock (already so in the harness).
- Not tested: renewal, a GitHub-hosted runner, CNAME-delegated `_acme-challenge`.

## Migrations

Numbered files in `migrations/`, applied in order, each in one transaction, and
recorded in `schema_migrations`. Check the highest number on the shared branch
before choosing one. A migration that rebuilds a table other tables reference
(SQLite cannot alter a `CHECK` or a column in place) starts with the line
`-- hpm:foreign-keys-off`: the runner then switches foreign keys off around the
file and runs `PRAGMA foreign_key_check` before committing (see
`0009_resolver_dns_challenge.sql` and `store.ForeignKeysOffDirective`). Without
it the drop fails or fires `ON DELETE` actions. Test such a migration on a
database filled by the earlier ones, as `internal/store/migrate_dns_test.go` does.

## Secrets encryption

`internal/secrets` encrypts sensitive values (custom certificate keys, DNS
credentials). The format and key-file rules are in `docs/architecture.md`
section 5.

- On start the Panel loads or creates `secret.key` in `HPM_DATA_DIR`. For local
  development this means `./data/secret.key`; do not delete it while `panel.db`
  holds encrypted values, because they could no longer be decrypted. A wrong-size
  file stops startup; delete it only together with `panel.db` for a fresh start.
- Code that stores secrets takes a `secrets.Cipher` (`Encrypt(purpose, plaintext)`
  and `Decrypt(purpose, ciphertext)`), so tests can fake it, or build a real one
  with `secrets.New(key)` from a fixed 32-byte test key. Pick one purpose string
  per field, for example `custom_certificates.private_key`.
- Backup code uses `secrets.KeyFileName` and must include the file.
- Run `go test -race ./internal/secrets/`; the unreadable-file test skips when
  run as root.

## Traefik configuration and the apply pipeline

Every change to hosts goes through `internal/apply`, which renders
`<data>/traefik.yml` and `<data>/dynamic/panel.yml` (see `docs/architecture.md`
section 7) with the pure functions in `internal/render`.

- `HPM_DATA_DIR` (default `./data`) holds `panel.db` and the generated files.
- `HPM_UPDATE_API` (default `https://api.github.com`) is where the daily update check reads the
  release lists. The e2e run points it at `fake-traefik.mjs`, so tests never reach GitHub.
- `HPM_TRAEFIK_UPDATE=1` (set by the Panel's systemd unit) with `TRAEFIK_BIN` turns on updating
  Traefik from the Panel (`internal/traefikupdate`, `docs/specs/traefik-update.md`).
  `HPM_TRAEFIK_DOWNLOAD` (default `https://github.com/traefik/traefik/releases/download`) is
  where it downloads from; the e2e run points it at `fake-traefik.mjs` as well.
- `HPM_TRAEFIK_CONTROLLER` selects how Traefik is restarted when `traefik.yml`
  changes: `none` (the default; the Panel runs without Traefik installed) or `s6`
  (the Docker image; runs `s6-svc -r /run/service/traefik`, directory overridable
  with `HPM_S6_SERVICE_DIR`). An unknown value stops the Panel at start. The `s6`
  controller is unit tested against a fake `s6-svc` on `PATH`
  (`internal/traefik/controller_test.go`).
- `traefik.yml` holds the ACME resolvers (`certificatesResolvers`, one
  `resolver-<id>` per resolver, `acme.json` in the data directory). Only a change
  that alters those bytes restarts Traefik: a resolver's email, challenge or
  staging flag does, a rename or a host change does not. The golden tests are
  `static-*-resolver*.golden.yml` (including TLS-ALPN, `tlsChallenge: {}`);
  `TestStaticIgnoresHosts` pins that hosts never reach `traefik.yml`.
- A resolver in use cannot be deleted. `Tx.HostsUsingResolver` reads
  `hosts.acme_resolver_id` (migration `0005_host_tls.sql`) and the store refuses
  with the hosts' domains (`409` in the API). The foreign key has no `ON DELETE`
  action, so the database refuses too if a caller forgets to ask:
  `TestForeignKeyRefusesDeletingUsedResolver` deletes straight in SQL.
- A host with a certificate renders a `host-<id>-ep-<n>-https` router per entrypoint, and with force
  HTTPS a redirect on the `host-<id>-ep-<n>-http` router (see architecture section 7.3). The
  goldens are `internal/render/testdata/dynamic-tls-*.golden.yml`. The live test
  `internal/render/tls_live_test.go` loads the generated static and dynamic
  config into a real Traefik (so it needs the binary, like the other harness
  tests) and asserts routers, middlewares, the `Location` on non-default ports
  and the HSTS header; it points every resolver's `caServer` at an unreachable
  address so no test reaches a real ACME server.
- To try the output with a real Traefik, run the Panel and point Traefik at the
  file: `traefik --configFile=data/traefik.yml`.
- Renderer golden files live in `internal/render/testdata`. After an intended
  output change run `go test ./internal/render -update` and review the diff.
- `internal/api/traefik_test.go` creates hosts through the API and sends requests
  through a real Traefik (skipped without the binary, failing under
  `HPM_REQUIRE_TRAEFIK=1`).

## Backup and restore

`internal/backup` implements `homelab-proxy-manager backup <file>` and
`restore <file>`; `internal/lock` is the single-instance lock (`panel.lock`) that
`serve` and `restore` share; `cmd/homelab-proxy-manager/cli.go` is the thin
dispatcher. The archive layout and rules are in `docs/architecture.md`
("Backup and signing").

- Try it: `HPM_DATA_DIR=./data go run ./cmd/homelab-proxy-manager backup /tmp/b.tar.gz`
  (works while the Panel runs); stop the Panel, then `... restore /tmp/b.tar.gz`.
  Replaced files stay next to the originals as `*.pre-restore`.
- Backups are CLI only. `TestContractHasNoBackupOperation` fails if
  `api/openapi.yaml` ever mentions backup or restore.
- A new file the Panel must back up goes in the `payload` list in
  `internal/backup/backup.go` (and the architecture doc); the allow-list in
  `restore` is derived from it.
- Tests: `go test -race ./internal/backup ./internal/lock ./cmd/...`. The half-way
  failure test injects an error through the package's `renameFile` variable.
- In Docker: `docker exec -u hpm <container> homelab-proxy-manager backup /data/backup.tar.gz`;
  restore needs the container stopped (one-off `docker run` on the same volume).

## The Docker image (`packaging/`)

| Path | What it is |
|---|---|
| `packaging/Dockerfile` | Multi-stage build; the context is the repository root |
| `packaging/rootfs/` | Copied to `/` in the image: the s6-rc service definitions and one script |
| `packaging/docker-compose.example.yml` | The compose file users start from |
| `packaging/test/smoke.sh`, `flow.sh` | The image smoke test (CI runs it) |
| `.dockerignore` | Keeps `.git`, `node_modules`, `web/dist`, docs and the CI files out of the context |

### Build, run and smoke-test

```bash
docker build -f packaging/Dockerfile -t homelab-proxy-manager:dev .        # VERSION=1.2.3 via --build-arg
docker run --rm -p 80:80 -p 443:443 -p 81:81 -v hpm-data:/data homelab-proxy-manager:dev
packaging/test/smoke.sh homelab-proxy-manager:dev                           # needs Docker and curl
docker buildx build --platform linux/amd64,linux/arm64 -f packaging/Dockerfile .   # no push
```

Stages: `web` (`npm ci && npm run build`, on the build machine), `panel`
(`CGO_ENABLED=0 go build -trimpath`, cross-compiled with `TARGETARCH` so arm64 is
not built under emulation, version set with `-X .../internal/version.Version`),
`traefik` (the official image, only for its binary), `s6` (downloads and verifies
s6-overlay) and the final Alpine image. `smoke.sh` starts the image on a fresh
volume, creates the admin and a Proxy Host that points at a `traefik/whoami`
container, requests it through port 80, appends a line to `traefik.yml`, restarts
only the Panel's s6 service and checks that the Panel restarted Traefik through
s6 (new pid), then disables the host and expects a 404. It also asserts that
both processes run as `hpm` and that Traefik has its capability. `flow.sh` is
its curl half; it can be pointed at any Panel and Traefik. Ports are mapped by
Docker on `127.0.0.1`, so nothing needs a fixed free port. Everything is removed on exit.

### Pinned versions and how to bump them

Every pin is an `ARG` at the top of `packaging/Dockerfile`, a base image by tag
**and** digest. Look the digest up for the multi-arch **index**, not one platform
(`docker buildx imagetools inspect <image>:<tag>` prints it as `Digest:`).

| Pin | Bump |
|---|---|
| `TRAEFIK_IMAGE` | The one Traefik line. Change it together with `Version` and the hashes in `internal/traefiktest/pin.go`; CI fails if the two versions differ. Then regenerate the notices (see "Third-party notices"). |
| `ALPINE_IMAGE`, `NODE_IMAGE`, `GO_IMAGE` | Tag and digest. The Go tag must stay at or above the `go` line in `go.mod`; Node follows `web/` and CI (22). |
| `S6_OVERLAY_VERSION` and the three `S6_OVERLAY_SHA256_*` | Take the hashes from the release's `s6-overlay-noarch.tar.xz.sha256`, `...-x86_64...` and `...-aarch64...`, and confirm them against a second download. The hashes are in the Dockerfile on purpose: the `.sha256` files sit next to the tarballs, so they detect corruption but not a replaced release. Also update `packaging/notices/s6-overlay/` and regenerate the notices ("Third-party notices"). |
| `WHOAMI_IMAGE` in `smoke.sh` | Tag and digest of `traefik/whoami`. |

### The DNS provider list

`internal/dnsprovider/providers_gen.go` lists the providers lego knows, for the lego
version that Traefik requires. After bumping `TRAEFIK_IMAGE`, change `TraefikVersion`
in `internal/dnsprovider/gen/main.go` and run `scripts/generate-dns-providers.sh`
(it needs the Go module proxy; it downloads Traefik's and lego's modules into the
module cache and does not touch `go.mod`). Two tests catch a forgotten step:
`TestTraefikVersionMatchesImage` (offline) and `TestGeneratedFileIsCurrent`, which
regenerates the list and compares it; it skips without network unless
`HPM_REQUIRE_LEGO=1` or `HPM_REQUIRE_TRAEFIK=1` (the CI gate) is set.

### How the container is supervised

`/init` (s6-overlay) runs as root and starts, in order: the oneshot `init-data`
(`chown -R hpm:hpm /data`), the longrun `traefik`, then the longrun `panel`
(depends on `traefik`). Both longruns drop to the user `hpm` (uid and gid 10001)
with `s6-setuidgid`. `S6_KEEP_ENV=1` gives them the image's `HPM_*` variables.
Service definitions live in `packaging/rootfs/etc/s6-overlay/s6-rc.d/<name>/` and
are listed in the `user` bundle (`user-bundles.d/user/contents.d/`, the layout of
s6-overlay 3.2.3.2); at runtime the service directories are `/run/service/<name>`.

- **Traefik waits for its config.** `traefik/run` loops with a log line every 30
  seconds until `/data/traefik.yml` exists (the Panel writes it atomically at
  start), so it never crash-loops before the Panel has run.
- **Readiness means "controllable".** `traefik/run` signals readiness through
  `notification-fd` right after it set the permissions below, not when Traefik is
  listening. If it waited for the file, the Panel (which depends on it and writes
  the file) would deadlock.
- **Restarts.** With `HPM_TRAEFIK_CONTROLLER=s6` (set by the image) the Panel runs
  `s6-svc -r /run/service/traefik`. Only root may control a service by default, so
  `traefik/run` runs `s6-svperms -G hpm /run/service/traefik`, granting control of
  that one service to group `hpm`. This was exercised against the real
  s6-overlay 3.2.3.2 binaries (a user in the group could `s6-svc -r`, a user
  without the grant got "Permission denied").
- **`traefik.env`** (DNS credentials, architecture 7.6) is written by the Panel into `/data`
  with mode 0600. `traefik/run` reads it line by line (never sourced), skips lines whose
  name is invalid or is `PATH`, `LD_*` or `TRAEFIK_*`, and exports the rest before it
  execs Traefik. Run as root, so a file owned by `hpm` with mode 0600 is readable. Tried
  with dash and bash against a hostile file (`$(...)` in a value, `PATH=`, `LD_PRELOAD=`,
  no final newline); BusyBox ash was not available to test, but the script uses only POSIX
  constructs.

### Privileged ports without root (the capability decision)

Traefik binds 80 and 443 as uid 10001. The Dockerfile runs
`setcap cap_net_bind_service=+ep /usr/local/bin/traefik` (Alpine packages
`libcap-setcap` and `libcap-getcap`, as listed for Alpine 3.24).
File capabilities are applied when the binary is executed, so they survive the
uid change that `s6-setuidgid` makes; only Traefik has the capability, not the
Panel and not the shell scripts. Alternatives considered: running Traefik as root
(rejected: it parses untrusted requests), `net.ipv4.ip_unprivileged_port_start=0`
in the container (Docker 20.10 and later already sets it for containers on the
default network, so ports 80 and 443 usually work even without the capability, but
the image should not depend on a runtime default), and ambient capabilities
(`s6-setuidgid` does not set them). Consequences: a container started with
`cap_drop: [ALL]` cannot exec Traefik (the kernel refuses a file capability that is
outside the bounding set), and `no-new-privileges` ignores the file capability.
For those, keep `NET_BIND_SERVICE` (`cap_add`) or move the published ports.
s6-overlay's own init stays root; the Panel and Traefik do not.

### What was and was not verified (slice 2.8)

The image was **never built or run** when slice 2.8 was written: its authoring
environment had no Docker daemon. What was verified: the Go controller (unit
tests, with mutations); `sh -n` on every script; the Dockerfile with BuildKit's
own parser; the s6 service definitions with `s6-rc-compile` from the pinned
tarball; the restart permission grant with the real `s6-supervise`/`s6-svc`; the
web and Go stages' commands with the Dockerfile's exact COPY set for amd64 and
arm64; `flow.sh` against a Panel and a real Traefik; `smoke.sh`'s control flow
against a fake `docker`; every pinned digest and sha256 against the registry and
the release. The `docker` job in `.github/workflows/ci.yml` builds and
tests the real image.

## The release pipeline (slice 7.2)

A `vX.Y.Z` tag (or `vX.Y.Z-rc.1`, any suffix) builds a release. Both workflow files
below are in `.github/workflows/` and have run: `release.yml` on the tags
`v0.0.1-rc.1` and `v0.0.1-rc.2`, `ci.yml` on every push. Try a throwaway prerelease
tag first for a change to the pipeline (it moves no floating image tag).

| Path | What it is |
|---|---|
| `.goreleaser.yaml` | Binaries, archives, `checksums.txt`, prerelease handling |
| `.github/workflows/release.yml` | The tag workflow: job `release` (GoReleaser) and job `docker` (buildx, push to GHCR) |
| `.github/workflows/ci.yml`, job `release-snapshot` | The same build on every pull request, nothing published; it also runs the package checks below |
| `scripts/release-tags.sh`, `release-tags_test.sh` | Which image tags a release tag gets, and its test |
| `scripts/check-release-dist.sh` | Checks a snapshot's `dist/` (both archives, checksums, version stamped, clean work tree) |

**GoReleaser** is pinned to v2.20.3 (`goreleaser-action` `version:`). It builds
`CGO_ENABLED=0 -trimpath` linux amd64 and arm64 binaries from `./cmd/homelab-proxy-manager`,
tar.gz archives and `checksums.txt`, and sets `internal/version.Version` to the tag
without its `v` (`-X .../internal/version.Version={{ .Version }}`). `release.prerelease: auto`
makes a tag with a suffix a GitHub prerelease. The frontend is built once in
`before.hooks` (`npm ci` and `npm run build` in `web/`); `web/dist` is ignored
except `placeholder.txt` (see "`web/dist` and the placeholder"), so the work tree
stays clean, which GoReleaser would not notice but `check-release-dist.sh` does,
including a later `.gitignore` rule that would ignore the placeholder.

**The image** is built with `docker buildx` (`docker/build-push-action`), not with
GoReleaser's `dockers_v2`: that expects prebuilt binaries in its build context, and
our Dockerfile compiles the Panel itself in its own stages. The job repeats the build
and smoke-test steps of the `docker` job in `ci.yml`, then logs in to GHCR with
`GITHUB_TOKEN` and pushes `linux/amd64,linux/arm64` (QEMU for the arm64 stages that
run commands). Tags come from `scripts/release-tags.sh`: `X.Y.Z` always, `X.Y` and
`latest` only when the tag has no suffix, so `v1.2.3-rc.1` never moves them; the
script refuses anything that is not `vX.Y.Z[-suffix]`.

**Try it locally** (needs Go 1.27.4 for `go install`, or download the release binary):

```bash
go install github.com/goreleaser/goreleaser/v2@v2.20.3
goreleaser release --snapshot --clean --skip=publish,sign
scripts/check-release-dist.sh
scripts/release-tags_test.sh
```

A snapshot version looks like `0.0.0-SNAPSHOT-<sha>` without a tag. To see a real
version, create a local tag, run `goreleaser release --clean --skip=publish,sign,validate`
and delete the tag again.

**Signing.** `.goreleaser.yaml` has a `signs:` block that signs `checksums.txt` with
cosign keyless (`checksums.txt.sigstore.json` is uploaded with the release), and the
`docker` job of `release.yml` signs the pushed image by digest with `cosign sign`.
Both use the run's OIDC token (`id-token: write`), so there is no key or secret. Users
verify with the commands in `docs/verifying-releases.md`. The snapshot job and local
runs pass `--skip=sign`. `scripts/cosign-verify_test.sh` checks the flags with a
throwaway key (keyless needs Sigstore services); it skips without cosign, and
`HPM_REQUIRE_COSIGN=1` makes a missing cosign a failure. To try the `signs:` block
locally, put a `cosign` wrapper that adds `--key`, `--use-signing-config=false` and
`--tlog-upload=false` first on `PATH` and run
`goreleaser release --snapshot --clean --skip=publish`. Keyless signing ran for the
first time with the tag `v0.0.1-rc.2` (both jobs green); checking the signatures with
cosign is still a manual step (the Sigstore services are not reachable from the
authoring sandbox).

Nothing in the repository names the newest version, so a release needs no commit: tag
`main` and push the tag. Keep it that way: the compose example uses `latest`, the guides
say `X.Y.Z`, and `install.sh` asks GitHub for the newest release.

A stable tag may sit on the same commit as its last release candidate:
`git.prerelease_suffix` in `.goreleaser.yaml` makes GoReleaser pick the stable tag there. The
generated notes start from the tag before that commit, so for a stable release edit them to
cover everything since the previous stable one.

## Linux packages (slice 7.3)

The `nfpms:` block of `.goreleaser.yaml` (nfpm v2.49.0, vendored by GoReleaser v2.20.3)
builds `homelab-proxy-manager_<version>_<arch>.deb` and `.rpm` for amd64 and arm64
in the same run as the archives. The design is in `docs/architecture.md` section 10.

| Path | What it is |
|---|---|
| `packaging/linux/systemd/` | The four units (Panel, Traefik, path, restart oneshot) |
| `packaging/linux/homelab-proxy-manager.env` | Installed as `/etc/homelab-proxy-manager/homelab-proxy-manager.env`, `config\|noreplace` |
| `packaging/linux/scripts/` | `postinstall.sh`, `preremove.sh`, `postremove.sh` (deb and rpm argument conventions both) |
| `packaging/linux/copyright`, `changelog`, `README.Traefik` | Documentation files (the changelog is gzipped by a `before` hook into the git-ignored `packaging/linux/changelog.gz`) |
| `.github/workflows/ci.yml`, job `release-snapshot` | After the snapshot: `scripts/check-packages.sh`, non-blocking lintian and rpmlint |
| `scripts/check-packages.sh` | Unpacks every package in `dist/` and checks contents, modes, scripts and units |

Try it: `goreleaser release --snapshot --clean --skip=publish,sign`, then
`scripts/check-packages.sh`, `lintian dist/*.deb`, `rpmlint dist/*.rpm`.
`dpkg-deb -c`/`-I` and `rpm -qplv --scripts` show contents and scripts.

Things that bit before, so they are tested rather than remembered: the state directory
must not be in the package; a path unit must activate the restart oneshot, not Traefik;
`dpkg -i` over a modified conffile with a changed default fails without a terminal
unless `--force-confold` is given (slice 7.4 tests install, upgrade and removal on
real systems; 7.3 only checks the built files); never glob `/etc/homelab-proxy-manager/*`.
Lintian reports nothing today (three tags are overridden in `.goreleaser.yaml` with a
reason each); the `copyright` file declares the MIT license (Debian name: Expat) with the full text, and the packages ship the license text as `/usr/share/doc/homelab-proxy-manager/LICENSE`.
`rpmlint` is informational only and was not run locally (its Python `rpm` module is
missing on the dev sandbox).

## Testing the packages on real systems (slice 7.4)

`scripts/check-packages.sh` (slice 7.3) only unpacks the packages. This slice installs
them, with systemd as PID 1, in a container of every supported distribution on both
architectures. The authoring sandbox has neither a Docker daemon nor systemd, so the
matrix runs only on GitHub. The jobs are `package-fixtures` and `package-install` in
`.github/workflows/ci.yml` (pushes to `main` only), plus `verify-release-assets` in
`.github/workflows/release.yml`. Read each leg's job summary: it lists the facts the
test records (`FINDING` lines).

| Path | What it is |
|---|---|
| `packaging/test/build-fixtures.sh` | Builds two package versions with GoReleaser, from generated copies of `.goreleaser.yaml`: `old` = `0.9.0-rc.1`, `new` = `0.9.0` whose env file has one more default line. The packages are built once, on amd64, and installed on both architectures (pure Go) |
| `packaging/test/run-in-container.sh` | Starts the container (`--privileged --cgroupns=host`, writable `/sys/fs/cgroup`, tmpfs on `/run`, `/run/lock`, `/tmp`), waits for `running` or `degraded`, runs the test in it |
| `packaging/test/install-test.sh` | The test, POSIX sh, runs inside the container (see its header for the seven steps) |
| `packaging/test/fetch-traefik.sh` | Downloads the Traefik pinned in `internal/traefiktest/pin.go` and checks its sha256 there |
| `packaging/test/maintainer-scripts_test.sh` | Runs on any machine: the `$1` conventions of the three maintainer scripts against stub `systemctl`, `useradd`, `getent` |
| `packaging/test/install-script_test.sh` | Runs on any machine: when `packaging/linux/install.sh` installs, updates, keeps or puts back Traefik, against stub `curl`, `dpkg`, `systemctl` |
| `packaging/test/units_test.sh` | Runs on any machine: the directives of the unit files, each in its section. Not in CI, where `scripts/check-packages.sh` checks the new ones in the built packages |
| `scripts/check-release-assets.sh` (+ `_test.sh`) | After a release is published: every name in `checksums.txt` exists as an asset, and the checksums pass |

Run the parts that need no container locally: `packaging/test/maintainer-scripts_test.sh`,
`packaging/test/install-script_test.sh`,
`scripts/check-release-assets_test.sh`, and
`packaging/test/build-fixtures.sh /tmp/fx` (needs `goreleaser`; set
`BUILD_FIXTURES_SKIP_BEFORE=1` when `web/dist` and `packaging/linux/changelog.gz` already
exist) followed by `scripts/check-packages.sh /tmp/fx/new`. With Docker and a Traefik from
`fetch-traefik.sh`:
`TRAEFIK_VERSION=3.7.19 packaging/test/run-in-container.sh almalinux/9-init rpm /tmp/fx /tmp/traefik/traefik`
(an image that has no init needs the fifth argument, a script that installs systemd and
ends in `exec`; see the matrix).

**The matrix** (10 legs): Debian 12, Ubuntu 22.04, AlmaLinux 9, Rocky 9 and Fedora, each
on `ubuntu-24.04` and `ubuntu-24.04-arm` (never `ubuntu-latest`, which moves to 26.04).
Images are pinned by digest. `jrei/systemd-debian:12` and `jrei/systemd-ubuntu:22.04` are
published for amd64 only (Docker Hub, 2026-12-01), so the arm64 legs use the official
`debian:12` and `ubuntu:22.04` and install systemd when the container starts, the same
way Fedora (no init image) always does. To bump an image: take the digest of the
multi-arch index from Docker Hub (`GET https://hub.docker.com/v2/repositories/<repo>/tags/<tag>`,
field `digest`) and change it in every row that uses the image.

**What the test proves, per target:** install creates the system user (home is the data
directory, shell `nologin`), the units, the env file and the docs, enables three units and
starts nothing, and does not create `/var/lib/homelab-proxy-manager`. Started as the
README says, the Panel runs as its user, `StateDirectory=` creates the data directory as
`user:user 0750`, the Panel writes `traefik.yml` and answers `/api/status`. Without a
Traefik the unit fails with the message that says how to install it. With the real
Traefik (the pinned version, not a stub) the unit starts from the Panel's own
`traefik.yml`, its API reports the pinned version, it runs as the service user with
`CapAmb`/`CapEff` exactly `CAP_NET_BIND_SERVICE` and listens on 80 and 443. The path unit
restarts it after an in-place write and after an atomic `mv` of `traefik.yml` and of
`traefik.env`, not after an unrelated file, and not when Traefik was stopped. An upgrade
from the rc to the final version (so `~` ordering is exercised) keeps a local edit of the
env file, offers the new default as `.dpkg-dist` (deb, installed with `--force-confold`)
or `.rpmnew` (rpm), restarts the running Panel and Traefik, and leaves secret, database
and user alone. Removal stops and disables the units and removes them and the binary but
keeps `/var/lib/homelab-proxy-manager`, the user, and the env file; `dpkg -P` then removes
`/etc/homelab-proxy-manager`; a reinstall starts on the kept data.

### What the 7.4 work found (and what is still open)

Checked here, without a container:

- **GoReleaser and nfpm write `~` into the prerelease package VERSION** in both formats,
  and by default also into the file names (`homelab-proxy-manager_0.9.0~rc.1-1_amd64.deb`).
  GitHub stores a release asset with `.` for `~`, which the first release (v0.0.1-rc.1)
  showed: `checksums.txt` listed names the release did not have, so
  `sha256sum --check --ignore-missing` would have skipped four of six files. The nfpms
  `file_name_template` therefore replaces `~` with `.` in the FILE name
  (`homelab-proxy-manager_0.9.0.rc.1-1_amd64.deb`, `homelab-proxy-manager-0.9.0.rc.1-1.x86_64.rpm`);
  the package's Version stays `0.9.0~rc.1-1`, and `scripts/check-release-dist.sh` fails on
  any `~` in a file name in `dist/`. `0.9.0~rc.1-1` sorts before `0.9.0-1` in dpkg (`dpkg --compare-versions`) and rpm
  (`rpm.vercmp`), so the rc-to-final upgrade the test performs is a real upgrade.
- **rpm and a modified `%config(noreplace)` file** (rpm 4.18.2, run with `--root`,
  `--noscripts` in a scratch root): an upgrade whose shipped default changed keeps the local
  file and writes `homelab-proxy-manager.env.rpmnew`; **removal (`rpm -e`) renames the
  modified file to `homelab-proxy-manager.env.rpmsave`**, so after `dnf remove` the env
  file is no longer at its path, and a reinstall installs the shipped default again. dpkg
  keeps a conffile on `dpkg -r`. This is how rpm treats config files, not a defect of the
  package; the content is kept under the `.rpmsave` name and the test accepts either.
- **Docker Hub:** `rockylinux/rockylinux:9-ubi-init` exists (amd64, arm64, ppc64le, s390x);
  `almalinux/9-init` has amd64 and arm64; the official `fedora:latest` was Fedora 45 and has
  amd64 and arm64; the two jrei images are amd64 only (see above).

Not settled until the matrix has run (each shows up as a failure or a `FINDING` line):
whether the flag set brings up systemd on a real runner for every image; Fedora's
install-then-`exec` init; arm64 behaviour; the rpm scriptlet arguments under systemd (the
test checks their effects, not the arguments: a `%preun` that wrongly saw `$1 = 1` on
removal would leave units running and fail "is stopped"; the arguments themselves are
tested by `maintainer-scripts_test.sh`); **SELinux**: the runners' kernel has no SELinux, so a
Fedora or Rocky container runs unconfined and `StateDirectory=` and
`/usr/local/bin/traefik` under `init_t` are *not* tested. Each leg prints a `selinux:`
finding saying so. Check once by hand on a real Fedora or RHEL 9 host
(`getenforce`, `ausearch -m avc -ts recent` after starting both units; a `traefik` copied to
`/usr/local/bin` gets `bin_t`, which a service may execute). Whether GitHub keeps `~` in uploaded asset names is settled:
it does not (see above); `verify-release-assets` still checks every release.

`dnf install ./x.rpm` and `apt install ./x.deb` are not exercised: the test uses `rpm -i/-U/-e`
and `dpkg -i/-r/-P`, which have no repository metadata or network in the way. A deb upgrade
without `--force-confold` over an edited env file with a changed default fails on a
non-interactive stdin; the test does not repeat that failure, it only asserts that the new
default really differs between the two versions (otherwise both formats keep the file
trivially).

## Third-party notices

MIT, BSD and Apache-2.0 all ask that their notice travels with every redistribution,
so everything we ship carries the licenses of what is inside it. Two generated files,
both **committed**:

| File | Covers | Ships in |
|---|---|---|
| `THIRD-PARTY-NOTICES` | The Panel binary: the Go standard library, the Go modules `go list -deps ./cmd/homelab-proxy-manager` reports (both release architectures), and the npm packages that really are in the Vite bundle | the release archives, the `.deb` and `.rpm` (`/usr/share/doc/homelab-proxy-manager/`), the Docker image |
| `packaging/THIRD-PARTY-NOTICES.docker` | What only the Docker image adds: Traefik (its license and the Go modules of `./cmd/traefik` at the pinned version), s6-overlay, and a statement about the Alpine base image | the Docker image, with `LICENSE` and the file above, in `/usr/share/licenses/homelab-proxy-manager/` |

The `.deb` and `.rpm` do not contain Traefik (the install script downloads it from Traefik;
we do not redistribute it), so they carry only the first file.

**Generator.** `go run ./scripts/notices` (`scripts/notices/`, Go standard library only)
rewrites both files; `-check` compares instead of writing; `-set panel|docker` limits it.
It replaces Google's go-licenses, which fails with the current Go ("Package archive/tar
does not have module info"). It needs `npm ci` done in `web/` and network access for the
Go proxy (it downloads Traefik's module into your module cache and lists its
dependencies in a temporary copy, which can take a minute the first time). Output is
deterministic: no timestamps or paths, components sorted, and components whose license
files are byte-identical share one printed text.

- *Go modules*: the license files of each module directory (`LICENSE*`, `COPYING*`, `NOTICE*`,
  `PATENTS`, ...) are read verbatim; the SPDX id comes from the text (there is no metadata).
  A text the classifier does not recognize is an error on purpose. `NOTICE` files are
  printed after the license (Apache-2.0 section 4(d)).
- *npm*: `vite build --sourcemap` runs into a temporary directory and the packages named in the
  source maps are the ones in the bundle; to those it adds the CSS packages that
  `web/src/*.css` imports, the direct `dependencies` of `web/package.json` and `vite` (it inlines
  its module-preload helper). Build tools (`typescript`, `lightningcss`, `detect-libc`, ...) are
  not in the bundle and are not listed. The license is the SPDX expression of the package's own
  `package.json`.
- *s6-overlay*: the release tarballs hold binaries only, so the license of each program is a
  committed copy in `packaging/notices/s6-overlay/` (from the project's repository at the tag),
  listed in `components.txt` with its version.
- *Alpine*: only a statement (packages are under their own licenses, GPL among them; where to
  find each package's license and source). It cannot be generated without the image.

**Allowlist.** `scripts/notices/license.go` (`allowed`) names the licenses a component may carry:
MIT, BSD-2/3-Clause, ISC, 0BSD, Apache-2.0, CC0-1.0, public domain (SQLite) and MPL-2.0. Any
other license, GPL and AGPL included, an unrecognized text, or a component without a license
file fails the generator, which lists every offender. Adding a license there is a review
decision: read the text and our use first. MPL-2.0 is allowed only for unmodified files and
the notices print a source pointer for each such component (Traefik has about twenty, from
HashiCorp and nrdcg; the Panel has none). A few license-like files are included but not
classified (`ancillaryExempt`: `PATENTS`, `COPYRIGHT`, `LICENSE.docs`, modernc's
`LICENSE-3RD-PARTY.md`, `LICENSE-LOGO`); the module's main license file always is.

**Why committed, and the check.** The files are inputs to the archives, the packages and the
image, which are built in places with no Node, no Go proxy or no repository history, and a
reviewer sees a license change in the diff. The price is that they can go stale, so
`scripts/check-notices.sh` (run `scripts/check-notices_test.sh` to see it fail on a stale,
edited and missing file) fails when `go run ./scripts/notices` would write something
different, like `scripts/generate.sh` plus `git diff` does for generated code. The CI job is
`notices` in `.github/workflows/ci.yml`. The archives and
packages are checked by `scripts/check-release-dist.sh` and `scripts/check-packages.sh`
(the files must be there and equal the committed ones); the image by the existing `docker`
job, which builds it on every push (its `COPY` fails if a file is missing).

**When something changes.**

- A Go or npm dependency changed (`go.mod`, `web/package-lock.json`, an import): run
  `go run ./scripts/notices` and commit both files. If it fails on a license, read it
  before touching the allowlist.
- The Traefik pin changed (`TRAEFIK_IMAGE` in the Dockerfile, `internal/traefiktest/pin.go`): run
  the generator; it reads the version from the Dockerfile.
- The s6-overlay pin changed (`S6_OVERLAY_VERSION`): unpack the new tarballs, read the program
  versions in `package/admin/` (and `conf/versions` of the s6-overlay repository at the tag for
  skalibs), update `packaging/notices/s6-overlay/components.txt` and the `*.COPYING` files, then
  run the generator. It refuses to run while the s6-overlay line differs from the Dockerfile.
- The Alpine base or the `apk add` list changed: the generator prints the package names from
  the Dockerfile; re-read the paragraph in `scripts/notices/main.go` if the licenses involved change.

**Not covered.** Traefik's dashboard is JavaScript built from `webui/` of the Traefik repository
and its packages are only pointed to, not reproduced; Traefik's nested module
`github.com/traefik/traefik/dynamic/ext` is not in the module zip, so its own imports are not
listed (the generated file says so); the licenses of the Alpine packages are described, not
reproduced. The Docker image was never built here (no Docker daemon). None of this is legal
advice.

## User documentation (slice 7.6)

The README and `docs/user/` are for people who run the Panel; `docs/architecture.md`
and this file are for people who change it. Keep them apart: put install, operating
and troubleshooting text in `docs/user/`, and design reasons here or in the architecture.
`docs/verifying-releases.md` is user documentation too (it predates the `user/` folder
and the release workflow and scripts refer to it by that path).

`scripts/check-docs.sh` is the cheap check (bash and python3, no network, no Docker):
every relative link and `#fragment` in the README and the user docs resolves, and the
facts the docs repeat equal their source: the Traefik version and its two sha256 values
(`internal/traefiktest/pin.go`), the image name and ports (compose example, Dockerfile),
the default paths and the three settings (`packaging/linux/`), the `HPM_*` variables
(they must exist in code or packaging), the subcommands (the usage text of
`cmd/homelab-proxy-manager/cli.go`) and the rpm and dpkg flags (the install test). It does
not run the commands; the package matrix (7.4) and the image smoke test (2.8) do that for
the install paths. `scripts/check-docs_test.sh` breaks a copy of the docs in eleven ways and
requires the check to notice each. The `docs` job in `.github/workflows/ci.yml` runs both
scripts on every push to `main` and pull request.
When you change a documented value (a path, a port, a flag, the pinned Traefik), run
`scripts/check-docs.sh` and update the docs in the same change.

### Screenshots

The images in `docs/images/` are generated, not hand-made. `node scripts/screenshots/capture.mjs`
builds the frontend and the binary, starts the Panel against a fake Traefik with a throwaway
database, seeds sample data (example domains only) and writes the PNGs with Chromium.
Re-run it after a visible UI change and commit the new images.
