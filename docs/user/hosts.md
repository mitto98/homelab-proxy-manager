# Proxy Hosts and Redirection Hosts

A **Proxy Host** forwards requests for one or more domain names to an upstream service.
A **Redirection Host** answers requests for a domain with a redirect to another URL.
Both are edited in a slide-over panel opened from **Proxy Hosts** or **Redirection
Hosts** in the sidebar (**Add Proxy Host** or **Add Redirection Host**, or click a row). The last section of each form,
"What will happen", describes in plain language what Traefik will do with the host as
the form stands.

## Rules for domain names (both kinds)

- Type a name and press Enter, comma or space to add it. A host has at least one.
- A name is lower-case letters, digits and hyphens in dot-separated labels (at most 63
  characters per label and 253 in all). A single label such as `nas` is accepted for
  home networks.
- **A domain can belong to one host only**, across both kinds. Saving a name that
  another host uses is refused and the message names the domain.
- A **wildcard** such as `*.example.com` matches exactly one label in front of the
  domain: `a.example.com` yes, `a.b.example.com` and `example.com` no. Add
  `example.com` as a second name if you want it too (the form offers to). A wildcard
  needs a certificate from a **DNS-challenge resolver** ([HTTPS](https.md)); without a
  certificate or with another kind of certificate the host is refused.
- When several hosts match a name, the **exact name wins over a wildcard**, whatever
  other names the hosts have. A wildcard host is a good default for the subdomains you
  have not set up.
