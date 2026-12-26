# Catch-all for unknown domains, and router priority

Decision and alternatives: [ADR 0006](../adr/0006-catch-all-without-redirect.md).

## Behaviour

- `passthrough` was added later: see [catch-all-passthrough.md](catch-all-passthrough.md).
- Each entrypoint has catchAll: none (default, Traefik's 404) | page | forward. No redirect option.
- It answers domains no ENABLED host serves on that entrypoint, over HTTP (if it has an HTTP port) and HTTPS. A disabled host's names count as unknown. A host on another entrypoint only also counts as unknown here.
- Precedence: exact domain > wildcard domain > catch-all, always, whatever the rule lengths.
- An enabled host without a certificate is not served over HTTPS, so its names count as unknown there.
- No certificate is ever requested for the catch-all (HTTPS router is `tls: {}`, no certResolver).
- page: fixed neutral HTML page, status 404, not mentioning the Panel, product or hosts; nothing else of the Panel (login, API, SPA) reachable through it.
- forward: catchAllScheme/Host/Port upstream, optional skip TLS verify (https only). Original Host header and path pass through.

## Validation/normalisation (model.Entrypoint Normalize/Validate)

- CatchAll "" -> none. Unless forward: scheme "http", host "", port 0, skip false. scheme "" -> http; scheme/host trimmed and lower-cased; skip cleared unless https.
- Errors use fields catchAll, catchAllScheme, catchAllHost, catchAllPort. Host rules are those of validateUpstreamHost; port 1..65535.
- PUT replaces: absent catchAll -> none. Migration 0016 adds the columns; existing entrypoints get none.

## Rendering (internal/render)

- Exact-domain routers keep their names (host-N-ep-M-http / -https) and have NO priority key (Traefik default = rule length, always >= 9), so existing golden files do not change for exact-only hosts.
- Wildcard routers: priority 2. A host with only wildcards keeps the normal router names. A host with both kinds gets two routers per listener: exact ones under the normal name, wildcard ones as host-N-ep-M-wildcard-http / -https; both share service, middlewares and TLS block (tls.domains unchanged, one certificate). Applies to Proxy and Redirection Hosts, Force HTTPS included.
- Catch-all routers: ep-N-catchall-http / ep-N-catchall-https, rule PathPrefix(`/`), priority 1. Forward: service ep-N-catchall (skip-tls-verify transport when asked). Page: shared service "fallback-page" -> PanelURL, shared middleware "fallback-page" = replacePath fallback.Path.
- With no hosts but a catch-all, http section must still be valid; with neither, still "{}". Model.Validate must accept these.
- internal/traefik/status.go must recognise the -wildcard- router names as the host's.

## Fallback page (internal/fallback, mounted in internal/api at fallback.Path for every method, before the SPA; not under /api, no session)

- 404, text/html; charset=utf-8, Cache-Control: no-store, Content-Security-Policy default-src 'none' (inline style allowed), nosniff; HEAD has no body; self-contained, light and dark.
- PanelURL(listen): ":81" "0.0.0.0:81" "[::]:81" -> http://127.0.0.1:81; a specific address is kept, IPv6 bracketed; malformed or port 0/empty -> error. main.go passes it to apply.New via WithPanelURL.

## Frontend entrypoint form

Section "Requests for unknown domains", options "Traefik's 404" / "Show a fallback page" / "Forward to a service"; upstream fields only shown for forward, with a warning that the service becomes reachable under any name on this entrypoint, without an Access List; a note that HTTPS names no certificate covers show a browser warning first. Server 400s land on the right field. Viewer read-only. EntrypointsSection shows what the catch-all does.
