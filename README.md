# Unifi Go SDK [![Go Reference](https://pkg.go.dev/badge/github.com/ubiquiti-community/go-unifi.svg)](https://pkg.go.dev/github.com/ubiquiti-community/go-unifi)

Built primarily for my [Terraform provider for Unifi](https://github.com/ubiquiti-community/terraform-provider-unifi).

## Versioning

Each release names the UniFi Network version it was generated and tested
against. Semantic versioning tracks the Go API, with one deviation:
controller-forced breaking changes ship in documented minor releases rather
than a `/vN` bump per controller train. Pin an exact version for module-strict
guarantees.

The [compatibility policy](docs/compatibility.md) covers how upstream schema
drift is absorbed, and why older SDK tags stay the way to target older
controllers.

The [architecture notes](docs/development/architecture.md) describe the
whole pipeline: capture, locked generation and measured overrides. The
[new-controller runbook](docs/development/new-controller.md) covers moving to
a new controller version.

[Where go-unifi's facts come from](docs/development/where-facts-come-from.md)
explains where every field and behaviour fact comes from, and what may and may
not be written by hand. Read it before changing a field, a fact or an
override.

## Code generation

The generator builds data models and basic REST methods from the JSON field
definitions in `internal-dependencies.jar`. These definitions contain field
names plus regex and enum validation. They extract into a gitignored cache
under [schemas/](schemas). Controller bytes and extracted definitions stay
outside Git.

[`schemas/capture.lock.json`](schemas/capture.lock.json) identifies the exact
controller artifact and expected extracted snapshots. Put the retained artifact
in a restricted content-addressed store and set `GO_UNIFI_CONTENT_STORE`. Then
run `go generate ./...`. Generation fails if the retained bytes are missing or
changed. A successful run re-stamps the lock's input digests and
`schemas/GENERATED_SHA256`, so the tree it leaves is consistent. Generation never
looks up "latest," downloads a replacement, or changes which artifact the lock
names.

Maintainers capture a new artifact separately with `cmd/schema-capture`. That
command stores the bytes by SHA-256 and proposes a new lock. Ordinary generation
remains offline. See [schemas/README.md](schemas/README.md) for the capture
procedure.

Nothing about the controller is typed by hand. Fields come from the locked
controller's own definitions, and behaviour (required fields, clearing
semantics, capability gates) is measured against a real controller and
recorded in `schemas/behavior.json`. The v2 objects, which the jar's field
definitions do not cover, are read from its compiled classes: obfuscation
renamed them, but their route and JSON annotations survive.
[Where go-unifi's facts come from](docs/development/where-facts-come-from.md)
has the rules for changing any of this.

## Contributing

Open a pull request and a maintainer will review and merge it.
[CONTRIBUTING.md](CONTRIBUTING.md) covers building, testing and how commits
are written.
