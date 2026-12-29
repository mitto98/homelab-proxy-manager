# HTTPS: Let's Encrypt, the DNS challenge and custom certificates

A host serves HTTPS when you pick a **certificate** for it. There are two kinds:

- an **ACME resolver**: Traefik requests and renews a free certificate from Let's
  Encrypt for the host's domains;
- a **custom certificate**: a certificate and private key you uploaded.

A host uses one or the other, not both. Both are managed under **Certificates** in the
sidebar, which has three tabs: **Resolvers**, **Custom** and **Issued**.

## ACME resolvers (Let's Encrypt)

![The Certificates page](../images/certificates.png)


**Certificates**, **Resolvers**, **Add ACME Resolver**:

| Field | Meaning |
|---|---|
| Name | any name, unique ignoring case, at most 64 characters |
| Contact email | where Let's Encrypt writes when a certificate is about to expire |
| Challenge method | how Let's Encrypt checks that you control the domain (below) |
| Use the Let's Encrypt staging environment | issues untrusted certificates from the test authority, which has far higher rate limits. Use it while you try things out and turn it off for real use |

The **Defaults** card above the table pre-fills the email in new resolvers and
pre-selects a resolver for new hosts. It changes no generated file and never restarts Traefik.

Then open a Proxy Host or Redirection Host, choose the resolver in **Certificate**, and
save. The host's status shows `warning` ("Certificate not issued yet") until Traefik has
the certificate, and `active` afterwards. The **Issued** tab lists every certificate
Traefik holds, with its domains and expiry, soonest first. Traefik renews them on its
own; an amber badge there (30 days left or fewer) suggests a renewal is late or failing.

Changing a resolver's email, challenge or staging flag, or adding or deleting a
resolver, **restarts Traefik** (the page tells you so). Sites are unreachable for a
moment. Renaming a resolver does not. A resolver that a host uses cannot be deleted; the
message lists the hosts.

### Replacing a certificate

Traefik keeps using a certificate it already has, even after you choose another resolver
for the host or turn the staging option off. To get a new one, for example when moving
from staging to production, make that change first, then open the **Issued** tab and
delete the old certificate (administrators only). Traefik restarts, so sites are
unreachable for a moment, and requests a new certificate from the host's current
resolver. Until it arrives browsers show a warning. If the old certificate is still
listed afterwards, delete it again: Traefik was saving another one at that moment.

Let's Encrypt issues at most 5 certificates a week for the same domains, so do not delete
production certificates repeatedly.

### The three challenges

| Challenge | What Let's Encrypt does | What you need | Wildcards |
|---|---|---|---|
| **HTTP-01** ("HTTP", the usual choice) | requests a file from `http://<domain>/.well-known/acme-challenge/...` | port 80 of your public address reaches Traefik (container or machine) | no |
| **TLS-ALPN-01** | opens a TLS connection to `<domain>:443` | port 443 reaches Traefik; use it when port 80 is blocked | no |
| **DNS-01** | looks for a DNS TXT record that Traefik creates through your DNS provider | a DNS provider configured in Settings; no open port at all | **yes, the only way** |

The domain must resolve (publicly) to the address where Traefik listens for HTTP-01 and
TLS-ALPN-01. Force HTTPS does not get in the way of HTTP-01: Traefik answers the
challenge path before any host rule.

## Wildcards and the DNS challenge

A wildcard domain such as `*.example.com` needs a **DNS-01** resolver. The wildcard does
not cover `example.com` itself; add that as a second domain of the same host. The Panel
asks Let's Encrypt for one certificate with both names.

**There is one DNS provider for the whole installation** (a limit of Traefik: one
provider per instance), set under **Settings**. All DNS resolvers use it. So all your
wildcard domains must be in zones that this provider can edit. For zones hosted anywhere
else, use CNAME delegation (next section).

Set it up in **Settings**, **DNS challenge provider**:

