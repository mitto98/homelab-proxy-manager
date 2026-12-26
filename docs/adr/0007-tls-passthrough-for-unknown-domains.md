# TLS passthrough is offered for unknown domains only

An entrypoint's catch-all can hand TLS connections to one upstream without decrypting them (`passthrough`), so a second proxy behind this one can serve its own domains with its own certificates. It extends [ADR 0006](0006-catch-all-without-redirect.md).

It is not offered on Proxy Hosts. There it would switch off most of the host's settings (certificate, Access List, HSTS, Force HTTPS), while the catch-all has none of them.

## Consequences

- The Panel cannot restrict, log or change this traffic, and Traefik sees only the server name.
- Plain HTTP is redirected to HTTPS, because passthrough does not exist for it. The redirect is temporary: a permanent one would be remembered by browsers and hide a host added later, the reason ADR 0006 refused a redirect as an answer.
- Traefik answers TLS-ALPN-01 challenges itself, so the upstream cannot use that challenge. `allowACMEByPass` would allow it, but would break the Certificate Resolvers that use it.
- The upstream sees Traefik's address unless the PROXY protocol is on. It is off by default because an upstream that does not expect it refuses every connection.
