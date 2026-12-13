# Notes for coding agents

The rules for changing this repository are in
[Where go-unifi's facts come from](docs/development/where-facts-come-from.md):
where every field and behaviour fact comes from, what overrides may do, how
to measure a fact and how to regenerate. The
[architecture notes](docs/development/architecture.md) and
[schemas/README.md](schemas/README.md) cover the pipeline and the capture
procedure, and [CONTRIBUTING.md](CONTRIBUTING.md) covers generating, testing
and commits. Read them before adding a field, a fact or an override.

What those docs don't say:

- Run integration tests only through the CI integration workflow.
  Never run `go test -tags integration` on a local machine.
- Keep one live run in flight at a time.
- Never print a secret in probe output, logs or commit messages.
