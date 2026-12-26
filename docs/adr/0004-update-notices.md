# The Panel checks GitHub for new releases, on by default

_"It does not update anything" is superseded for Traefik on package installs by [ADR 0005](0005-update-traefik-from-the-panel.md)._

The Panel reads the public release lists of itself and of Traefik from GitHub's API once a day and tells administrators when a newer version exists. It does not update anything: in Docker the image is replaced from outside the container, and on packages the unprivileged Panel user can write neither its own binary nor Traefik's.

This is the first request the Panel makes to the internet by itself. It is on by default because a proxy exposed to the internet that misses security fixes is a bigger risk than one anonymous daily request, and because people who would turn it on are the ones who already follow releases. The request carries only the program name as User-Agent, no version or identifier, and Settings has a switch.

## Consequences

- Existing installations start checking when they upgrade to the version that has this.
- The answer lives in memory, so a restart checks again. GitHub allows 60 anonymous requests per hour and address; a check is two.
- Traefik's own `checkNewVersion` is not used: it only writes to Traefik's log.

## Considered

- **Off by default.** Nobody who needs the notice would get it.
- **Check from the browser.** No server request, but it exposes each visitor's address to GitHub and needs every browser to have internet access.
- **Email or webhook notifications.** The Panel has no notification channel yet; a banner needs none.
