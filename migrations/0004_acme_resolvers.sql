-- ACME Resolvers and the ACME defaults in settings (docs/architecture.md
-- section 5).
--
-- A resolver is a saved way of obtaining certificates automatically. Only the
-- HTTP-01 and TLS-ALPN-01 challenges exist so far; the CHECK is widened to
-- admit 'dns' by the migration that adds DNS challenge support (stage 4).
-- Names are unique ignoring case so "Letsencrypt" and "letsencrypt" cannot
-- both exist and confuse the person choosing one.
--
-- Hosts get their acme_resolver_id column in the next slice. That column must
-- reference acme_resolvers (id) without ON DELETE CASCADE or SET NULL: a
-- resolver in use is protected by the store, and the foreign key is the
-- backstop (see store.DeleteResolver).
CREATE TABLE acme_resolvers (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    name        TEXT    NOT NULL UNIQUE COLLATE NOCASE CHECK (length(name) BETWEEN 1 AND 64),
    email       TEXT    NOT NULL CHECK (length(email) BETWEEN 3 AND 254),
    challenge   TEXT    NOT NULL CHECK (challenge IN ('http', 'tls')),
    use_staging INTEGER NOT NULL DEFAULT 0 CHECK (use_staging IN (0, 1)),
    created_at  TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at  TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

-- The contact email pre-filled in new resolvers, and the resolver pre-selected
-- for new hosts. Both are conveniences for the UI and do not change any
-- generated file. Deleting the default resolver clears the default.
ALTER TABLE settings ADD COLUMN default_acme_email TEXT NOT NULL DEFAULT '';
ALTER TABLE settings ADD COLUMN default_resolver_id INTEGER REFERENCES acme_resolvers (id) ON DELETE SET NULL;
