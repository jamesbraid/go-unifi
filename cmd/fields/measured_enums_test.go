package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/ubiquiti-community/go-unifi/internal/behavior"
	"github.com/ubiquiti-community/go-unifi/internal/fields"
)

// natEnumResource builds a cut-down Nat with one top-level enum field, one
// inside a nested object, and one inside a list of objects, the three shapes
// a measured path can name.
func natEnumResource() *ResourceInfo {
	r := NewResource("Nat", "nat")
	root := r.Types["Nat"]
	root.Fields["SettingPreference"] = NewFieldInfo("SettingPreference", "setting_preference", fields.String, "", true, false, false, "")
	root.Fields["RuleIndex"] = NewFieldInfo("RuleIndex", "rule_index", fields.Int, "", true, false, true, fields.Number)

	filter := NewFieldInfo("SourceFilter", "source_filter", "NatSourceFilter", "", true, false, true, "")
	filter.Fields = map[string]*FieldInfo{
		"FilterType": NewFieldInfo("FilterType", "filter_type", fields.String, "", true, false, false, ""),
	}
	root.Fields["SourceFilter"] = filter
	r.Types["NatSourceFilter"] = filter

	areas := NewFieldInfo("Areas", "areas", "NatAreas", "", true, true, false, "")
	areas.Fields = map[string]*FieldInfo{
		"AreaType": NewFieldInfo("AreaType", "area_type", fields.String, "", true, false, false, ""),
	}
	root.Fields["Areas"] = areas
	r.Types["NatAreas"] = areas
	return r
}

func enumRelease(version string, vocab map[string]behavior.EnumVocabulary) releaseBehavior {
	return releaseBehavior{Release: version, Measured: behavior.Artifact{Writes: map[string]behavior.WriteContract{
		"Nat": {CreatePath: "v2/api/site/{site}/nat", Enums: vocab},
	}}}
}

