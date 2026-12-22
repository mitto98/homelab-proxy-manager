# The Panel serves the private key of a certificate its own CA issued

`GET /api/custom-certificates/{id}/private-key` returns the unencrypted key of a Custom Certificate that a local Certificate Authority signed (`authority_id` is set), for administrators only, with `Cache-Control: no-store`. `GET /api/custom-certificates/{id}/certificate` returns the chain of any Custom Certificate, for every signed-in user: the stored PEM, followed by the authority's certificate when one signed it, because an issued certificate is stored as its leaf alone. The UI offers both as two separate `.pem` files (`<name>-fullchain.pem`, `<name>-key.pem`) on the Custom tab; the key only after a confirmation that says what the file holds.

Until now no API response carried a private key. We make this one exception because the Panel generated that key itself (`POST /certificate-authorities/{id}/issue`), so nobody else has it, and without it a certificate from the Panel's CA can only be used by Traefik. The use case is installing it on another system in the homelab, such as the web interface of Proxmox VE, which asks for a certificate chain and a key. These certificates are never renewed, so a one-off download stays valid until the expiry chosen at issue; after a reissue the files must be downloaded again.

## Consequences

- An uploaded certificate's key is still never returned (`400` with `field: authorityId`): its owner already has it, and serving it would turn the Panel into a way to read keys back.
- A CA's own private key still never leaves the Panel. Only leaf keys are served.
- A key the Panel can no longer decrypt (`secret.key` replaced) is a `400` asking for a reissue, the same answer issuing and reissuing give for an unreadable CA key.
- The key is fetched by the page after the confirmation and saved through an object URL, so a refusal is shown as a toast instead of being saved as a `.pem` file. The chain is a plain link, like the CA certificate download.

## Considered

- **One `.zip` with the chain, the key and the CA certificate.** Proxmox VE has a separate upload field for the chain and for the key, so two files go straight in. Separate files also keep the public chain open to viewers while the key stays admin-only, and need no archive code.
- **A token URL that a script on the other system polls.** Worth it only for certificates that renew on their own; these do not.
- **Serving the keys of ACME certificates from `acme.json`.** They renew every couple of months, so a download goes stale; the Panel also never decodes the key in that file. The other system is better off with its own ACME client.
