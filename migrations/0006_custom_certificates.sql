-- Custom certificates (docs/architecture.md section 5, slice 4.3).
--
-- A custom certificate is a certificate and private key an admin uploaded.
-- certificate_pem is the leaf and its chain (public, stored as text);
-- encrypted_private_key is the "v1:..." ciphertext from internal/secrets and
-- never holds a plaintext key. domains (the leaf's DNS SANs, a JSON array) and
-- not_after are derived from the certificate by the server, never taken from
-- the client. Names are unique ignoring case, like ACME Resolver names.
CREATE TABLE custom_certificates (
    id                    INTEGER PRIMARY KEY AUTOINCREMENT,
    name                  TEXT NOT NULL UNIQUE COLLATE NOCASE CHECK (length(name) BETWEEN 1 AND 64),
    domains               TEXT NOT NULL,
    certificate_pem       TEXT NOT NULL,
    encrypted_private_key TEXT NOT NULL CHECK (encrypted_private_key LIKE 'v1:%'),
    not_after             TEXT NOT NULL,
    created_at            TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at            TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

-- A host references at most one certificate source: a resolver or a custom
-- certificate. Like acme_resolver_id, the foreign key has no ON DELETE action:
-- a certificate in use must not disappear (store.DeleteCertificate checks first
-- so it can name the hosts; this is the backstop).
ALTER TABLE hosts ADD COLUMN custom_certificate_id INTEGER REFERENCES custom_certificates (id)
    CHECK (custom_certificate_id IS NULL OR acme_resolver_id IS NULL);

CREATE INDEX hosts_custom_certificate_id ON hosts (custom_certificate_id);
