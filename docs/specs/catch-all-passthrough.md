# TLS passthrough for unknown domains

A fourth catch-all answer, `passthrough`, next to those of [catch-all.md](catch-all.md). Approved: catch-all only (no passthrough on Proxy Hosts), plain HTTP redirects to HTTPS, optional PROXY protocol that is off by default.

## Behaviour

- On HTTPS, a connection whose name (SNI) no enabled host serves over HTTPS goes to `catchAllHost:catchAllPort` still encrypted. The upstream presents its own certificate and does its own TLS. This includes connections without SNI, and the names of disabled hosts and of hosts without a certificate.
- Hosts with a certificate, exact and wildcard, always win and keep their own certificate.
- On HTTP (if the entrypoint has an HTTP port), unknown domains are redirected to HTTPS on the public HTTPS port. The redirect is temporary (302), so a browser does not remember it when a host is added later. Hosts keep their own HTTP behaviour.
- `catchAllProxyProtocol` (default false) sends the visitor's address with PROXY protocol version 2. An upstream that does not expect it refuses every connection.
- Existing entrypoints do not change.

## Limits (documented, not enforced)

- Traefik answers TLS-ALPN-01 challenges itself on every TLS entrypoint, so the upstream cannot use that challenge. HTTP-01 reaches it only through the redirect to HTTPS, so the upstream must answer the challenge on HTTPS (Traefik does not), the public port must be 443, and no Certificate Resolver of the Panel may use HTTP-01 on the same entrypoint. DNS-01 always works.
- A browser may reuse a connection for every name its certificate covers. When the upstream and a host of the Panel share a wildcard certificate, requests can reach the wrong side, in both directions.
- Nothing is read from the traffic: no access log entry, Access List or headers.

## Subtask A: model, store, API

Owns `internal/model/entrypoint.go`, `internal/store/entrypoints.go`, `internal/api/entrypoints.go`, `migrations/0017_*.sql` and new test files `*_passthrough_test.go` in those packages.

- Normalize: for `passthrough`, trim and lower-case the host, reset scheme to `http` and skip verify to false; keep host, port and PROXY protocol. PROXY protocol is cleared for every other answer.
- Validate: `passthrough` needs a valid host (field `catchAllHost`, rules of `validateUpstreamHost`) and port 1 to 65535 (field `catchAllPort`). The error for an unknown answer names all four.
- Migration 0017 allows `passthrough` and adds `catch_all_proxy_protocol INTEGER NOT NULL DEFAULT 0 CHECK (... IN (0, 1))`. SQLite cannot change a CHECK, so: add a column with the new CHECK, copy, drop `catch_all`, rename. Do not rebuild the table (host rows refer to it). Existing values and host links survive.
- API: round trip on create, update, get and list; PUT without the field stores false.

## Subtask B: renderer

Owns `internal/render/` (new tests in `passthrough_test.go`, `passthrough_live_test.go`, golden files).

- TCP router `ep-N-catchall-tls`: rule ``HostSNI(`*`)``, the entrypoint's websecure, service `ep-N-catchall`, `tls: {passthrough: true}`. TCP service `ep-N-catchall`: one server, `net.JoinHostPort(host, port)`; `serversTransport: proxy-protocol` when asked, with the shared TCP transport `proxy-protocol` (`proxyProtocol: {version: 2}`), rendered only when used.
- No HTTP router `ep-N-catchall-https`: Traefik would always prefer it over the TCP router.
- HTTP router `ep-N-catchall-http` when there is an HTTP port: rule and priority as the other catch-alls, service `noop@internal`, middleware `ep-N-catchall-redirect` (redirectScheme https, `permanent: false`, port as `redirectToHTTPS` does it from the public HTTPS port, or the HTTPS port when that is 0).
- HTTPS-only entrypoint with no hosts: the file has a `tcp` section and no `http` section, and Traefik loads it.
- Every other configuration renders the same bytes as before.
- Validate also refuses, in the TCP section: an empty rule, no entrypoints, a missing service, a service without servers or with an empty address, a missing transport.
- Live (real Traefik, real TLS upstream with its own certificate): unknown name and no SNI get the upstream's certificate and answer; exact and wildcard hosts with a certificate keep the Panel's; a host without a certificate passes through on HTTPS; HTTP gets 302 to the right port; an HTTP host still wins on HTTP; with PROXY protocol the upstream receives a v2 header with the client's address, and none when it is off.

## Subtask C: web interface

Owns `web/src/entrypoints/`, `web/src/components/entrypoints/`, `web/e2e/15-catch-all.spec.ts` (or a new spec file).

- Option "Pass TLS through to a service" (value `passthrough`), after "Forward to a service". It shows "Upstream host" and "Port" only, and the switch "Send the visitor's address (PROXY protocol)" with the hint "Turn it on only if the service expects it; otherwise every connection fails."
- Note (test id `catch-all-passthrough-note`): "The service uses its own certificate, and the Panel cannot read or restrict this traffic. Requests on HTTP are redirected to HTTPS."
- The warning `catch-all-warning` shows for passthrough too. The note about browser certificate warnings (`catch-all-https-note`) does not; the one about hosts without a certificate does.
- Validation of host and port as for `forward`. Switching between forward and passthrough keeps host and port. Fields the answer does not use are sent cleared.
- Entrypoint list: "Pass TLS to host:port" (IPv6 in brackets).
- Viewers see it read-only.
