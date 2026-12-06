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
go.mod/go.sum; the `rebuild` workflow is what proves dep-caused drift.

`cmd/wirecontract` runs second, over the tree `cmd/fields` just wrote, and
records `wirecontract/wire_contract.json`: every wire object, its fields in
declaration order with their Go declarations and omitempty, the generated
constraint tables re-serialized, and the measured behaviour from
`schemas/behavior.json` rekeyed onto the same type keys. It runs second
because the constraint tables are read as Go values rather than re-derived,
which is what keeps the artifact and the tables consumers already use from
drifting apart. Package `wirecontract` embeds the result, so a consumer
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

- `overrides/fields.toml` — per-field pins: serialization shape and fields
  upstream dropped that the controller still honors. Measured ownership
  lives in the `ownership` and `uos_pins` sections of
  `schemas/behavior.json`, written by integration tests that create the
  object twice and diff what comes back; the tests fail when the controller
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
`schemas/behavior.json`: a re-measure moves the lock's input digest
exactly like an override edit does, and lands with its regenerate. Its
`writes` section decides real client code — the verb a create issues, the
path it writes to, and which fields lose `omitempty` because the
controller refuses a create without them — so a measured endpoint that
does not follow the usual shape is corrected by re-measuring it, not by
hand-editing the generated file. See `overrides/README.md` and
COMPATIBILITY.md for the retention policy.

## Facts from the classes and from probes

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

### Test contexts

A test's context holds the boot budget plus the test's own work.
`MutatingHarness` and `PrivateMutatingHarness` take only the work and add
the boot themselves. A test that boots a controller directly builds its
context as `StandaloneBoot`, `UOSBoot` or `HarnessBoot()` plus its work.
`UOSBoot` comes from the health windows of the pinned UniFi OS images, so
an image bump moves it. `TestHarnessContextsHoldTheirBoots` checks every
context, and `TestBinaryTimeoutsHoldTheirTests` checks that each package's
`-timeout` in the integration workflow holds its longest test plus 5
minutes.

## CI model

One set of workflows serves both forges. A `.forgejo/workflows` directory
would replace `.github/workflows` rather than add to it, so everything
lives under `.github/workflows/`. The `ci` jobs run on both forges and
pick their runner from `github.server_url`; every other job carries a
`github.server_url` guard naming the one forge it belongs to. Nothing
here is portable to an arbitrary Actions-compatible forge: each job
names its own.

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
| `ci` | push, PR | unit tests, lint, lock verification without the artifact; both forges |
| `integration` | PR, nightly, dispatch | sim controller + emulated devices, full suite |
| `capture` | manual dispatch | fetch artifact, propose lock, regenerate, open PR |
| `auto-release` | merge touching schemas/{VERSION,SOURCE,ARTIFACT} | apidiff, then tag the next minor |
| `release` | tag push | goreleaser release notes naming the controller train |
| `rebuild` | generator input or output changes, dispatch | from-scratch regenerate-and-diff on a stock runner |

## Releasing for a new controller version

1. [unifi-containers](https://github.com/jamesbraid/unifi-containers)
   publishes the `<version>-sim` image (the one prerequisite outside this
   repo).
2. Run the **capture** workflow with the artifact URL from Ubiquiti's
   release notes. It proposes the new lock, regenerates, and opens the
   schema PR with an apidiff summary — the regeneration diff is the
   discovered v1 surface.
3. The **integration** suite and the drift probe
   (`go test -tags integration ./cmd/fields -run TestIntegrationV2Drift`)
   run against the new controller on the schema PR. A drift-probe failure
   is a field the controller writes that its DTO classes, as read, do not
   declare: a gap in `cmd/fields/v2classes.go`, not a field to type in.
4. Re-measure ownership wherever the controller changed: run the ownership
   integration test (`unifi/preference_ownership_integration_test.go`) with
   `BEHAVIOR_WRITE=1` on the standalone harness, then on the UniFi OS
   harness (`UNIFI_TEST_HARNESS=uos`) for the `uos_pins` half, and review
   the `schemas/behavior.json` diff it writes.
5. Merge. **auto-release** tags the next minor unless apidiff found a
   break, in which case the version bump is a human decision.

Every step is reproducible from public inputs: the same capture,
integration, and rebuild commands run from a laptop with nothing but this
repository, Docker, and the artifact URL.

## Versioning

Each release names the one controller train it was generated and tested
against. Semantic versioning tracks the Go API. Controller-forced breaking
changes ship in documented minor releases rather than a `/vN` bump per
train. Pin an exact version for module-strict guarantees. COMPATIBILITY.md
is the full policy.
