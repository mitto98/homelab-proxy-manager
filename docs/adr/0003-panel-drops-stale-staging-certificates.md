# The Panel removes stale staging certificates from `acme.json`

When a host stops using a Let's Encrypt staging resolver, because it moved to another resolver or because the resolver's staging flag was cleared, the apply pipeline removes the staging certificate from `acme.json` and restarts Traefik. Until now the Panel never wrote that file.

Traefik (checked in the 3.7.19 sources, `pkg/provider/acme/provider.go`) requests a certificate only when no certificate it has loaded covers the domain. All resolvers' certificates count, and clearing `caServer` resets the account but keeps the certificates. So the staging certificate was served, and the production one never requested. No Traefik setting or API call changes that.

## Consequences

- Only certificates whose issuer's common name starts with `(STAGING) `, the prefix Let's Encrypt gives its whole staging hierarchy, are ever removed, and only when a name overlaps a domain of an enabled host that has another certificate source. A name an enabled host still gets from a staging resolver does not count, or Traefik would issue it again and every apply would restart it. The rest of the file is carried over as raw JSON.
- The check runs at every apply and at Panel start, so an installation that is already stuck is repaired by upgrading, and a removal that Traefik overwrote with its own copy is repeated by the next apply.
- A host change can now restart Traefik, once, and then reports `X-Traefik-Restarted: true`.
- Traefik reads the file only at start. The systemd path unit watches `traefik.yml`, so the Panel replaces that file, with the same content, to trigger the restart.
- An `acme.json` with an unexpected shape is logged and left alone.
- Moving from production to staging keeps the production certificate: it works, and dropping it would cost rate limit.

## Considered

- **Another resolver name or storage file for staging.** This solves clearing the flag, but not moving a host between two resolvers, because Traefik merges the certificates of all resolvers.
- **Leaving unused resolvers out of `traefik.yml`.** The certificate goes away only when no other host uses the staging resolver.
- **Telling the user to delete the staging resolver.** It works, since Traefik ignores the certificates of a resolver it does not know, but nothing hints at it and it does not cover a cleared flag.
