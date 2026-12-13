# Moving to a new controller release

Follow these steps to generate, measure and release go-unifi against a new
UniFi Network release. The capture command and its flags are in
[schemas/README.md](../../schemas/README.md), and the rules for where each field
and fact comes from are in
[where-facts-come-from.md](where-facts-come-from.md).

1. [unifi-containers](https://github.com/jamesbraid/unifi-containers)
   publishes the `<version>-sim` image (the one prerequisite outside this
   repo).
2. Run the **capture** workflow with the artifact URL from Ubiquiti's
   release notes. It proposes the new lock, regenerates, and opens the
   schema PR with an apidiff summary. The regeneration diff is the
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
5. Merge, then tag the release commit by hand: the next minor, or a /v2
   major if apidiff found a break that cannot ship as a documented minor.
   Nothing tags automatically.

Every step is reproducible from public inputs: the same capture,
integration, and rebuild commands run from a laptop with nothing but this
repository, Docker, and the artifact URL.
