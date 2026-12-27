# The proxy engine stays Traefik, not Caddy

We looked at replacing Traefik with Caddy before the first stable release and decided against it. Traefik's best-known strength, service discovery, is not used here: the Panel only writes files for the file provider. What the Panel does rely on is that Traefik comes with every lego DNS provider and TLS passthrough built in, in an official binary that others maintain.

Caddy has neither built in. Its plugins are compiled into the binary, so DNS challenges that work right after installation, which we require, mean building and shipping our own Caddy.

This was decided from the documentation and the code. No Caddy prototype was built.

## Consequences

- Changes to entrypoints, Certificate Resolvers, DNS credentials and log settings still restart Traefik, and so does deleting an issued certificate. Saving a host does not.
- There is still one DNS provider per instance.
- IP rules stay allow-only, and Access Lists still combine credentials and IP rules with AND.
- Traefik security fixes do not wait for a Panel release on package installs ([ADR 0005](0005-update-traefik-from-the-panel.md)).

## Considered

- **Caddy from its official packages.** Updates come through apt and dnf, but without DNS providers or passthrough. `caddy add-package` adds plugins, but it is marked experimental and replaces the packaged binary, which a package upgrade can then overwrite.
- **Caddy compiled into the Panel's binary**, run as a separate process, with `caddy-l4` for passthrough. One binary and hot reloads, but every Caddy security fix would need a Panel release. DNS providers would be either a hand-picked set of plugins, or all of lego through a module of our own. The existing module for that, `lego-deprecated`, is deprecated, and Caddy has moved to its own `libdns` interface.
- **Plugins as separate files.** Caddy does not load modules at run time, and Go's own plugins must be built with exactly the same toolchain and dependencies as the program.

Either Caddy option also means rewriting the rendering, apply, status and update code and its tests, to end up with about the same features.

## When to reopen

If one of these becomes essential: several DNS providers in one instance, changing entrypoints or resolvers without a restart, or access rules Traefik cannot express (deny rules, "satisfy any"). Start with a prototype of a wildcard certificate over DNS, passthrough on the same port as ordinary hosts, and a hot reload.
