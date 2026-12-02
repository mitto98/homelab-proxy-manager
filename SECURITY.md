# Security policy

## Reporting a vulnerability

Please do not open a public issue for a security problem. Report it privately
through GitHub: on the repository page go to **Security → Report a vulnerability**
([private vulnerability reporting](https://docs.github.com/en/code-security/security-advisories/guidance-on-reporting-and-writing-information-about-vulnerabilities/privately-reporting-a-security-vulnerability)).
Include the version, how to reproduce the problem and what an attacker could do.

You will get an answer as soon as the maintainer can read it. This is a
one-person project, so there is no fixed response time, but reports are taken
seriously and credited in the release notes unless you prefer otherwise.

## Supported versions

Only the latest release receives fixes.

## Scope and what to know

How the Panel protects its data and what it does not protect against is written
down in [docs/user/security.md](docs/user/security.md): the Panel manages the
configuration of a reverse proxy and stores secrets such as DNS credentials and
custom certificate keys, so expose it with care (an Access List or a VPN in front
of it is a good idea).
