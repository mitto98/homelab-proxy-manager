# homelab-proxy-manager

A Traefik-backed proxy manager (Nginx Proxy Manager equivalent): Go backend, SQLite, Vue frontend. Start with `docs/architecture.md`; vocabulary is in `GLOSSARY.md`.

## New features

Every new feature follows `docs/agents/feature-workflow.md`: plan the behaviour and get the user's confirmation interactively, `sonnet` agents write the tests per subtask, `haiku` agents implement until they pass, a new `sonnet` agent verifies. Read it before you start one.

## Agent skills

### Issue tracker

Issues and specs live as GitHub issues on mitto98/homelab-proxy-manager. See `docs/agents/issue-tracker.md`.

### Triage labels

Default five-label vocabulary (`needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`). See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: `GLOSSARY.md` and `docs/adr/` at the repo root. See `docs/agents/domain.md`.
