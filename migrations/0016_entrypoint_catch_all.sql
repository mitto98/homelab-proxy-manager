-- Entrypoint catch-all: what an entrypoint answers for a domain no enabled
-- host serves. 'none' keeps Traefik's 404, so existing entrypoints do not change.
-- catch_all_* is the upstream of 'forward' and is empty otherwise.

ALTER TABLE entrypoints ADD COLUMN catch_all TEXT NOT NULL DEFAULT 'none' CHECK (catch_all IN ('none', 'page', 'forward'));
ALTER TABLE entrypoints ADD COLUMN catch_all_scheme TEXT NOT NULL DEFAULT 'http' CHECK (catch_all_scheme IN ('http', 'https'));
ALTER TABLE entrypoints ADD COLUMN catch_all_host TEXT NOT NULL DEFAULT '';
ALTER TABLE entrypoints ADD COLUMN catch_all_port INTEGER NOT NULL DEFAULT 0 CHECK (catch_all_port BETWEEN 0 AND 65535);
ALTER TABLE entrypoints ADD COLUMN catch_all_skip_tls_verify INTEGER NOT NULL DEFAULT 0 CHECK (catch_all_skip_tls_verify IN (0, 1));
