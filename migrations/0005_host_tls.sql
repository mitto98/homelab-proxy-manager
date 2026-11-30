-- HTTPS options of a host (docs/architecture.md section 5).
--
-- acme_resolver_id is the certificate a host uses: the resolver that obtains it
-- automatically. Custom certificates join in stage 4 with their own column and
-- a check that at most one of the two is set.
--
-- The foreign key deliberately has no ON DELETE action: a resolver that a host
-- uses must not disappear. store.DeleteResolver checks first so it can answer
-- with the hosts' domains; this constraint is the backstop, and an action such
-- as CASCADE or SET NULL would silently turn a host's HTTPS off instead.
--
-- force_https and the HSTS flags need a certificate; the model validates that
-- (a column CHECK cannot be widened later without rebuilding the table, and
-- stage 4 changes what "has a certificate" means).
ALTER TABLE hosts ADD COLUMN acme_resolver_id INTEGER REFERENCES acme_resolvers (id);
ALTER TABLE hosts ADD COLUMN force_https INTEGER NOT NULL DEFAULT 0 CHECK (force_https IN (0, 1));
ALTER TABLE hosts ADD COLUMN hsts_enabled INTEGER NOT NULL DEFAULT 0 CHECK (hsts_enabled IN (0, 1));
ALTER TABLE hosts ADD COLUMN hsts_include_subdomains INTEGER NOT NULL DEFAULT 0 CHECK (hsts_include_subdomains IN (0, 1));

CREATE INDEX hosts_acme_resolver_id ON hosts (acme_resolver_id);
