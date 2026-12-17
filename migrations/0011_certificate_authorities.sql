-- Certificate Authorities (issue #60).
--
-- A CA is a certificate and private key the Panel signs custom certificates
-- with: one it generated or one an admin uploaded. certificate_pem is public;
-- encrypted_private_key is the "v1:..." ciphertext from internal/secrets and
-- never holds a plaintext key. subject and not_after are derived from the
-- certificate by the server. Names are unique ignoring case.
CREATE TABLE certificate_authorities (
    id                    INTEGER PRIMARY KEY AUTOINCREMENT,
    name                  TEXT NOT NULL UNIQUE COLLATE NOCASE CHECK (length(name) BETWEEN 1 AND 64),
    subject               TEXT NOT NULL,
    certificate_pem       TEXT NOT NULL,
    encrypted_private_key TEXT NOT NULL CHECK (encrypted_private_key LIKE 'v1:%'),
    not_after             TEXT NOT NULL,
    created_at            TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at            TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

-- The CA that signed a custom certificate, NULL for an uploaded one. No ON
-- DELETE action: a CA that signed certificates must not disappear
-- (store.DeleteAuthority checks first so it can name them).
ALTER TABLE custom_certificates ADD COLUMN authority_id INTEGER REFERENCES certificate_authorities (id);

CREATE INDEX custom_certificates_authority_id ON custom_certificates (authority_id);
