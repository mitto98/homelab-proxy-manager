-- hpm:foreign-keys-off
-- The DNS challenge for ACME resolvers (docs/architecture.md section 5, slice 4.5).
--
-- 0004 limited acme_resolvers.challenge to 'http' and 'tls'. SQLite cannot
-- change a CHECK in place, so the table is rebuilt the way SQLite documents
-- (https://www.sqlite.org/lang_altertable.html, "Making Other Kinds Of Table
-- Schema Changes"): create the new table, copy, drop the old one, rename.
--
-- hosts.acme_resolver_id and settings.default_resolver_id reference this
-- table. The first line makes the migration runner switch foreign key
-- enforcement off for this file and run foreign_key_check before committing
-- (store.ForeignKeysOffDirective): with enforcement on, dropping the parent
-- would fail for hosts that use a resolver, and would also run the settings
-- column's ON DELETE SET NULL and lose the default resolver. Nothing is lost
-- here because every row is copied with its id first.

CREATE TABLE acme_resolvers_new (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    name        TEXT    NOT NULL UNIQUE COLLATE NOCASE CHECK (length(name) BETWEEN 1 AND 64),
    email       TEXT    NOT NULL CHECK (length(email) BETWEEN 3 AND 254),
    challenge   TEXT    NOT NULL CHECK (challenge IN ('http', 'tls', 'dns')),
    use_staging INTEGER NOT NULL DEFAULT 0 CHECK (use_staging IN (0, 1)),
    created_at  TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at  TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

INSERT INTO acme_resolvers_new (id, name, email, challenge, use_staging, created_at, updated_at)
SELECT id, name, email, challenge, use_staging, created_at, updated_at FROM acme_resolvers;

-- AUTOINCREMENT keeps its counter in sqlite_sequence. Copying the rows would
-- set it to the highest remaining id, so an id freed by deleting the newest
-- resolver could be handed out again; carry the old counter over instead.
DELETE FROM sqlite_sequence WHERE name = 'acme_resolvers_new';
INSERT INTO sqlite_sequence (name, seq)
SELECT 'acme_resolvers_new', seq FROM sqlite_sequence WHERE name = 'acme_resolvers';

DROP TABLE acme_resolvers;
ALTER TABLE acme_resolvers_new RENAME TO acme_resolvers;
