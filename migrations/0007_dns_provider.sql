-- The instance's single DNS challenge provider (docs/architecture.md 5 and 7.6).
--
-- dns_provider is the lego provider name; empty means none. dns_credentials is
-- the ciphertext (internal/secrets, purpose settings.dns_credentials) of a JSON
-- object of environment variable name -> value; empty means none. Values never
-- sit in the database in the clear, and the API never returns them.
ALTER TABLE settings ADD COLUMN dns_provider TEXT NOT NULL DEFAULT '';
ALTER TABLE settings ADD COLUMN dns_credentials TEXT NOT NULL DEFAULT '';
