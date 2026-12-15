package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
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

// ospfAuthCandidates is what OSPFRouter's class gives for
// interfaces.authentication_type: three constants, each with a lowercase
// @JsonValue string.
var ospfAuthCandidates = map[string]map[string]enumCandidates{"OSPFRouter": {
	"interfaces.authentication_type": {
		Constants: []string{"OFF", "PLAIN_TEXT", "MD5"},
		JSONValue: map[string]string{"OFF": "off", "PLAIN_TEXT": "plain_text", "MD5": "md5"},
	},
}}

func ospfRelease(version string, v behavior.EnumVocabulary) releaseBehavior {
	return releaseBehavior{Release: version, Measured: behavior.Artifact{Writes: map[string]behavior.WriteContract{
		"OSPFRouter": {Enums: map[string]behavior.EnumVocabulary{"interfaces[].authentication_type": v}},
	}}}
}

// TestEnumConstantWithAnUnmeasuredSpellingPublishesNothing is the OSPF
// authentication case. The controller stored off, refused MD5 and
// PLAIN_TEXT as unreadable, and refused md5 and plain_text for a missing
// key the probe does not send, so the lowercase spellings landed in neither
// Accepted nor Refused. Publishing "off" would reject md5 and plain_text,
// which the controller takes once a key is sent.
func TestEnumConstantWithAnUnmeasuredSpellingPublishesNothing(t *testing.T) {
	for name, v := range map[string]behavior.EnumVocabulary{
		"as recorded": {
			Accepted: map[string]string{"off": "off"},
			Refused:  []string{"MD5", "OFF", "PLAIN_TEXT"},
		},
		"MD5 refused only": {
			Accepted: map[string]string{"off": "off"},
			Refused:  []string{"MD5"},
		},
		"md5 and PLAIN_TEXT listed unmeasured": {
			Accepted:   map[string]string{"off": "off"},
			Refused:    []string{"MD5"},
			Unmeasured: []string{"PLAIN_TEXT"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			releases := []releaseBehavior{ospfRelease("10.6.109", v), ospfRelease("11.0.104", v)}
			for i := range releases {
				releases[i].markUnresolvedConstants(ospfAuthCandidates)
			}
			if values := sharedEnumValues(releases, "OSPFRouter", nil); len(values) != 0 {
				t.Errorf("published %v while md5 and plain_text were never measured", values)
			}
			got := releases[1].Measured.Writes["OSPFRouter"].Enums["interfaces[].authentication_type"].Unmeasured
			if want := []string{"MD5", "PLAIN_TEXT"}; !slices.Equal(got, want) {
				t.Errorf("unmeasured = %v, want %v", got, want)
			}
		})
	}

	// Every spelling refused for its value is a measurement: the constant
	// is genuinely refused, and what was stored is published.
	refused := behavior.EnumVocabulary{
		Accepted: map[string]string{"off": "off", "plain_text": "plain_text"},
		Refused:  []string{"MD5", "OFF", "PLAIN_TEXT", "md5"},
	}
	releases := []releaseBehavior{ospfRelease("11.0.104", refused)}
	releases[0].markUnresolvedConstants(ospfAuthCandidates)
	if got := sharedEnumValues(releases, "OSPFRouter", nil)["interfaces[].authentication_type"]; !slices.Equal(got, []string{"off", "plain_text"}) {
		t.Errorf("a constant refused in every spelling blocked the vocabulary: published %v", got)
	}
}

// TestRecordedOSPFAuthenticationIsUnpublished reads both recorded artifacts
// and their enum candidates as the generator does, and checks the OSPF
// authentication vocabulary publishes no validator from them. The captured
// release's candidates are staged under schemas/fields by generation and are
// not in the tree, so a checkout that has not generated checks the floor's
// alone.
func TestRecordedOSPFAuthenticationIsUnpublished(t *testing.T) {
	root := filepath.Join("..", "..")
	releases, err := loadReleaseBehaviors(root, "floor", "current")
	if err != nil {
		t.Fatal(err)
	}
	if len(releases) != 2 {
		t.Fatalf("loaded %d artifacts, want the floor's and the captured release's", len(releases))
	}
	dirs := []string{filepath.Join(root, "schemas", "floor", "fields")}
	if _, err := os.Stat(filepath.Join(root, "schemas", "fields", ".extracted")); err == nil {
		dirs = append(dirs, filepath.Join(root, "schemas", "fields"))
	} else {
		t.Log("schemas/fields is not staged; checking the floor's candidates only")
		releases = releases[:1]
	}
	for i, dir := range dirs {
		candidates, err := loadEnumCandidates(dir)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := candidates["OSPFRouter"]["interfaces.authentication_type"]; !ok {
			t.Fatalf("%s has no OSPFRouter authentication_type candidates", dir)
		}
		releases[i].markUnresolvedConstants(candidates)
	}
	if got, ok := sharedEnumValues(releases, "OSPFRouter", nil)["interfaces[].authentication_type"]; ok {
		t.Errorf("published %v for OSPF authentication_type from the recorded facts", got)
	}
}

func TestCollectionVerdictsSettleTheirConstant(t *testing.T) {
	v := behavior.EnumVocabulary{
		Accepted:   map[string]string{"IP": "IP"},
		Unmeasured: []string{"EXTERNAL_SOURCE", "MAC"},
	}
	broken := applyCollectionVerdicts(v, map[string]string{
		"EXTERNAL_SOURCE": behavior.VerdictCollectionBrokenPrefix + "HTTP 500, not JSON",
	})
	require.Equal(t, []string{"EXTERNAL_SOURCE"}, broken.Refused)
	require.Equal(t, []string{"MAC"}, broken.Unmeasured, "only the constant the verdict names is settled")
	require.NotContains(t, broken.Accepted, "EXTERNAL_SOURCE")

	kept := applyCollectionVerdicts(v, map[string]string{"EXTERNAL_SOURCE": behavior.VerdictCollectionKept})
	require.Equal(t, "EXTERNAL_SOURCE", kept.Accepted["EXTERNAL_SOURCE"])
	require.Equal(t, []string{"MAC"}, kept.Unmeasured)
	require.NotContains(t, v.Accepted, "EXTERNAL_SOURCE", "the recorded vocabulary is not modified")

	other := applyCollectionVerdicts(v, map[string]string{"EXTERNAL_SOURCE": "refused 400 api.err.Something"})
	require.Equal(t, v, other, "a verdict of another kind settles nothing")
}