- A name that no enabled host serves gets the entrypoint's
  [answer for unknown domains](#requests-for-unknown-domains).

## Proxy Hosts

![The Proxy Hosts list](../images/hosts.png)

![Editing a Proxy Host](../images/host-edit.png)

The list is sorted by each host's first domain name. Its **Entrypoints** column
names the entrypoints each host is served on.

| Field | Meaning |
|---|---|
| Domain names | the public names |
| Scheme | `http` or `https`: how Traefik talks to the upstream |
| Upstream host | an IP address (IPv4 or IPv6, without zone) or a host name. In Docker, a Compose service name works if the networks are shared |
| Port | 1 to 65535 |
| Skip upstream TLS verification | shown for `https` upstreams: accept a self-signed or mismatched certificate of the upstream |
| Enabled | a disabled host is kept but removed from Traefik's configuration |
| Certificate | none (plain HTTP), an ACME resolver, or one of your custom certificates ([HTTPS](https.md)) |
| Force HTTPS | requests on HTTP get a redirect to HTTPS (needs a certificate) |
| HSTS and Include subdomains | tell browsers to use HTTPS only for one year (`max-age=31536000`), optionally including subdomains. Needs a certificate; "Include subdomains" needs HSTS. Be careful: browsers remember it |
| Access List | restrict who may reach the host ([Access Lists](access-lists.md)) |

Notes:

- With a certificate chosen, Traefik serves the host on both ports: HTTPS on 443 and
  HTTP on 80, where Force HTTPS turns the HTTP side into a redirect. If your HTTPS port
  is not 443 the redirect includes the right port.
- With Force HTTPS on and an Access List, the HTTP side only redirects; the
  restriction applies on the HTTPS side the visitor lands on, so a password is never
  asked for over plain HTTP.
- Version 1 has no "advanced configuration" box and no load balancing over several
  upstreams: a host has exactly one upstream.

### Status

Each host shows a status in the table. Hover or open the host to read the message.

| Status | Meaning |
|---|---|
| active | Traefik loaded the route (and a certificate, if the host has a resolver). It does **not** mean the upstream answers |
| warning | the route is loaded but Traefik raised a warning, the certificate is not issued yet, or the upstream does not accept a TCP connection |
| failed | Traefik refused the route (its error text is shown) or never loaded it |
| applying | a change was written a moment ago and Traefik has not loaded it yet |
| disabled | you switched the host off |
| unknown | the Panel cannot reach Traefik's API, so it does not guess |

The upstream check is a plain TCP connection to the upstream host and port every 30
seconds (2 second timeout), also for `https` upstreams; it does not send an HTTP request.
"Certificate not issued yet" is a normal state for a few moments after a host with a new
resolver is created. Traefik gives no reason when issuance fails; the reason is in
Traefik's log ([troubleshooting](troubleshooting.md)).

### Serving the Panel itself on a domain

The Panel is not routed through Traefik by default. To reach it at
`panel.example.com` with HTTPS, create a Proxy Host with scheme `http`, upstream host
`127.0.0.1` and port `81`, a certificate and Force HTTPS. This works in the Docker image
because Traefik and the Panel share the container, and on packages because both run on
the same machine. If Traefik breaks, port 81 still works directly. See
[security notes](security.md) before you do this.

## Redirection Hosts

![The Redirection Hosts list](../images/redirection-hosts.png)


| Field | Meaning |
|---|---|
| Domain names | the names that redirect |
| Redirect to | a full `http` or `https` URL, up to 2048 characters, **without** a query string or a fragment, without user info. The host must be a plain ASCII DNS name or IPv4 address (write international names in punycode), with an optional port |
| Redirect type | Permanent (301) or Temporary (302) |
| Preserve path | keep the visitor's path and query: `old.example/a?b=1` goes to `<target>/a?b=1`. Off: every request goes to exactly the target and the path and query are dropped |
| Enabled | as above |
| Certificate, Force HTTPS | redirect on HTTPS too, with an ACME resolver or a custom certificate |

Notes:

- The status codes are 301 and 302 for `GET` requests; other methods (POST, ...) get
  308 and 307, so that the method is kept. These are the only two choices.
- With Preserve path on, trailing slashes of the target's path are trimmed before the
  request path is appended (`https://new.example/base/` and `https://new.example/base`
  behave the same).
- The target cannot be one of the host's own domains (that would loop), and the Panel
  refuses a target that leads back to the host through other Redirection Hosts.
- A Redirection Host has no Access List and no HSTS.

## Requests for unknown domains

Each entrypoint decides what a visitor gets for a domain that no enabled host serves on
it, for example a mistyped subdomain or the machine's bare IP address. Open the entrypoint
in **Settings** and choose under "Requests for unknown domains":

| Choice | What the visitor gets |
|---|---|
| Traefik's 404 | a plain `404 page not found` (the default) |
| Show a fallback page | a neutral page saying that nothing is configured at the address, with status 404. The Panel serves it, so it needs the Panel to be running (`502 Bad Gateway` otherwise) |
| Forward to a service | the answer of a service of yours, given as scheme, host and port like a Proxy Host's upstream. The service sees the name and path the visitor asked for |
| Pass TLS through to a service | the service's own answer, with **its own certificate**. HTTPS connections reach the service still encrypted; HTTP is redirected to HTTPS. Use it for a second proxy that manages its own domains |

Notes:

- A **disabled host's** names count as unknown, and so do names served only on another
  entrypoint.
- Hosts always win, wildcard ones included. The exception is HTTPS to a host **without a
  certificate**: Traefik serves such a host on HTTP only, so over HTTPS its name is
  unknown and gets this answer.
- It answers on HTTP and HTTPS. No certificate is requested for unknown names: over HTTPS
  a name that none of the certificates in use covers shows the browser's certificate
  warning first. With "Pass TLS through", the visitor sees the service's certificate instead.
- With "Forward" and "Pass TLS through", **anyone who reaches the entrypoint reaches that service**,
  under any name and without an Access List. Some applications refuse names they do not
  know.

### Passing TLS through

The Panel only reads the server name of the connection, so it cannot restrict the traffic,
and the access log does not show it. Check these points on the service behind:

- **Visitor's address.** The service sees Traefik's address. Turn on "Send the visitor's
  address (PROXY protocol)" to pass on the real one (version 2), after setting up the
  service to accept it from this machine. If it does not expect it, every connection fails.
- **Its certificates.** Use the DNS challenge; it always works. The TLS-ALPN challenge does
  not: Traefik answers it itself. The HTTP challenge is redirected to HTTPS like every
  other request, so it works only if the service also answers it on HTTPS (a second Traefik
  does not), visitors use port 443, and none of this Panel's Certificate Resolvers uses
  the HTTP challenge on the same entrypoint.
- **Shared wildcard certificates.** Browsers may reuse one connection for every name its
  certificate covers. If the service and this Panel's hosts both use a certificate for
  `*.example.com`, a request for one side can arrive at the other and get the wrong site or
  a 404. Keep the names apart: for example `*.lab.example.com` for the service, or
  certificates that list only the names each side serves.

## Deleting

Deleting a host asks for confirmation and cannot be undone. It stops Traefik from routing
(or redirecting) those names at once. A certificate already issued stays in `acme.json`.
