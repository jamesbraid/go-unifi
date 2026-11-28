package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ubiquiti-community/go-unifi/internal/behavior"
)

func TestMergeDefinitionsKeepsBothReleasesFields(t *testing.T) {
	floor := map[string]any{
		"name":    "",
		"ld_mode": "true|false",
		"nested":  map[string]any{"a": "", "gone": "[0-9]"},
	}
	current := map[string]any{
		"name":      "^.{1,64}$",
		"ld_status": "true|false",
		"nested":    map[string]any{"a": "", "added": "true|false"},
	}
	life := map[string]lifecycle{}
	var retyped []string
	merged := mergeDefinitions(floor, current, "10.6.109", "11.0.104", "", life, &retyped)

	if len(retyped) != 0 {
		t.Fatalf("retyped = %v, want none", retyped)
	}
	if merged["name"] != "^.{1,64}$" {
		t.Errorf("a field both define takes the current validation; got %v", merged["name"])
	}
	for _, key := range []string{"ld_mode", "ld_status"} {
		if _, ok := merged[key]; !ok {
			t.Errorf("%s missing from the union", key)
		}
	}
	nested := merged["nested"].(map[string]any)
	if _, ok := nested["gone"]; !ok {
		t.Error("nested floor-only field missing from the union")
	}
	want := map[string]lifecycle{
		"ld_mode":      {Until: "11.0.104"},
		"ld_status":    {Since: "11.0.104"},
		"nested.gone":  {Until: "11.0.104"},
		"nested.added": {Since: "11.0.104"},
	}
	for path, l := range want {
		if life[path] != l {
			t.Errorf("lifecycle[%s] = %+v, want %+v", path, life[path], l)
		}
	}
	if len(life) != len(want) {
		t.Errorf("lifecycle has %d entries, want %d: %v", len(life), len(want), life)
	}
}

func TestMergeDefinitionsNamesARetypedField(t *testing.T) {
	floor := map[string]any{"date": "", "count": "[0-9]"}
	current := map[string]any{"date": "^[0-9]+$", "count": "[0-9]"}
	var retyped []string
	mergeDefinitions(floor, current, "10.6.109", "11.0.104", "", map[string]lifecycle{}, &retyped)
	if len(retyped) != 1 || !strings.HasPrefix(retyped[0], "date: string on 10.6.109") {
		t.Fatalf("retyped = %v, want date reported", retyped)
	}
}

func TestMergeFieldDirsKeepsAResourceOnlyTheFloorHas(t *testing.T) {
	root := t.TempDir()
	write := func(dir, name string, doc map[string]any) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(doc)
		if err := os.WriteFile(filepath.Join(root, dir, name), raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("floor", "WlanGroup.json", map[string]any{"name": ""})
	write("floor", "PortConf.json", map[string]any{"name": ""})
	write("current", "PortConf.json", map[string]any{"name": ""})
	write("current", "Lte.json", map[string]any{"enabled": "true|false"})

	life, err := mergeFieldDirs(filepath.Join(root, "floor"), filepath.Join(root, "current"),
		filepath.Join(root, "out"), "10.6.109", "11.0.104")
	if err != nil {
		t.Fatal(err)
	}
	if life["WlanGroup.json"][""] != (lifecycle{Until: "11.0.104"}) {
		t.Errorf("WlanGroup lifecycle = %+v", life["WlanGroup.json"])
	}
	if life["Lte.json"][""] != (lifecycle{Since: "11.0.104"}) {
		t.Errorf("Lte lifecycle = %+v", life["Lte.json"])
	}
	if _, ok := life["PortConf.json"]; ok {
		t.Errorf("PortConf is identical in both and should carry no lifecycle: %+v", life["PortConf.json"])
	}
	for _, f := range []string{"WlanGroup.json", "PortConf.json", "Lte.json"} {
		if _, err := os.Stat(filepath.Join(root, "out", f)); err != nil {
			t.Errorf("%s not written to the union: %v", f, err)
		}
	}
}

// A field stays required only where every release serving the resource
// requires it. The floor's FirewallRule contract survives because the
// current release does not serve the collection; PortProfile's name does
// not, because the floor serves port profiles without one. The create
// endpoint follows the newest release that measured the resource.
func TestSharedWriteContractsKeepOnlyWhatEveryServingReleaseRequires(t *testing.T) {
	floor := behavior.Artifact{Writes: map[string]behavior.WriteContract{
		"FirewallRule": {
			CreateVerb: "POST", CreatePath: "api/s/{site}/rest/firewallrule",
			RequiredOnCreate: []string{"action", "rule_index", "ruleset"},
		},
		"PortProfile": {CreateVerb: "POST", CreatePath: "api/s/{site}/rest/portconf"},
	}}
	current := behavior.Artifact{Writes: map[string]behavior.WriteContract{
		"FirewallRule": {NotServed: "known-good create answered HTTP 200 with no _id and stored nothing"},
		"PortProfile":  {CreateVerb: "POST", CreatePath: "api/s/{site}/rest/portconf", RequiredOnCreate: []string{"name"}},
		"DeviceTag":    {CreateVerb: "POST", CreatePath: "v2/api/site/{site}/device-tags", RequiredOnCreate: []string{"name"}},
	}}
	got := sharedWriteContracts([]releaseBehavior{
		{Release: "10.6.109", Measured: floor},
		{Release: "11.0.104", Measured: current},
	})

	if r := got["FirewallRule"].RequiredOnCreate; !slices.Equal(r, []string{"action", "rule_index", "ruleset"}) {
		t.Errorf("FirewallRule requires %v, want the floor's action, rule_index, ruleset", r)
	}
	if got["FirewallRule"].CreatePath != "" {
		t.Errorf("FirewallRule create path %q, want the current release's (none)", got["FirewallRule"].CreatePath)
	}
	if r := got["PortProfile"].RequiredOnCreate; r != nil {
		t.Errorf("PortProfile requires %v; only the current release does, so the shared contract is empty", r)
	}
	if r := got["DeviceTag"].RequiredOnCreate; !slices.Equal(r, []string{"name"}) {
		t.Errorf("DeviceTag requires %v; the only release serving it requires name", r)
	}
	if got["DeviceTag"].CreatePath != "v2/api/site/{site}/device-tags" {
		t.Errorf("a resource only the current release has lost its create path: %+v", got["DeviceTag"])
	}
}