// TestMeasuredEnumPublishesValues checks the whole path for a field measured
// on both releases: the spellings both round-trip become the validator, and
// renderValidationFile turns that into the pattern and the Values variable a
// v1 enumeration gets.
func TestMeasuredEnumPublishesValues(t *testing.T) {
	both := behavior.EnumVocabulary{
		Accepted: map[string]string{"AUTO": "auto", "MANUAL": "manual", "auto": "auto", "manual": "manual"},
	}
	releases := []releaseBehavior{
		enumRelease("10.6.109", map[string]behavior.EnumVocabulary{"setting_preference": both}),
		enumRelease("11.0.104", map[string]behavior.EnumVocabulary{"setting_preference": both}),
	}
	values := sharedEnumValues(releases, "Nat", nil)
	if got, want := values["setting_preference"], []string{"auto", "manual"}; !slices.Equal(got, want) {
		t.Fatalf("published %v, want only the spellings that read back as written, %v", got, want)
	}

	r := natEnumResource()
	if err := applyMeasuredEnums(r, values); err != nil {
		t.Fatal(err)
	}
	src, err := renderValidationFile("unifi", collectValidation(r))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"setting_preference": "auto|manual"`,
		`var NatSettingPreferenceValues = []string{"auto", "manual"}`,
		`"setting_preference": {Pattern: "auto|manual", Values: []string{"auto", "manual"}}`,
	} {
		if !strings.Contains(string(src), want) {
			t.Errorf("validation file lacks %s:\n%s", want, src)
		}
	}
}

// TestUnmeasuredEnumPublishesNothing covers each way a field falls short of a
// complete measurement: a constant no create could carry, a release that
// carries the field and never measured it, and two releases that share no
// round-tripping spelling. None may produce a validator.
func TestUnmeasuredEnumPublishesNothing(t *testing.T) {
	complete := behavior.EnumVocabulary{Accepted: map[string]string{"NONE": "NONE", "NETWORK_CONF": "NETWORK_CONF"}}
	for name, releases := range map[string][]releaseBehavior{
		"a constant left unmeasured": {
			enumRelease("10.6.109", map[string]behavior.EnumVocabulary{"source_filter.filter_type": complete}),
			enumRelease("11.0.104", map[string]behavior.EnumVocabulary{"source_filter.filter_type": {
				Accepted:   complete.Accepted,
				Unmeasured: []string{"FIREWALL_GROUPS"},
			}}),
		},
		"a serving release with no measurement": {
			enumRelease("10.6.109", nil),
			enumRelease("11.0.104", map[string]behavior.EnumVocabulary{"source_filter.filter_type": complete}),
		},
		"no spelling both releases round-trip": {
			enumRelease("10.6.109", map[string]behavior.EnumVocabulary{"source_filter.filter_type": {
				Accepted: map[string]string{"none": "none", "network_conf": "network_conf"},
			}}),
			enumRelease("11.0.104", map[string]behavior.EnumVocabulary{"source_filter.filter_type": complete}),
		},
		"spellings stored but never read back as written": {
			enumRelease("11.0.104", map[string]behavior.EnumVocabulary{"source_filter.filter_type": {
				Accepted: map[string]string{"NONE": "none", "NETWORK_CONF": "network_conf"},
			}}),
		},
	} {
		t.Run(name, func(t *testing.T) {
			values := sharedEnumValues(releases, "Nat", nil)
			if len(values) != 0 {
				t.Fatalf("published %v", values)
			}
			r := natEnumResource()
			if err := applyMeasuredEnums(r, values); err != nil {
				t.Fatal(err)
			}
			src, err := renderValidationFile("unifi", append(collectValidation(r),
				validationEntry{TypeName: "Nat", FieldName: "Placeholder", JSONName: "placeholder", Pattern: "a|b", FieldType: fields.String}))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(src), "FilterType") || strings.Contains(string(src), "filter_type") {
				t.Errorf("an incomplete measurement reached the validation file:\n%s", src)
			}
		})
	}
}

// TestMeasuredEnumReleaseThatLacksTheField checks that a release whose
// definitions do not carry a field has no say in its vocabulary, and that a
// release that does not serve the resource has none either.
func TestMeasuredEnumReleaseThatLacksTheField(t *testing.T) {
	vocab := behavior.EnumVocabulary{Accepted: map[string]string{"SPECIFIC": "SPECIFIC", "INTERFACE_MAIN": "INTERFACE_MAIN"}}
	releases := []releaseBehavior{
		enumRelease("10.6.109", nil),
		enumRelease("11.0.104", map[string]behavior.EnumVocabulary{"source_filter.address_matching_type": vocab}),
	}
	life := map[string]lifecycle{"source_filter.address_matching_type": {Since: "11.0.104"}}
	values := sharedEnumValues(releases, "Nat", life)
	if got := values["source_filter.address_matching_type"]; !slices.Equal(got, []string{"INTERFACE_MAIN", "SPECIFIC"}) {
		t.Errorf("a field only 11.0.104 defines published %v; the floor, which lacks it, has no say", got)
	}
	if len(sharedEnumValues(releases, "Nat", nil)) != 0 {
		t.Error("without the lifecycle the floor carries the field, and its missing measurement must block publishing")
	}

	notServed := []releaseBehavior{
		{Release: "10.6.109", Measured: behavior.Artifact{Writes: map[string]behavior.WriteContract{
			"Nat": {NotServed: "known-good create refused"},
		}}},
		enumRelease("11.0.104", map[string]behavior.EnumVocabulary{"type": {
			Accepted: map[string]string{"DNAT": "DNAT", "SNAT": "SNAT"},
		}}),
	}
	if got := sharedEnumValues(notServed, "Nat", nil)["type"]; !slices.Equal(got, []string{"DNAT", "SNAT"}) {
		t.Errorf("a release that does not serve the resource blocked its vocabulary: %v", got)
	}
}

// TestMeasuredEnumPaths checks the path spelling the artifact uses reaches
// nested and list-of-object fields, and that a path no field answers to or a
// non-string field is refused rather than skipped.
func TestMeasuredEnumPaths(t *testing.T) {
	r := natEnumResource()
	err := applyMeasuredEnums(r, map[string][]string{
		"source_filter.filter_type": {"NONE", "NETWORK_CONF"},
		"areas[].area_type":         {"normal", "stub"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Types["NatSourceFilter"].Fields["FilterType"].FieldValidation; got != "NONE|NETWORK_CONF" {
		t.Errorf("source_filter.filter_type validator %q", got)
	}
	if got := r.Types["NatAreas"].Fields["AreaType"].FieldValidation; got != "normal|stub" {
		t.Errorf("areas[].area_type validator %q", got)
	}

	if err := applyMeasuredEnums(natEnumResource(), map[string][]string{"no_such_field": {"A", "B"}}); err == nil {
		t.Error("a measured path no field answers to was accepted")
	}
	if err := applyMeasuredEnums(natEnumResource(), map[string][]string{"rule_index": {"1", "2"}}); err == nil {
		t.Error("a measured spelling was applied to an integer field")
	}
}

// TestEnumPatternQuotesSpellings checks a spelling carrying a regex
// character matches only itself, and that such a pattern yields no Values
// list rather than one enumValues would have to guess at.
func TestEnumPatternQuotesSpellings(t *testing.T) {
	p := enumPattern([]string{"ax.25", "tcp"})
	if p != `ax\.25|tcp` {
		t.Fatalf("pattern %q", p)
	}
	re, err := compileAnchored(p)
	if err != nil {
		t.Fatal(err)
	}
	if re.MatchString("axx25") || !re.MatchString("ax.25") {
		t.Errorf("%q does not match exactly its spellings", p)
	}
	if enumValues(p) != nil {
		t.Errorf("enumValues split a quoted pattern: %v", enumValues(p))
	}
}

// TestReleaseBehaviorPublishesFieldEnums checks each release's own
// vocabulary reaches BehaviorFor, unmeasured constants included, since that
// is where a consumer reads what the shared validator leaves out.
func TestReleaseBehaviorPublishesFieldEnums(t *testing.T) {
	src, err := generateReleaseBehaviorFile([]releaseBehavior{
		enumRelease("11.0.104", map[string]behavior.EnumVocabulary{"source_filter.filter_type": {
			Accepted:   map[string]string{"NONE": "NONE"},
			Refused:    []string{"none"},
			Unmeasured: []string{"FIREWALL_GROUPS"},
		}}),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `"source_filter.filter_type": {Accepted: map[string]string{"NONE": "NONE"}, Refused: []string{"none"}, Unmeasured: []string{"FIREWALL_GROUPS"}}`
	if !strings.Contains(string(src), want) {
		t.Errorf("release behaviour lacks %s:\n%s", want, src)
	}
}
