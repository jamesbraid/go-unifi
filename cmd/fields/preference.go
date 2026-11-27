package main

import (
	"bytes"
	"fmt"
	"go/format"
	"maps"
	"slices"
	"sync"

	"github.com/ubiquiti-community/go-unifi/internal/fields"
)

var (
	preferenceTablesOnce sync.Once
	preferenceTablesMap  map[string]map[string]fields.Preference
)

// loadReleasePreferences reads every release's measured ownership. A
// variable so tests can hand the generator tables instead of the artifacts.
var loadReleasePreferences = fields.LoadReleasePreferences

// preferenceTables lazily loads the measured ownership tables: the ownership
// and uos_pins sections of schemas/behavior.json (see fields.LoadPreferences).
func preferenceTables() map[string]map[string]fields.Preference {
	preferenceTablesOnce.Do(func() {
		tables, err := fields.LoadPreferences()
		if err != nil {
			panic(err)
		}
		preferenceTablesMap = tables
	})
	return preferenceTablesMap
}

// generatePreferenceFile renders the measured auto|manual ownership tables
// into a Go map consumers can read at runtime.
//
// The tables are the only record of which fields a controller takes over on
// "auto"; nothing in the schema describes it. Emitting them here means a
// consumer that has to decide the mode -- a Terraform provider settling the
// value at plan time, say -- can read the measured answer instead of keeping
// a hand-copied list that nothing checks.
func generatePreferenceFile(generated map[string]bool) ([]byte, error) {
	tables := preferenceTables()

	body, err := renderPreferenceTables(tables, generated)
	if err != nil {
		return nil, err
	}

	releases, err := loadReleasePreferences()
	if err != nil {
		return nil, err
	}
	var byRelease bytes.Buffer
	for _, r := range releases {
		rendered, err := renderPreferenceTables(r.Tables, generated)
		if err != nil {
			return nil, fmt.Errorf("release %s: %w", r.Release, err)
		}
		fmt.Fprintf(&byRelease, "\t{Release: %q, MeasuredOn: %q, UOSVersion: %q, UOSExcludesUOSVersion: %q, "+
			"Fields: map[string][]Preference{\n%s\t}},\n",
			r.Release, r.MeasuredOn, r.UOSVersion, r.UOSExcludesUOSVersion, rendered)
	}

	src := fmt.Appendf(nil, `
// Generated code. DO NOT EDIT.

package unifi

import (
	"slices"
	"strconv"
	"strings"
)

// Preference is one auto|manual mode field and the fields it governs.
type Preference struct {
	// Container is the dotted wire path to the sub-object holding the mode,
	// empty when the mode sits on the resource itself. An array container
	// holds one mode per element, each governing that element.
	Container string

	// Mode is the mode field's wire name, relative to Container.
	Mode string

	// Owns lists the wire names the controller takes over while Mode is
	// "auto", relative to Container -- a mode governs its own object. An
	// empty list is a measured result, not a gap: that mode was probed and
	// owns nothing.
	//
	// This is the standalone UniFi Network answer. Inside UniFi OS, subtract
	// UOSExcludes -- or call OwnsOn, which does it for you.
	Owns []string

	// UOSExcludes lists entries of Owns that do NOT hold inside UniFi OS,
	// because the console owns the field outright and neither mode reaches
	// it. Always a subset of Owns.
	//
	// The Network version does not separate the two products: UniFi OS
	// bundles the same build and reports it, while pinning some fields the
	// standalone controller leaves to manual mode. A consumer that assumes
	// Owns holds everywhere will describe UniFi OS wrongly, so the
	// difference is published rather than folded away.
	UOSExcludes []string
}

// OwnsOn returns the wire names this mode owns on one product.
//
// uos selects the UniFi OS answer, which is Owns minus the fields the console
// pins. Everything else gets Owns unchanged.
func (p Preference) OwnsOn(uos bool) []string {
	if !uos || len(p.UOSExcludes) == 0 {
		return p.Owns
	}
	out := make([]string, 0, len(p.Owns))
	for _, wire := range p.Owns {
		if !slices.Contains(p.UOSExcludes, wire) {
			out = append(out, wire)
		}
	}
	return out
}

// PreferenceOwnedFields records what each auto|manual mode field owns.
//
// A UniFi resource can carry a mode field -- setting_preference and its
// siblings -- that decides whether a block of its own fields is the caller's
// to set or the controller's. While the mode is "auto" the controller stores
// its own values over whatever the payload asked for, answers rc: ok, and
// reports nothing, so a caller learns from the next read or not at all.
//
// The key is the resource's schema name; settings keep their "Setting"
// prefix, so the site NTP document is "SettingNtp".
//
// Measured against a live controller by TestIntegrationPreferenceOwnership
// and recorded in schemas/behavior.json, which also stamps the builds the
// two harnesses were measured on.
var PreferenceOwnedFields = map[string][]Preference{
%s}

// ReleaseOwnership is one UniFi Network release's measured ownership.
type ReleaseOwnership struct {
	// Release is the controller build the tables were measured against.
	Release string

	// MeasuredOn is the product the measurement ran on: "standalone" for
	// the UniFi Network application, whose UOSExcludes say what changes
	// inside a console, or "unifi-os" for a release with no standalone
	// build, measured inside a console and carrying that answer in Owns.
	MeasuredOn string

	// UOSVersion is the UniFi OS release Owns was measured inside when
	// MeasuredOn is "unifi-os", and UOSExcludesUOSVersion the release the
	// exclusions were measured on. The console changes behaviour on its own
	// schedule, so a lookup keyed on the Network version alone cannot say
	// which product moved; these say which console the answer came from.
	UOSVersion            string
	UOSExcludesUOSVersion string

	// Fields is keyed as PreferenceOwnedFields is.
	Fields map[string][]Preference
}

// PreferenceOwnedFieldsByRelease is the measured ownership of every release
// the SDK serves, oldest first. The releases disagree: a console pins fields
// the standalone controller leaves to manual mode, and from Network 11 there
// is no standalone build to measure. Use PreferencesFor to pick by the
// controller's reported version.
var PreferenceOwnedFieldsByRelease = []ReleaseOwnership{
%s}

// PreferencesFor returns the ownership measured on the newest release at or
// below version, or on the oldest release when version is older than all of
// them or cannot be read. Pass ApiClient.Version().
func PreferencesFor(version string) ReleaseOwnership {
	if len(PreferenceOwnedFieldsByRelease) == 0 {
		return ReleaseOwnership{}
	}
	pick := PreferenceOwnedFieldsByRelease[0]
	for _, r := range PreferenceOwnedFieldsByRelease {
		if compareReleases(r.Release, version) <= 0 {
			pick = r
		}
	}
	return pick
}

// compareReleases orders dotted numeric versions ("10.6.109" < "11.0.104").
// A part that is not a number compares as zero, so an unreadable version
// sorts before every release and PreferencesFor falls back to the oldest.
func compareReleases(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) || i < len(bs); i++ {
		var x, y int
		if i < len(as) {
			x, _ = strconv.Atoi(as[i])
		}
		if i < len(bs) {
			y, _ = strconv.Atoi(bs[i])
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}
`, body, byRelease.String())

	formatted, err := format.Source(src)
	if err != nil {
		return nil, fmt.Errorf("unable to format the generated preference file: %w", err)
	}
	return formatted, nil
}

