-- Redirection Hosts (docs/architecture.md section 5, slice 5.5).
--
-- hosts.kind already allows 'redirect'. These columns hold what only a
-- Redirection Host has. They are meaningless for a Proxy Host (which keeps the
-- defaults), the same way the upstream columns are NULL for a redirect.
--
-- redirect_target is the URL as the user gave it; model.ParseRedirectTarget
-- holds the rules (absolute http/https URL, no query, fragment or user info).
-- The status code is 301 (permanent, the default) or 302; Traefik's
-- redirectRegex has no other choice (spike 5.4). Rules that need the kind
-- (a redirect needs a target) live in the model: SQLite cannot add a table
-- CHECK without rebuilding the table.
ALTER TABLE hosts ADD COLUMN redirect_target TEXT
    CHECK (redirect_target IS NULL OR length(redirect_target) BETWEEN 1 AND 2048);
ALTER TABLE hosts ADD COLUMN redirect_status_code INTEGER NOT NULL DEFAULT 301
    CHECK (redirect_status_code IN (301, 302));
ALTER TABLE hosts ADD COLUMN redirect_preserve_path INTEGER NOT NULL DEFAULT 1
    CHECK (redirect_preserve_path IN (0, 1));
