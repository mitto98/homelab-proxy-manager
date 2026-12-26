-- TLS passthrough: a fourth catch-all answer, 'passthrough', and the PROXY
-- protocol switch that goes with it. SQLite cannot change a CHECK, so catch_all
-- is replaced by a new column. The table is not rebuilt: host_entrypoints
-- refers to it.

ALTER TABLE entrypoints ADD COLUMN catch_all_new TEXT NOT NULL DEFAULT 'none' CHECK (catch_all_new IN ('none', 'page', 'forward', 'passthrough'));
UPDATE entrypoints SET catch_all_new = catch_all;
ALTER TABLE entrypoints DROP COLUMN catch_all;
ALTER TABLE entrypoints RENAME COLUMN catch_all_new TO catch_all;
ALTER TABLE entrypoints ADD COLUMN catch_all_proxy_protocol INTEGER NOT NULL DEFAULT 0 CHECK (catch_all_proxy_protocol IN (0, 1));
