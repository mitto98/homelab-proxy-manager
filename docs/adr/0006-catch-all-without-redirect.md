# Unknown domains get a page or a service, not a redirect

An entrypoint can answer requests for domains no enabled host serves with a fallback page or by forwarding them to one upstream. The default stays Traefik's plain 404. The setting belongs to the entrypoint because there can only be one answer per listener, and because a LAN and a public entrypoint may want different ones.

Traefik cannot serve a page by itself, so the Panel serves it on its existing listener. A `replacePath` middleware sends every such request to that one page, so the Panel's login and API are not exposed.

## Consequences

- The page needs the Panel to be running; Traefik answers 502 otherwise. Hosts are not affected.
- Forwarding exposes the service under any name, without an Access List. The form says so.
- No certificate is requested for unknown names, so HTTPS visitors may see a certificate warning first. Asking for certificates on demand would let anyone use up Let's Encrypt's rate limits.
- A disabled host's domains count as unknown.

## Considered

- **A redirect.** It changes the address the visitor typed, and a permanent one is remembered by browsers and hides a host added later. The page and forwarding cover the need.
- **A kind of host without domains.** It would need a rule against two of them on one entrypoint.
- **A separate loopback listener for the page.** Stronger isolation, but one more port to configure and to keep free of clashes.
