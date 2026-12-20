# Glossary

**Panel** — The web application and API through which an administrator manages the reverse proxy. Equivalent in role to Nginx Proxy Manager.

**Proxy Engine** — Traefik. The component that actually routes traffic. The Panel configures it but is a separate thing.

**Proxy Host** — A public domain name (or several) forwarded to an upstream target, optionally with TLS, an Access List and other options.

**Redirection Host** — A domain that redirects visitors to another URL instead of forwarding to an upstream.

**ACME Resolver** — A saved way of obtaining Let's Encrypt certificates automatically: a contact email and a challenge method (`http`, `tls` or `dns`), the last one using the instance's DNS provider credentials. Only a `dns` resolver can certify a wildcard domain.

**Custom Certificate** — A TLS certificate and private key that an administrator uploaded, used instead of an automatically issued one.

**Entrypoint** — A listener Traefik accepts traffic on. The default Entrypoint is the HTTP/HTTPS port pair from the settings, on every interface. An administrator can add extra Entrypoints, each with an optional bind IP, an optional HTTP port, an HTTPS port and a public HTTPS port (the port visitors use when a router forwards to it, used in HTTPS redirects). Each host chooses which Entrypoints serve it.

**Access List** — A named set of rules (allowed users or IP ranges) that can be attached to a Proxy Host to restrict who may reach it.

**Traefik Log** — Traefik's own log of what it does (configuration loaded, certificates requested, errors), at the log level set in Settings. Shown on the Logs page.

**Access Log** — Traefik's one-line-per-request log of the traffic it routes. Off by default; turned on in Settings, read on the Logs page. Not the same as an audit log of Panel changes, which v1 does not have.

**User** — A person who can sign in to the Panel. The first User is the administrator created at first run.
