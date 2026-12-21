-- The default entrypoint becomes an ordinary row of entrypoints
-- (docs/architecture.md section 5). Until now the web/websecure pair lived in
-- settings.http_port and settings.https_port, and hosts.default_entrypoint
-- said whether a host was served on it. Now every listener is a row, the
-- default one included: it can be edited or deleted like any other, and an
-- empty table means Traefik has no web listeners at all.
--
-- The row is named "default", or "default-<http>-<https>" if an extra
-- entrypoint already took that name. It listens on every interface, as the
-- pair did. Its ports cannot clash with the extra entrypoints: the store
-- refused those clashes on save.
INSERT INTO entrypoints (name, bind_ip, http_port, https_port, public_https_port)
SELECT CASE WHEN EXISTS (SELECT 1 FROM entrypoints WHERE name = 'default')
            THEN 'default-' || http_port || '-' || https_port
            ELSE 'default' END,
       '', http_port, https_port, 0
  FROM settings;

-- Every host that was on the default pair is now linked to the new row: those
-- with the flag on, and those with no extra entrypoint (which the renderer
-- served on the pair whatever the flag said). The new row has the highest id.
INSERT INTO host_entrypoints (host_id, entrypoint_id)
SELECT h.id, (SELECT MAX(id) FROM entrypoints)
  FROM hosts h
 WHERE h.default_entrypoint = 1
    OR NOT EXISTS (SELECT 1 FROM host_entrypoints he WHERE he.host_id = h.id);

ALTER TABLE hosts DROP COLUMN default_entrypoint;
ALTER TABLE settings DROP COLUMN http_port;
ALTER TABLE settings DROP COLUMN https_port;
