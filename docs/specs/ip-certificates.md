# IP addresses in certificates of a local CA

A Certificate Authority of the Panel can issue a certificate for IP addresses as well as names, mainly to download it (ADR 0002) and install it on a device opened by its address, such as a NAS or a router. The request and response field stays `domains`; no migration.

## Behaviour

- Issuing accepts host names, wildcards, IPv4 and IPv6 addresses, mixed in any order, at least 1 and at most 50 in total.
- An address goes in the certificate as an IP SAN, never as a DNS SAN. Names stay DNS SANs.
- An address is stored and shown in canonical form: IPv6 compressed and lower-case (`2001:DB8:0::1` is `2001:db8::1`), an IPv4-mapped IPv6 address as IPv4 (`::ffff:10.0.0.12` is `10.0.0.12`). `domains` in the answer keeps the order of the request.
- Reissuing keeps every name and address, in the same order. Downloads of the chain and the key work as for any issued certificate.
- Renaming an issued certificate (`PUT /custom-certificates/{id}` with the stored `certificatePem` and no `privateKey`) changes only the name: its names, addresses, key and `authorityId` stay. Without this, saving the edit form would treat it as an upload, which refuses a certificate with only addresses, drops the addresses of a mixed one, and forgets the authority.

## Refused, `400` with `field: domains`, nothing stored

- Networks (`10.0.0.0/24`), an address with a port or in brackets, a wildcard on an address (`*.0.0.12`), an IPv6 zone (`fe80::1%eth0`), malformed addresses (`10.0.0.256`, `010.0.0.1`, `10.0.0`): `"<value>" is not valid: use a host name, a wildcard such as *.example.com, or an IP address such as 192.168.1.10`.
- `0.0.0.0` and `::` (also as `::ffff:0.0.0.0`): `"<value>" is not the address of a device`.
- The same address twice, also in two different spellings: `"<value>" is listed twice`, with the canonical form.
- `<value>` is what was sent, trimmed and lower-cased. A duplicate name gets the same "listed twice" message as an address.
- An empty list: `at least one domain or IP address is required`. More than 50: `at most 50 domains and IP addresses`.

## Limits

- An address covers no domain of a host. Choosing a certificate with only addresses for a host is refused with the coverage error that exists.
- Uploads do not change: at least one DNS name is needed, and IP SANs of an upload are not read or shown.

## Subtask A: model

Owns `internal/model/authority.go`; tests in the new `internal/model/authority_ip_test.go`.

- `NormalizeIssueDomains` and `IssueCertificate` keep their signatures. `ParsedCertificate.Domains` of an issued certificate is the normalized request, in order. The certificate verifies against its CA for each address and each name (`x509` `Verify`/`VerifyHostname`), and not for an address it does not list.
- `ParseCertificate` behaves as before for uploads, including a certificate with only IP SANs (refused) and one with both (only the DNS names).
- `CertificateCovers` does not change.

## Subtask B: store and API

Owns `internal/store/certificates.go`, `internal/api/certificates.go`; tests in the new `internal/store/certificates_rename_test.go` and `internal/api/ip_certificates_test.go`.

- `(*store.Tx).RenameCertificate(ctx, id, name)` changes `name` and `updated_at` only. `ErrNotFound` when it does not exist, `*CertificateNameTakenError` when another certificate has the name (ignoring case).
- `UpdateCustomCertificate` uses it when the certificate has an `authority_id`, no non-blank `privateKey` is sent and the sent `certificatePem` equals the stored one apart from white space (line endings included). This is decided before the stored key is read or the certificate is parsed, so an expired certificate, or one whose key cannot be decrypted, can be renamed. The name is normalized and validated as before (`400`, `field: name`). Any other update is an upload, as before, for issued certificates too.
- Through the API: issue mixed and IP-only, get and list, reissue, rename then reissue, both downloads, each refusal, a host refused with an IP-only certificate (`400`, `field: customCertificateId`).

## Subtask C: web interface

Owns `web/src/certificates/authoritySchema.ts`, `web/src/components/certificates/IssueCertificateForm.vue`, `web/src/components/certificates/ReissueForm.vue`, `web/e2e/13-certificate-authorities.spec.ts`; unit tests in the new `web/src/components/certificates/IssueCertificateForm.test.ts`.

- Field label "Domains or IP addresses"; placeholder with a name, a wildcard and `192.168.1.10`, one per line; hint "One per line or separated by commas. Wildcards such as *.home.lan are allowed."
- Empty field: "Enter at least one domain or IP address". Other rules stay with the server, whose error shows on the field.
- Dialog description: "Signed by <CA>. It is saved as a custom certificate: pick it in a host's HTTPS settings, or download it to install it on another device. It is not renewed automatically; reissue it before it expires."
- Reissue description: "The authority signs a new certificate with a new key for the same domains and IP addresses. Hosts keep using it without changes; on other devices, install it again."
- The input is sent split, unchanged, in `domains`. The Custom tab shows what the server returns.
- e2e: issue `nas.e2e.lan, 10.0.0.12`, see both in the Custom tab and still after a reissue; `10.0.0.0/24` is refused on the field. Clean up what it creates.
