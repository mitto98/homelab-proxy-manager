-- Whether the Panel asks GitHub once a day for newer releases of itself and of
-- Traefik (docs/adr/0003-update-notices.md). 0 or 1, on by default. It never
-- changes a generated file.
ALTER TABLE settings ADD COLUMN check_updates INTEGER NOT NULL DEFAULT 1 CHECK (check_updates IN (0, 1));
