# Where go-unifi's facts come from

go-unifi is a Go client for the UniFi Network application. Its types, its
validation tables and what it publishes about controller behaviour all come
from a real controller. The Terraform provider and ubitofu build their
schemas from what this repository publishes, so anything typed here by hand
becomes a claim they ship without knowing.

Read this before adding a field, a fact or an override.

## The rule

Nothing new about the controller is typed by hand. Every field, every
validation rule and every behaviour fact comes from one of two sources:

- **The controller's own artifacts.** The JSON field definitions
  (`api/fields/*.json`) and `sensitive_metadata.json` inside the jar of a
  locked controller build.
- **Measurement.** An integration probe runs against a real controller in
  CI, records what it saw into a behaviour artifact, and pins it.

When a consumer needs a field the locked controller does not define, the
answer is a capture of a newer controller that defines it, or "no". Never add
the field by hand. When a consumer needs to know how the controller behaves,
the answer is a probe, not a comment or a constant.

One older exception remains, and it is being removed: the `add = true`
compatibility fields in `overrides/fields.toml`. It is not a pattern to
extend.

## Where each thing comes from

| What | Source | Lands in |
|---|---|---|
| Fields and types of v1 objects (`networkconf`, `wlanconf`, settings, ...) | `api/fields/*.json` in the locked jar | `unifi/*.generated.go`, `unifi/settings/*.generated.go` |
| Validation patterns and enums | the same field definitions | `FieldValidationPatterns` and the `<Type><Field>Values` enums |
| Which fields are secrets | `sensitive_metadata.json` in the jar | `SensitiveFieldsByCollection`, and the error-path redactor |
| Which release defines a field | the floor and current captures, compared | `FieldLifecycle` |
| Fields of v2 objects (`/v2/api/...`) | the controller's compiled classes, read at extraction (`cmd/fields/v2classes.go`, see below) | the same generated files |
| Behaviour: required fields, ranges, clearing semantics, capability gates, platform rules | integration probes, recorded | `schemas/behavior.json` (current release), `schemas/behavior.floor.json` (floor release) |
| Which network type the UI sends a field for (`UISendsWhen`, positive only) | the release's web UI bundle, its form serialisers read with a JavaScript parser (`cmd/fields/uibundle.go`) | `BehaviorFor(version).UISendsWhen` |
| Each resource's collection name and envelope fields | the definition each type is generated from, and the envelope the generator adds | `ResourceCollections`, `EnvelopeFields`, and `collection` and `envelope` in the wire contract |
| What the client puts on the wire, per type and field | the generated types and the behaviour artifacts | `wirecontract/wire_contract.json` |

The SDK serves two releases at once: a floor (`schemas/FLOOR_VERSION`) and
the current capture (`schemas/VERSION`). Each has its own lock and its own
behaviour artifact. `BehaviorFor(version)` returns the behaviour measured on
the release a running controller matches, so a consumer never has to assume
two releases agree.

## v2 objects come from the classes

### v2 definitions

The v2 objects come from the controller's compiled classes. Obfuscation
renamed the classes but kept the annotations Spring and Jackson read. A
route annotation names the endpoint, the method's `@RequestBody` parameter
and return type name the DTO classes, and the Jackson annotations on those
classes give the wire names. A polymorphic type's `@JsonSubTypes` gives its
branches and the fields each branch carries. `overrides/resources/` keeps
only `Site` and `SiteHealth`, which have neither a field definition nor a
route.

### Enum spellings and validators

A class names an enum's constants but not how the wire spells them, so a v2
enum field publishes a validator only once its spellings are measured. The
enum probes (`unifi/v2_enum_spelling_integration_test.go`) first send a
value the controller cannot read. Its refusal lists the enum's constants,
and the probe writes each constant in each candidate spelling. The
published fact is the value the controller then stored and read back. A
request built from the controller's own refusal in the same run is a
measurement, not a guess. A field with any constant left unmeasured
publishes no list.

### EXTERNAL_SOURCE breaks the firewall policy listing

On 10.6.109 and 11.0.104, creating a firewall policy whose
`source.matching_target` is `EXTERNAL_SOURCE` is answered with HTTP 500 and
no id. From then on `GET /v2/api/site/<site>/firewall-policies` answers
HTTP 500 with a body that is not JSON. The class-fields and enum probes
each reach that create after dozens of others that left the listing
intact, and both saw it break straight after this one, on every lane. That
isolates the trigger. Whether deleting the policy brings the listing back
is not measured: the create gives no id, and the collection has no
single-object GET, so the only way to find the policy is the listing that
broke.

The published fact will be FirewallPolicy
`value_verdicts["source.matching_target"]["EXTERNAL_SOURCE"]`: "stored;
afterwards the collection lists HTTP 500, not JSON" while the bug stands,
"stored; collection still lists" once a release fixes it. The class-fields
and enum probes write it in record runs, as does
`TestIntegrationFirewallPolicyExternalSourceBreaksListing`, which makes
just that create on a fresh site and tries the delete. The verdict enters
the artifacts at the next record run. Until then the pinned facts of the
other two probes check the breakage on every sweep, and the dedicated
probe runs only in record runs until its own facts are pinned.

