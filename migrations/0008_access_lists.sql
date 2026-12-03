-- Access Lists (docs/architecture.md section 5): basic-auth users and IP allow
-- rules that restrict who may reach a Proxy Host. Both apply when both exist
-- (Traefik chains the two middlewares).
--
-- Names are unique ignoring case, like ACME Resolver names, so two lists cannot
-- be told apart only by capitalisation.
--
-- password_hash is bcrypt; the plaintext is never stored. cidr is stored in the
-- canonical masked form (the model normalises it), and rules are allow-only
-- because Traefik has no deny-list middleware.
--
-- Users and rules belong to their list and go with it. hosts.access_list_id
-- deliberately has no ON DELETE action: a list that a host uses must not
-- disappear and silently leave the host open. store.DeleteAccessList checks
-- first so it can name the hosts; this constraint is the backstop.
CREATE TABLE access_lists (
    id   INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL UNIQUE COLLATE NOCASE CHECK (length(name) BETWEEN 1 AND 64)
);

CREATE TABLE access_list_users (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    access_list_id INTEGER NOT NULL REFERENCES access_lists (id) ON DELETE CASCADE,
    username       TEXT    NOT NULL CHECK (length(username) BETWEEN 1 AND 64),
    password_hash  TEXT    NOT NULL CHECK (length(password_hash) > 0),
    UNIQUE (access_list_id, username)
);

CREATE TABLE access_list_rules (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    access_list_id INTEGER NOT NULL REFERENCES access_lists (id) ON DELETE CASCADE,
    cidr           TEXT    NOT NULL CHECK (length(cidr) > 0),
    UNIQUE (access_list_id, cidr)
);

ALTER TABLE hosts ADD COLUMN access_list_id INTEGER REFERENCES access_lists (id);
CREATE INDEX hosts_access_list_id ON hosts (access_list_id);
