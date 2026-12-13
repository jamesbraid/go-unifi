# Schema cache

`cmd/fields` generates the Go client from the JSON
field definitions the UniFi Network application ships inside
`internal-dependencies.jar`. The controller artifact and extracted definitions
are not committed or redistributed. A restricted content-addressed store holds
the retained artifact. This directory contains only permitted generated output,
digests, and provenance.

## Layout

```
capture.lock.json  controller and generator-input lock (tracked)
VERSION            Network version projection of capture.lock.json (tracked)
SOURCE             product/build projection of capture.lock.json (tracked)
ARTIFACT           source-location projection of capture.lock.json (tracked)
GENERATED_SHA256   complete generated-output digest (tracked)
behavior.json      measured controller behaviour, a generator input (tracked)
fields/            extracted structural snapshot plus overlays (gitignored)
fields/v2/         what the classes say about v2 objects that is not yet
                   published: enum candidates and subtype branches
metadata/          extracted sensitivity input (gitignored)
```

Do not edit `VERSION`, `SOURCE`, or `ARTIFACT`. Generation rewrites them from
the lock.

`GENERATED_SHA256` covers generated Go, the lock, the three compatibility
projections, and `wirecontract/wire_contract.json`. It does not hash itself.

## What the input digest covers

The lock's generator-input digest covers the generators themselves
(`cmd/fields`, `cmd/wirecontract`, `internal/behavior`,
`internal/capturelock`, `internal/fields`), `overrides/`, both generate
directives (`unifi/unifi.go` and `wirecontract/wirecontract.go`, the latter
also carrying the published artifact layout), and `behavior.json`. A
re-measure therefore moves the digest exactly as an override edit does.

Two inputs are deliberately not digested. `go.mod`/`go.sum` are left out
because a dependency bump changes nothing the generator reads. The other
hand-written `unifi/` files only steer name-collision avoidance. Covering
them would force a lock refresh on every client edit, and refreshing needs
the retained artifact that outside contributors do not hold. Drift from
either gap cannot ship silently: the `rebuild` workflow regenerates from
scratch on a stock runner and diffs the result against the committed
output.

## Regenerating

Set the restricted store path and generate from the lock:

```sh
export GO_UNIFI_CONTENT_STORE=/restricted/go-unifi/artifacts
go generate ./...
```

`cmd/fields` verifies the artifact size and SHA-256, Network version,
structural snapshot, and sensitivity snapshot before it replaces the local
cache. A missing object, corrupt lock, or snapshot mismatch stops the run.
A successful run re-stamps the lock's input digests and `GENERATED_SHA256`
for the tree it produced, so an input edit (generator code, an override, a
re-measure) is committed together with its regenerate and nothing else.

To propose a lock for a new artifact:

```sh
go run ./cmd/schema-capture \
  -file=/restricted/incoming/unifi.deb \
  -source-location=https://downloads.example.invalid/unifi.deb \
  -media-type=application/vnd.debian.binary-package \
  -product=unifi-controller \
  -build='v10.4.57+build-record' \
  -network-version=10.4.57 \
  -content-store="$GO_UNIFI_CONTENT_STORE"
```

Use `-url` instead of `-file` when capture should fetch an explicitly selected
artifact. Capture never discovers or blesses a replacement during ordinary
generation. Review the proposed lock and generated API changes together.

The lock records an operator-pinned checksum. Signing-key trust and key
rotation are release-workflow concerns, not part of this initial contract.

## Override layers

Schema adjustments are human-maintained under [overrides/](../overrides)
(the two legacy whole-resource definitions in `resources/`, declarative
field pins, compat fields and v2 routes in `fields.toml`), with conditional
logic in `cmd/fields/main.go` FieldProcessors and hand-written client code
in `unifi/`. Overrides shape what the controller defined. They never add a
field or state a value the controller did not, and an edit to `resources/`
needs a live measurement behind it.
[Where go-unifi's facts come from](../docs/development/where-facts-come-from.md)
has the full rule. See the comments at the top of `overrides/fields.toml`
for the selection rules. Hand-written files must not re-declare generated types (the
generator fails with a collision error naming the offending file).

## Live verification

`go test -tags integration ./internal/controllertest/ ./cmd/fields/` boots a
disposable simulation-mode controller and compares the v2 definitions read
from the controller's classes against what the live API serves. The
default image is already the published simulation image of the current
schema build (`admin`/`admin`, no setup wizard), so a bare run tests the
right version with no setup.

To pin explicitly, or test another build:

```sh
UNIFI_TEST_IMAGE="ghcr.io/jamesbraid/unifi-network:$(cat schemas/VERSION)-sim" \
  UNIFI_TEST_EXPECT_VERSION="$(cat schemas/VERSION)" \
  go test -tags integration ./internal/controllertest/ ./cmd/fields/
```

Images are published by github.com/jamesbraid/unifi-containers.
`UNIFI_TEST_EXPECT_VERSION` makes the smoke test fail unless the booted
controller reports exactly that version. CI uses it to verify the pin took.
To use an existing controller instead, point `UNIFI_TEST_URL` at it. The
controller must accept the demo `admin`/`admin` credentials.
