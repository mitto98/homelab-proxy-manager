# Contributing

Thank you for helping. A few things to know first:

- **License.** The project is MIT-licensed ([LICENSE](LICENSE)). By opening a pull
  request you agree that your contribution is released under the same license.
- **Development.** Start with [docs/development.md](docs/development.md): how to
  build, run the tests and run the end-to-end suite. The architecture is in
  [docs/architecture.md](docs/architecture.md) and the vocabulary in
  [GLOSSARY.md](GLOSSARY.md).
- **Before you push.** Run the Go gate (`gofmt -l .`, `go vet ./...`,
  `go test ./...`, `scripts/generate.sh` must leave no diff) and, if you touched
  `web/`, the frontend gate (type-check, lint, format check, unit tests, e2e).
  CI runs the same checks.
- **Issues.** Bugs and ideas are GitHub issues; see
  [docs/agents/issue-tracker.md](docs/agents/issue-tracker.md) for the labels.
