package unifi

import (
	"slices"
	"testing"
)

// TestPublishedOwnershipIsPerRelease pins what consumers see.
//
// The published tables are the only record of which fields a mode takes
// over, and a Terraform provider settling the mode at plan time reads them.
// The releases disagree about the data-retention windows: on 10.6.109's
// standalone controller auto owns all three, while 11.0.104, measured inside
// UniFi OS because it has no standalone build, leaves auto only the "others"
// window. A consumer has to get its own controller's answer, so lookups by
// version pick the newest measured release at or below it.
func TestPublishedOwnershipIsPerRelease(t *testing.T) {
	retention := func(r ReleaseOwnership) Preference {
		t.Helper()
		for _, p := range r.Fields["SettingSuperMgmt"] {
			if p.Mode == "data_retention_setting_preference" {
				return p
			}
		}
		t.Fatalf("%s: SettingSuperMgmt.data_retention_setting_preference is not published", r.Release)
		return Preference{}
	}
	others := []string{"data_retention_time_in_hours_for_others"}

	for _, tc := range []struct {
		version, release, measuredOn string
		owns                         int
	}{
		{"10.6.109", "10.6.109", "standalone", 3},
		{"10.6.200", "10.6.109", "standalone", 3}, // newer 10.6 builds get the floor's answer
		{"", "10.6.109", "standalone", 3},         // an unreadable version falls back to the oldest
		{"11.0.104", "11.0.104", "unifi-os", 1},
		{"11.1.58", "11.0.104", "unifi-os", 1},
	} {
		r := PreferencesFor(tc.version)
		if r.Release != tc.release || r.MeasuredOn != tc.measuredOn {
			t.Errorf("PreferencesFor(%q) = %s measured on %s, want %s on %s",
				tc.version, r.Release, r.MeasuredOn, tc.release, tc.measuredOn)
			continue
		}
		if got := retention(r).OwnsOn(false); len(got) != tc.owns {
			t.Errorf("PreferencesFor(%q): data_retention_setting_preference owns %v, want %d field(s)",
				tc.version, got, tc.owns)
		}
	}
	// Each answer names the console it came from, since UniFi OS changes
	// behaviour on its own schedule.
	if r := PreferencesFor("11.0.104"); r.UOSVersion != "6.0.21" {
		t.Errorf("11.0.104 ownership names UniFi OS %q, want 6.0.21", r.UOSVersion)
	}
	if r := PreferencesFor("10.6.109"); r.UOSVersion != "" || r.UOSExcludesUOSVersion != "5.1.42" {
		t.Errorf("10.6.109 ownership names UniFi OS %q, exclusions %q; want none and 5.1.42",
			r.UOSVersion, r.UOSExcludesUOSVersion)
	}
	if got := retention(PreferencesFor("11.0.104")).OwnsOn(false); !slices.Equal(got, others) {
		t.Errorf("11.0.104 owns %v, want only the others window", got)
	}
	// Measured on the forge 2026-11-28, UniFi OS 5.1.42 build 5.1.42-4: the
	// console pins the 5-minute and hourly windows, so inside UniFi OS auto
	// owns only the others window on 10.6.109 too.
	if got := retention(PreferencesFor("10.6.109")).OwnsOn(true); !slices.Equal(got, others) {
		t.Errorf("10.6.109 inside UniFi OS owns %v, want only the others window", got)
	}

	// PreferenceOwnedFields stays the captured release's table.
	for _, p := range PreferenceOwnedFields["SettingSuperMgmt"] {
		if p.Mode == "data_retention_setting_preference" && !slices.Equal(p.Owns, others) {
			t.Errorf("PreferenceOwnedFields carries %v, want the captured release's %v", p.Owns, others)
		}
	}
}

// TestPublishedExclusionsAreSubsetsOfOwns holds the invariant the type's doc
// states. An exclusion naming a field that is not owned describes nothing,
// and would quietly mean the generator or the table has drifted.
func TestPublishedExclusionsAreSubsetsOfOwns(t *testing.T) {
	for _, r := range PreferenceOwnedFieldsByRelease {
		for resource, prefs := range r.Fields {
			for _, p := range prefs {
				for _, wire := range p.UOSExcludes {
					if !slices.Contains(p.Owns, wire) {
						t.Errorf("%s: %s.%s excludes %q on UniFi OS but does not own it anywhere",
							r.Release, resource, p.Mode, wire)
					}
				}
			}
		}
	}
}
