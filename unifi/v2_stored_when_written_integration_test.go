//go:build integration

package unifi

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ubiquiti-community/go-unifi/internal/behavior"
)

// v2DefinitionPath picks a v2 document's definitions for the release
// running, the way networkDefinitionsPath does for networkconf: the floor's
// tracked copy, the captured release's staged by generation, or the merged
// definitions of both.
func v2DefinitionPath(root, running, document string) string {
	floor, _ := os.ReadFile(filepath.Join(root, "schemas", "FLOOR_VERSION"))
	if strings.TrimSpace(string(floor)) == running {
		return filepath.Join(root, "schemas", "floor", "fields", document+".json")
	}
	staged := filepath.Join(root, "schemas", "fields", document+".json")
	if _, err := os.Stat(staged); err == nil {
		return staged
	}
	return filepath.Join(root, "schemas", "union", "fields", document+".json")
}

// jsonFieldTypes maps each wire name of a struct to its Go type, pointers
// removed, so a probe writes the JSON kind the SDK sends.
func jsonFieldTypes(typ reflect.Type) map[string]reflect.Type {
	out := map[string]reflect.Type{}
	for i := range typ.NumField() {
		f := typ.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "" || name == "-" {
			continue
		}
		ft := f.Type
		for ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		out[name] = ft
	}
	return out
}

// firewallPolicySideCandidates derives a value for every field the running
// release's classes declare on one side of a firewall policy, the target
// and zone aside: those every branch sends itself.
func firewallPolicySideCandidates(t *testing.T, root, running, side string) []applicabilityCandidate {
	t.Helper()
	path := v2DefinitionPath(root, running, "FirewallPolicy")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the FirewallPolicy definitions: %v", err)
	}
	var def map[string]any
	if err := json.Unmarshal(raw, &def); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	sideDef, _ := def[side].(map[string]any)
	typ := reflect.TypeFor[FirewallPolicySource]()
	if side == "destination" {
		typ = reflect.TypeFor[FirewallPolicyDestination]()
	}
	kinds := jsonFieldTypes(typ)
	var out []applicabilityCandidate
	for _, wire := range slices.Sorted(maps.Keys(sideDef)) {
		if wire == "matching_target" || wire == "zone_id" {
			continue
		}
		values, why := applicabilityValues(sideDef[wire], kinds[wire])
		out = append(out, applicabilityCandidate{wire: wire, values: values, unmeasured: why})
	}
	return out
}

// storedOutcome classifies what a reread holds for a field that was sent.
func storedOutcome(stored map[string]any, field string, sent any) string {
	got, ok := stored[field]
	switch {
	case !ok:
		return behavior.OutcomeStripped
	case jsonEqual(got, sent):
		return behavior.OutcomeStored
	default:
		return behavior.OutcomeNotAsSent
	}
}

// compareFieldOutcomes reports where a sweep's outcomes differ from what the
// release's artifact recorded for the resource. Only recorded branches and
// fields are compared: one the artifact lacks is a new measurement, which
// the next record run writes.
func compareFieldOutcomes(t *testing.T, root, resource string, got map[string]map[string]string) {
	t.Helper()
	art, _, err := behavior.Load(root)
	if err != nil {
		t.Fatalf("load %s: %v", behavior.Active(), err)
	}
	recorded := art.Writes[resource].FieldOutcomes
	if len(recorded) == 0 {
		t.Logf("%s has no recorded field outcomes yet; a record run writes them", resource)
		return
	}
	for _, branch := range slices.Sorted(maps.Keys(recorded)) {
		for _, field := range slices.Sorted(maps.Keys(recorded[branch])) {
			want := recorded[branch][field]
			if g, ok := got[branch][field]; ok && g != want {
				t.Errorf("%s %s @ %s: measured %q, recorded %q", resource, field, branch, g, want)
			}
		}
	}
}

// v2TopLevelCandidates derives a value for every top-level field a v2
// document's classes declare, for the release running.
func v2TopLevelCandidates(t *testing.T, root, running, document string, typ reflect.Type) []applicabilityCandidate {
	t.Helper()
	path := v2DefinitionPath(root, running, document)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the %s definitions: %v", document, err)
	}
	var def map[string]any
	if err := json.Unmarshal(raw, &def); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	kinds := jsonFieldTypes(typ)
	var out []applicabilityCandidate
	for _, wire := range slices.Sorted(maps.Keys(def)) {
		values, why := applicabilityValues(def[wire], kinds[wire])
		out = append(out, applicabilityCandidate{wire: wire, values: values, unmeasured: why})
	}
	return out
}

// writeOutcome spells one write's result in FieldOutcomes' terms. A create
// that was answered with a refusal is that refusal; one that measured
// nothing for another reason (why) is unmeasured; otherwise the reread
// says whether the field was kept.
func writeOutcome(stored map[string]any, field string, sent any, status int, refusal any, why string) string {
	switch {
	case strings.HasPrefix(why, "rejected "):
		code := ""
		if fields := strings.Fields(verdict(status, refusal)); len(fields) > 2 {
			code = fields[2]
		}
		return behavior.OutcomeRefused(status, code, sent, false)
	case why != "":
		return behavior.OutcomeUnmeasured(strings.TrimPrefix(why, "unmeasured: "))
	case stored == nil:
		return behavior.OutcomeUnmeasured("accepted, but nothing to read back")
	}
	return storedOutcome(stored, field, sent)
}

// compareStoredWhenWritten is compareFieldOutcomes for the unbranched
// fields.
func compareStoredWhenWritten(t *testing.T, root, resource string, got map[string]string) {
	t.Helper()
	art, _, err := behavior.Load(root)
	if err != nil {
		t.Fatalf("load %s: %v", behavior.Active(), err)
	}
	recorded := art.Writes[resource].StoredWhenWritten
	if len(recorded) == 0 {
		t.Logf("%s has no recorded stored_when_written yet; a record run writes it", resource)
		return
	}
	for _, field := range slices.Sorted(maps.Keys(recorded)) {
		if g, ok := got[field]; ok && g != recorded[field] {
			t.Errorf("%s %s: measured %q, recorded %q", resource, field, g, recorded[field])
		}
	}
}
