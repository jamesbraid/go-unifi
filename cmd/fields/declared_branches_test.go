package main

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/ubiquiti-community/go-unifi/internal/behavior"
)

// TestDeclaredBranchesFromTheFloorSideFiles maps the floor's tracked side
// files, the ones the floor capture wrote, so a change to the capture's
// shape or to the mapping shows up here rather than in a consumer.
func TestDeclaredBranchesFromTheFloorSideFiles(t *testing.T) {
	declared, err := loadDeclaredBranches("../../schemas/floor/fields")
	if err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(declared)); !slices.Equal(got, []string{"ClientInfo", "FirewallPolicy"}) {
		t.Fatalf("declared branches for %v, want ClientInfo and FirewallPolicy", got)
	}

	client := declared["ClientInfo"]
	if want := []string{"type=VPN", "type=WIRED", "type=WIRELESS"}; !slices.Equal(client.Branches, want) {
		t.Errorf("ClientInfo branches = %v, want %v", client.Branches, want)
	}
	for field, want := range map[string][]string{
		"vpn_type": {"type=VPN"},
		"mac":      {"type=WIRED", "type=WIRELESS"},
		"name":     {"type=VPN", "type=WIRED", "type=WIRELESS"},
	} {
		if got := client.AppliesWhen[field]; !slices.Equal(got, want) {
			t.Errorf("ClientInfo %s applies when %v, want %v", field, got, want)
		}
	}
	if got, ok := client.AppliesWhen["type"]; ok {
		t.Errorf("the discriminator is published as applying when %v; it is the branch key", got)
	}

	policy := declared["FirewallPolicy"]
	if len(policy.Branches) != 17 {
		t.Errorf("FirewallPolicy has %d branches, want the 8 destination and 9 source subtypes: %v",
			len(policy.Branches), policy.Branches)
	}
	for _, key := range policy.Branches {
		if !strings.HasPrefix(key, "source.matching_target=") && !strings.HasPrefix(key, "destination.matching_target=") {
			t.Errorf("FirewallPolicy branch %q is keyed on neither side's matching_target", key)
		}
	}
	for field, want := range map[string][]string{
		"source.ips":      {"source.matching_target=IP"},
		"destination.ips": {"destination.matching_target=IP"},
	} {
		if got := policy.AppliesWhen[field]; !slices.Equal(got, want) {
			t.Errorf("FirewallPolicy %s applies when %v, want %v", field, got, want)
		}
	}
	// A field on one side is governed by that side's discriminator alone.
	zone := policy.AppliesWhen["source.zone_id"]
	if len(zone) != 9 || slices.ContainsFunc(zone, func(k string) bool { return strings.HasPrefix(k, "destination.") }) {
		t.Errorf("source.zone_id applies when %v, want every source subtype and no destination one", zone)
	}
	if _, ok := policy.AppliesWhen["action"]; ok {
		t.Error("action is outside both polymorphic objects, yet is published with branches")
	}
}

// TestDeclaredBranchKeyRefusesAmbiguousNames checks a subtype name that
// would read as two pairs is refused instead of published.
func TestDeclaredBranchKeyRefusesAmbiguousNames(t *testing.T) {
	_, err := declaredApplicabilityFrom(map[string]map[string][]string{
		"type": {"A,b=c": {"x"}},
	})
	if err == nil {
		t.Fatal("a subtype named \"A,b=c\" was mapped to a branch key")
	}
}

// TestReleaseBehaviorPublishesDeclaredBranches checks the class-declared
// branches reach BehaviorFor beside a measured sweep, and that a type
// carrying both is refused.
func TestReleaseBehaviorPublishesDeclaredBranches(t *testing.T) {
	declared := map[string]declaredApplicability{"ClientInfo": {
		Branches:    []string{"type=VPN", "type=WIRED"},
		AppliesWhen: map[string][]string{"vpn_type": {"type=VPN"}},
	}}
	measured := behavior.Artifact{Writes: map[string]behavior.WriteContract{
		"Network": {Branches: []string{"purpose=corporate"}, AppliesWhen: map[string][]string{"vlan": {}}},
	}}
	src := flatSource(t, []releaseBehavior{{Release: "11.0.104", Measured: measured, Declared: declared}})
	for _, want := range []string{
		`Branches: map[string][]string{ "ClientInfo": {"type=VPN", "type=WIRED"}, "Network": {"purpose=corporate"}, },`,
		`AppliesWhen: map[string]map[string][]string{ "ClientInfo": { "vpn_type": {"type=VPN"}, }, "Network": { "vlan": {}, }, },`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("release behaviour lacks %s", want)
		}
	}

	measured.Writes["ClientInfo"] = behavior.WriteContract{Branches: []string{"type=VPN"}}
	if _, err := generateReleaseBehaviorFile([]releaseBehavior{
		{Release: "11.0.104", Artifact: behavior.Path, Measured: measured, Declared: declared},
	}); err == nil {
		t.Error("a type with measured and declared branches was published")
	}
}