// renderPreferenceTables renders one release's ownership tables as the body of
// a map[string][]Preference literal.
func renderPreferenceTables(tables map[string]map[string]fields.Preference, generated map[string]bool) (string, error) {
	var body bytes.Buffer
	for _, resource := range slices.Sorted(maps.Keys(tables)) {
		prefs := tables[resource]
		if len(prefs) == 0 {
			continue
		}
		if !generated[resource] {
			return "", fmt.Errorf(
				"ownership is recorded for %s, which this run did not generate; the resource left the "+
					"schema, so re-measure schemas/behavior.json (or drop the overrides/fields.toml entry) "+
					"or restore the resource", resource)
		}

		fmt.Fprintf(&body, "\t%q: {\n", resource)
		for _, key := range slices.Sorted(maps.Keys(prefs)) {
			container, mode := splitPreferenceKey(key)
			body.WriteString("\t\t{")
			if container != "" {
				fmt.Fprintf(&body, "Container: %q, ", container)
			}
			fmt.Fprintf(&body, "Mode: %q, Owns: []string{", mode)

			owns := prefs[key].Owns
			excludes := prefs[key].UOSExcludes
			if len(owns) == 0 {
				// A measured empty set is a result: this mode carries the
				// enum and acts on nothing. Rendered explicitly so it reads
				// as measured rather than missing.
				body.WriteString("}},\n")
				continue
			}
			body.WriteString("\n")
			for _, wire := range slices.Sorted(slices.Values(owns)) {
				fmt.Fprintf(&body, "\t\t\t%q,\n", wire)
			}
			body.WriteString("\t\t}")
			// Carried through rather than folded into Owns: a consumer
			// deciding what to send has to know which product it is talking
			// to, and publishing only the standalone answer would have it
			// describe UniFi OS wrongly with no way to tell.
			if len(excludes) > 0 {
				body.WriteString(", UOSExcludes: []string{\n")
				for _, wire := range slices.Sorted(slices.Values(excludes)) {
					fmt.Fprintf(&body, "\t\t\t%q,\n", wire)
				}
				body.WriteString("\t\t}")
			}
			body.WriteString("},\n")
		}
		body.WriteString("\t},\n")
	}

	return body.String(), nil
}
