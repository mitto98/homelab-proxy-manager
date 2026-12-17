-- Traefik's log level and access log (docs/adr/0001-traefik-logs-to-files.md).
--
-- traefik_log_level is one of Traefik's levels. access_log is 0 or 1. Both are
-- static config: changing either restarts Traefik.
ALTER TABLE settings ADD COLUMN traefik_log_level TEXT NOT NULL DEFAULT 'ERROR'
    CHECK (traefik_log_level IN ('ERROR', 'WARN', 'INFO', 'DEBUG'));
ALTER TABLE settings ADD COLUMN access_log INTEGER NOT NULL DEFAULT 0 CHECK (access_log IN (0, 1));
