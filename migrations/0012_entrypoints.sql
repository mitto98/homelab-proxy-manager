-- Extra Entrypoints (docs/architecture.md section 5): listeners besides the
-- default web/websecure pair, each on its own bind address and ports.
--
-- bind_ip '' means every interface. http_port NULL means the entrypoint has no
-- plain-HTTP listener. public_https_port 0 means the same as https_port; it is
-- the port clients connect to when a router forwards to https_port. Names are
-- unique ignoring case, as for ACME Resolvers. Listener clashes (ports and
-- addresses against the other entrypoints, the defaults and the API) are
-- checked by the store on save, since a column CHECK cannot see other rows.
CREATE TABLE entrypoints (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    name              TEXT    NOT NULL UNIQUE COLLATE NOCASE CHECK (length(name) BETWEEN 1 AND 64),
    bind_ip           TEXT    NOT NULL DEFAULT '',
    http_port         INTEGER CHECK (http_port BETWEEN 1 AND 65535),
    https_port        INTEGER NOT NULL CHECK (https_port BETWEEN 1 AND 65535),
    public_https_port INTEGER NOT NULL DEFAULT 0 CHECK (public_https_port BETWEEN 0 AND 65535),
    created_at        TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at        TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

-- Every host is served on the default pair unless default_entrypoint is 0 and
-- it has at least one row in host_entrypoints; the model enforces that.
ALTER TABLE hosts ADD COLUMN default_entrypoint INTEGER NOT NULL DEFAULT 1 CHECK (default_entrypoint IN (0, 1));

-- The extra entrypoints a host is served on. The foreign key to entrypoints has
-- no ON DELETE action: store.DeleteEntrypoint checks first so it can answer
-- with the hosts' domains, and this is the backstop. Deleting a host removes
-- its rows.
CREATE TABLE host_entrypoints (
    host_id       INTEGER NOT NULL REFERENCES hosts (id) ON DELETE CASCADE,
    entrypoint_id INTEGER NOT NULL REFERENCES entrypoints (id),
    PRIMARY KEY (host_id, entrypoint_id)
);

CREATE INDEX host_entrypoints_entrypoint_id ON host_entrypoints (entrypoint_id);