### Applicability

`branches` and `applies_when` say which fields each branch of an object
stores: stored on this branch, including the fields the branch's base body
sends. A branch is listed only when the controller stored its base create,
so a field the base body sent counts as stored there even though the sweep
never tried it as a candidate on that branch. The sweep records an outcome
for every candidate except the base body's and branch key's fields, so
`applies_when` is derived from `field_outcomes` alone and
`go run ./cmd/rederive-applicability` redraws it in the recorded artifacts
when the derivation changes. `read_only` lists fields a write leaves alone, and
`secret_in_clear` lists secrets a read returns as written.
`controller_populates` lists, per branch, the fields the controller fills
in itself on a fresh object, and `validated_on` the branches that refuse a
value a field's pattern rules out. `field_outcomes` is the per-branch,
per-field record the others are drawn from. For `networkconf` all of them
are measured by the applicability sweeps
(`unifi/network_applicability_integration_test.go`). For v2 polymorphic
types, `branches` and `applies_when` are declared by the classes'
`@JsonSubTypes`.

## What overrides may do

`overrides/fields.toml` shapes what the controller defined. It never invents.

Allowed:

- REST path corrections (`path`, `list_path`).
- Go naming pins (`name`), wire retags (`json`, such as `_id` to `id` on true
  v2 objects) and envelope removals (`remove`).
- Shape pins: `omitempty`, `pointer`, `readonly`, `nil_as_empty`, and custom
  unmarshalling for a controller that sends a number where it defines a
  string.
- `sensitive = true` on a v2 field the controller was measured returning in
  clear text. `sensitive_metadata.json` does not cover v2 objects.

Not allowed:

- New `add = true` entries. The existing ones predate this rule. Do not add
  to them.
- Values the controller did not state: defaults, enum lists, ranges or
  required sets. Those are behaviour, and behaviour is measured.

Every override carries a comment saying why, with the measurement it rests on.

## Measuring a fact

Facts are recorded by the integration workflow
(`.github/workflows/integration.yaml`).

1. Write or extend a probe in `unifi/*_integration_test.go`. It measures
   through the raw session (`controllertest.Session`), not the typed client,
   so the SDK's own encoding cannot hide what the controller does. It reduces
   each outcome to a verdict: stored, stripped, or the controller's error code.
2. In record mode (`behaviorWriteRequested()`), the probe merges its verdicts
   into the artifact with `mergeBehaviorArtifact`. Outside record mode it
   compares against what is recorded and fails on any difference.
3. Dispatch the integration workflow with `record=true` and a narrow `run`
   pattern, on a branch of its own. The concurrency group is per branch, so
   two dispatches on one branch cancel each other.
4. Record runs print the artifact change as a `git diff` in each job's log.
   Extract it, `git apply` it, regenerate, and pin the verdicts in the probe's
   table (`checkFacts`). A verdict that is not pinned fails as `UNPINNED`.
5. Add a unit test that reads the published value through `BehaviorFor`, so
   a regeneration that drops it fails without a controller.

Steps 3 and 4 need maintainer access to CI. A contributor writes the probe
and its unit test, then opens a pull request. A maintainer runs the record
run and adds the recorded result to the branch.

Probe output never contains secrets. Report a secret's shape (absent, empty,
verbatim, or a different value of some length), never its value.

## Regenerating

```sh
GO_UNIFI_CONTENT_STORE=<store> go generate ./...
go run ./cmd/rebuild-manifest -root=. > schemas/GENERATED_SHA256
```

The store holds the locked controller artifacts by SHA-256. They are not
redistributed, so only maintainers can regenerate. A contributor whose
change moves a generator input opens the pull request without the
regenerated files, and a maintainer regenerates on the branch.

Generation never downloads anything. It fails if the bytes are missing or
changed, and on success it re-stamps the lock's input digests. Commit the
generated files, the lock and `GENERATED_SHA256` together. A commit that
changes generator inputs carries its regenerated output, so every commit
builds and generates cleanly on its own. Never edit a `*.generated.go` file.

An edit to `overrides/resources/` changes the locked structural snapshot.
Generation then stops and names the digest it measured. Record that digest,
and the edited file's own SHA-256, in both `schemas/capture.lock.json` and
`schemas/floor.lock.json`, then generate again.

Capturing a new controller release is its own piece of work, with its own
review. It does not happen inside another change. See
[schemas/README.md](../../schemas/README.md).

## Tests

- `go test ./...` runs the unit and schema tests. No controller, no Docker.
- `go test -tags integration ./...` boots controllers.
- The integration suite is sharded by test name. `internal/integrationshards`
  fails unless every integration test falls in exactly one shard.
