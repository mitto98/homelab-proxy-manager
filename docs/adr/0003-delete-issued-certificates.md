# An administrator can delete a certificate from `acme.json`

`DELETE /api/certificates/issued/{id}`, the Delete button of the Issued tab, removes one certificate from `acme.json` and restarts Traefik. It is the only write the Panel makes to that file, and it never happens on its own.

It exists because changing where a host's certificate comes from (another resolver, or the resolver's staging option) does not replace the certificate. Traefik (checked in the 3.7.19 sources, `pkg/provider/acme`) requests one only when no certificate it has loaded, from any resolver, covers the domain. It also reads `acme.json` only at start, never removes a certificate from memory, and has a read-only API. So the old certificate has to leave the file, and Traefik has to restart.

## Consequences

- The restart is explicit: the confirmation announces it. Saving a host stays dynamic configuration and does not restart Traefik.
- After a change of resolver the old certificate stays in use until someone deletes it. The host forms and the resolver form say so when the resolver or the staging option changes.
- Until the new certificate arrives the host gets Traefik's default one, and if issuance fails it stays that way. Repeated deletions can hit Let's Encrypt's rate limits. The confirmation mentions both the warning and the limit.
- The `id` is a hash of the entry, so a certificate renewed since the list was loaded is a `404`, not a wrong deletion. The rest of the file is carried over as raw JSON.
- The systemd path unit watches `traefik.yml`, so the Panel replaces that file, with the same content, to trigger the restart.
- Traefik writes the file from memory when it issues or renews a certificate. If that happens between the deletion and the restart, the certificate comes back and has to be deleted again.

## Considered

- **Removing stale certificates automatically when a host is saved.** This needs rules to guess which certificates are stale, and hides a restart of every site behind a host change that is otherwise hot.
- **Another resolver name or storage file for staging.** Does not help when a host moves between two resolvers, because Traefik merges the certificates of all resolvers.
- **The Panel obtaining certificates itself** and handing them to Traefik as files. No restarts, but the Panel would take over challenges, renewal and rate limits.
