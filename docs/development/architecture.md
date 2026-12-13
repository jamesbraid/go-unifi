# Architecture

This SDK targets UniFi Network's internal APIs, which change without a
compatibility contract. Everything here exists to make that tractable: the
SDK is generated from one exact controller build, every input to that
generation is pinned by digest, and every claim about controller behavior
traces to a measurement against a live controller.

## Generation pipeline

```
controller artifact (.deb from Ubiquiti's CDN)
        │  cmd/schema-capture — retain by SHA-256, propose the lock
        ▼
schemas/capture.lock.json — artifact digest, extracted-schema digests,
        │                   generator-input digests
        ▼
        │  go generate ./...  (cmd/fields, then cmd/wirecontract; offline)
        ▼
unifi/*.generated.go
wirecontract/wire_contract.json — the published wire contract
schemas/GENERATED_SHA256 — digest of everything generated
```

`cmd/schema-capture` downloads or reads one controller artifact, stores it
in a content-addressed directory (`GO_UNIFI_CONTENT_STORE`), and writes
`schemas/capture.lock.json` naming its exact bytes. `cmd/fields` generates
only from those bytes: it refuses drifted or missing bytes, never
downloads, and never looks up "latest". A successful run re-stamps the
lock's input digests and `schemas/GENERATED_SHA256`, so `go generate`
leaves the tree consistent. A dependency bump touches nothing but
go.mod/go.sum. The `rebuild` workflow is what proves dependency-caused drift.

`cmd/wirecontract` runs second, over the tree `cmd/fields` just wrote, and
records `wirecontract/wire_contract.json`: every wire object, its fields in
declaration order with their Go declarations and omitempty, the generated
constraint tables re-serialized, and the measured behaviour from
`schemas/behavior.json` rekeyed onto the same type keys. It runs second
because it reads the constraint tables as Go values rather than re-deriving
them. That keeps the artifact from drifting apart from the tables consumers
already use. Package `wirecontract` embeds the result, so a consumer
imports it instead of walking this SDK's source.

The artifact comes from Ubiquiti's public CDN but cannot be redistributed,
so git carries the lock, not the bytes. Anyone can re-run capture against
the URL in `schemas/ARTIFACT` and verify the digest. CI verifies the lock
without the bytes (`-verify-lock-only`) and independently recomputes the
output digest (`cmd/rebuild-manifest`) against the accepted one. The
`rebuild` workflow proves the whole pipeline reproduces from public
inputs alone: on a stock runner, it fetches the locked artifact from its
public URL, regenerates from scratch, and diffs the result against the
committed tree.

## Overrides and measured ownership

The extracted schema says what fields exist. It does not say how the
controller treats them. `overrides/` carries every deviation from the
schema, each tied to evidence:

- `overrides/fields.toml`: per-field pins for serialization shape, and for
  fields upstream dropped that the controller still honors. Measured
  ownership lives in the `ownership` and `uos_pins` sections of
  `schemas/behavior.json`, written by integration tests that create the
  object twice and diff what comes back. The tests fail when the controller
  stops agreeing with the record.
- v2 API resources, which the field spec does not describe, are read from
  the controller's compiled classes at extraction (`cmd/fields/v2classes.go`):
  each `v2_route` in `overrides/fields.toml` names a controller route, and
  the DTO classes its methods take and return give the fields. The drift
  probe (`go test -tags integration ./cmd/fields -run TestIntegrationV2Drift`)
  compares them against a live controller and fails on live-only fields.
- `overrides/resources/*.json` — hand-written schemas for the two legacy v1
  objects (`Site`, `SiteHealth`) with neither a field spec nor a route.

Both are generator inputs, digested into the lock, and so is
`schemas/behavior.json`. A re-measure moves the lock's input digest
exactly as an override edit does, and lands with its regenerate. Its
`writes` section decides real client code: the verb a create issues, the
path it writes to, and which fields lose `omitempty` because the
controller refuses a create without them. A measured endpoint that does
not follow the usual shape is corrected by re-measuring it, not by
hand-editing the generated file. See `overrides/README.md` and
the [compatibility policy](../compatibility.md) for the retention policy.

## Facts from the classes and from probes

How the v2 definitions, enum spellings and applicability facts are derived
is in [Where go-unifi's facts come from](where-facts-come-from.md#v2-objects-come-from-the-classes).

## Test contexts

A test's context holds the boot budget plus the test's own work.
`MutatingHarness` and `PrivateMutatingHarness` take only the work and add
the boot themselves. A test that boots a controller directly builds its
context as `StandaloneBoot`, `UOSBoot` or `HarnessBoot()` plus its work.
`UOSBoot` comes from the health windows of the pinned UniFi OS images, so
an image bump moves it. `TestHarnessContextsHoldTheirBoots` checks every
context. `TestBinaryTimeoutsHoldTheirTests` checks that each package's
`-timeout` in the integration workflow holds its longest test plus 5
minutes and 1.5 times the total its tests measured on each leg, and that
each leg fits in the 180 minutes a job may run.

## CI model

Every workflow lives under `.github/workflows/`. The `ci` jobs pick their
runner from `github.server_url`. Every other job carries a
`github.server_url` guard naming where it runs.

Every input the gates read is public: the controller CDN, the sim
controller images (`ghcr.io/jamesbraid/unifi-network`, built from
[jamesbraid/unifi-containers](https://github.com/jamesbraid/unifi-containers)),
and the device emulator
([jamesbraid/unifi-emu](https://github.com/jamesbraid/unifi-emu)). The sim
image's `admin`/`admin` credentials are part of the image contract, not
secrets, so any fork can run the gates. One workflow does need a
credential: `capture`, whose PR-opening plumbing is GitHub-specific and
wants a schema-bot app or PAT so its PRs trigger CI.

| Workflow | Trigger | Job |
| --- | --- | --- |
| `ci` | push, PR | unit tests, lint, lock verification without the artifact |
| `integration` | PR, nightly, dispatch | sim controller + emulated devices, full suite |
| `capture` | manual dispatch | fetch artifact, propose lock, regenerate, open PR |
| `release` | tag push | goreleaser release notes naming the controller train |
| `rebuild` | generator input or output changes, dispatch | from-scratch regenerate-and-diff on a stock runner |

## Releasing for a new controller version

See the [new-controller runbook](new-controller.md).

## Versioning

Each release names the one controller train it was generated and tested
against. Semantic versioning tracks the Go API. Controller-forced breaking
changes ship in documented minor releases rather than a `/vN` bump per
train. Pin an exact version for module-strict guarantees. The
[compatibility policy](../compatibility.md) is the full policy.