1. Choose a provider: Cloudflare, DigitalOcean, Hetzner and Route 53 are presets with
   their variables listed; **Other** accepts any provider that Traefik supports, by its
   [lego](https://go-acme.github.io/lego/dns/) name (a list is offered as you type), and
   you add the variables that provider's lego page names.
2. Fill in the variables (for example `CF_DNS_API_TOKEN` for Cloudflare). Variables
   marked optional may stay empty.
3. Save. Traefik restarts to pick up the credentials.
4. Add a resolver with the challenge **DNS-01 (wildcards)**. The option is greyed out
   until a provider exists.

Rules the Panel enforces:

- Values are **write-only**: once saved they are never shown again, not even to an
  admin. Leave a saved variable empty to keep its value; to change it, type the new one.
  They are stored encrypted with `secret.key` and written, in the clear and readable by
  the service user only, to `traefik.env` in the data directory, where Traefik reads them.
- A variable name is upper-case letters, digits and underscore, not starting with a
  digit, and may not be `PATH`, `LD_...`, `HPM_...` or `TRAEFIK_...`; at most 32 variables. A value
  is 1 to 4096 characters, without control characters, leading or trailing spaces, and
  without `"`, `'` and `\`.
- The providers `exec` and `manual` are refused.
- You cannot remove the provider while a DNS resolver exists, and a resolver used by a
  host with a wildcard cannot change its challenge. You can switch to another provider.
- The provider's own documentation says what permissions the token needs; the usual need
  is to create and delete TXT records in the zone.

### CNAME delegation (`_acme-challenge`)

Say your domain `example.org` is hosted at a DNS provider the Panel cannot use (or you do
not want to give a token to), but you do have a zone `example.net` at the provider that
you configured in Settings. Delegate the challenge:

1. At the provider hosting `example.org`, create one record, once:

   ```
   _acme-challenge.example.org.   CNAME   _acme-challenge.example.net.
   ```

   (Any name inside a zone that the Panel's provider controls works as the target.)
2. In the Panel, create a Proxy Host for `example.org` and `*.example.org` with a DNS-01
   resolver as usual. Let's Encrypt and Traefik's ACME library follow the CNAME, so the
   TXT record is written to the target zone `example.net`, at the provider you configured,
   and never to `example.org`.

The wildcard and the bare domain use the same `_acme-challenge.example.org` name, so a
single CNAME serves both. The DNS token then needs rights only on the zone that holds the
target. **This setup has not been tested by the project** (only a mock DNS server was
used; see "Not verified" in [troubleshooting](troubleshooting.md)). If it does not work,
check with `dig +short CNAME _acme-challenge.example.org` that the record is visible and
read Traefik's log.

## Custom certificates

![Custom certificates](../images/certificates-custom.png)


For a certificate you got elsewhere (an internal CA, a commercial certificate, a
Cloudflare origin certificate). **Certificates**, **Custom**, **Add custom certificate**:

| Field | Meaning |
|---|---|
| Name | unique, at most 64 characters; this is how the host form lists it |
| Certificate (PEM) | the server certificate first, then its intermediates, in PEM |
| Private key (PEM) | unencrypted, in PEM. Stored encrypted; never shown again |

The Panel checks that every block is a certificate, that each is signed by the next, that
the first is not expired and has at least one DNS name, and that the key is unencrypted
and matches it. The domains and the expiry are read from the certificate itself.

- Every domain of a host that uses the certificate must be covered by one of its names,
  exactly or by a `*.x` name that covers exactly one label. The check runs when you save
  the host and when you replace the certificate.
- **Nothing renews a custom certificate.** The table shows an expiry badge: amber
  within 30 days, red once expired. Replace the certificate before then: edit it, paste
  the new certificate and, if the key changed, the new key (leave the key empty to keep
  the stored one; the new certificate must match it). Hosts keep using it.
- A certificate that hosts use cannot be deleted; the message names a domain of each
  host. A certificate that no enabled host uses stays encrypted and is not written to disk.
- A host whose own domain list contains a wildcard (`*.example.com`) cannot use a custom
  certificate; it needs a DNS-01 resolver. A custom wildcard certificate can still serve
  hosts with plain names such as `a.example.com`, because it covers them.

## Your own certificate authority

For names that only exist on your network (`nas.home.lan`, `*.apps.home.lan`) Let's
Encrypt cannot help. The Panel can act as a small certificate authority (CA): it signs
certificates for those names, and every device that trusts the CA trusts them too.
**Certificates**, **Authorities**:

![The Authorities tab](../images/authorities.png)

1. **Create CA** (name, common name, years of validity) makes a new root certificate and
   key, or **Upload CA** takes an existing CA certificate and its unencrypted private key
   in PEM. An uploaded certificate must be a single CA certificate, not expired, and the
   key must match it.
2. **Download the certificate** (the icons at the end of a row show their name on hover)
   gives the CA's public certificate (never the key). Install it on every
   device that should trust the certificates: import it into the operating system or
   browser as a trusted root authority.
3. **Issue a certificate** signs a certificate: a name, one or more domains and IP
   addresses, mixed as you like (wildcards such as `*.home.lan`, IPv4 and IPv6 are
   allowed), and the validity in days (at most 825, and never past the CA's own expiry).
   It is saved as a custom certificate, marked "own CA" in the **Custom** tab, and a host
   picks it in its SSL section like any other.
4. **Reissue** (Custom tab) signs a new certificate with a new key for the same domains
   and IP addresses, under the same name, so hosts keep working.

Things to know:

- **Nothing renews automatically.** Reissue before the expiry badge turns red.
- **IP addresses are for devices you open by address**, such as a NAS or a router at
  `https://192.168.1.10`: issue the certificate, download the chain and the key from the
  **Custom** tab and install them on the device. An address covers no domain of a host, so
  a host cannot use a certificate that has only addresses. If the device changes address,
  issue a new certificate. A network such as `192.168.1.0/24` is not accepted.
- A CA that signed certificates that still exist cannot be deleted; the message names
  them. Deleting a CA does not revoke what it signed: there is no revocation list.
- The CA's private key is stored encrypted like every other key and is never returned by
  the API. Whoever holds it can sign certificates your devices trust: protect `secret.key`
  and your backups ([security](security.md), [backup and restore](backup-restore.md)).
- Replacing a certificate from the **Custom** tab with an uploaded one turns it into a
  normal uploaded certificate (it can no longer be reissued).

If you lose `secret.key`, the stored private keys cannot be read: the affected hosts
fall back to Traefik's own default certificate until you upload the certificate again
([backup and restore](backup-restore.md)).

## HSTS, Force HTTPS and redirects

- **Force HTTPS**: plain-HTTP requests get a redirect to HTTPS (`301` for GET, `308` for
  other methods).
- **HSTS** sends `Strict-Transport-Security: max-age=31536000` (one year), with
  `includeSubDomains` if you choose. Browsers then refuse plain HTTP for that time even
  if you later remove the certificate. Enable it only when HTTPS works for good.
