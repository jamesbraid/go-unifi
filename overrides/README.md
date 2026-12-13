# Overrides

Human-maintained schema inputs, layered on top of the definitions extracted
from the controller at build time (see `schemas/README.md` for the full
override-layer story):

- `resources/*.json`: whole-resource wire-format definitions for the two
  legacy v1 objects no controller schema file or route describes
  (`Site.json`, `SiteHealth.json`). Same format as the extracted files:
  wire field name → validation string. The v2 objects (`/v2/api/...`) are
  not here. `cmd/fields/v2classes.go` reads them from the controller's
  compiled classes during extraction, and a unit test keeps a hand-written
  v2 file from coming back.
- `fields.toml`: declarative per-resource REST paths, the controller route
  each v2 object's definition is read from (`v2_route`), and per-field
  overrides (shape pins, renames, wire retags, envelope removals). See its
  header comment for semantics. The existing `add = true` compatibility
  fields predate the rule against hand-added fields. Do not add new ones: a
  field the locked controller does not define needs a capture of a
  controller that does, not an override.

An edit to `resources/` must rest on a measurement against a live
controller, cited in the commit, because nothing else checks these files.
See [Where go-unifi's facts come from](../docs/development/where-facts-come-from.md).

Preference ownership (`auto|manual` modes) lives entirely in the
`ownership` and `uos_pins` sections of `schemas/behavior.json`, written by
`TestIntegrationPreferenceOwnership` (and the device port-override probe)
under `BEHAVIOR_WRITE=1` on each harness. It is never recorded here or by
hand.

## Provenance

`PowerSupervisor.json` from
[ubiquiti-community/unifi-api](https://github.com/ubiquiti-community/unifi-api)
is deliberately not imported.
`unifi/power_supervisor.go` is hand-tuned (semantic doc comments, computed
read-only fields, `PowerSupervisorSource` naming), and generating it today
would rename its nested types and drop that tuning for no functional gain.
Revisit if the wire format drifts.

`Site.json` and `SiteHealth.json` are reverse-engineered observations of
the controller's API. Nothing in this directory is extracted from Ubiquiti
software.
