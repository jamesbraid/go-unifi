package fields

import (
	"slices"
	"testing"
)

// TestOwnsOnSubtractsUOSExclusions pins the two answers one entry carries.
//
// The standalone set is the entry as written. The UniFi OS set is that minus
// the fields the console pins, and it has to be a real subtraction rather
// than a different list: the standalone measurement stays true, and keeping
// one source for both is what stops the two drifting apart.
func TestOwnsOnSubtractsUOSExclusions(t *testing.T) {
	p := Preference{
		Owns: []string{
			"data_retention_time_in_hours_for_5minutes_scale",
			"data_retention_time_in_hours_for_hourly_scale",
			"data_retention_time_in_hours_for_others",
		},
		UOSExcludes: []string{
			"data_retention_time_in_hours_for_5minutes_scale",
			"data_retention_time_in_hours_for_hourly_scale",
		},
	}

	standalone := p.OwnsOn(false)
	if len(standalone) != 3 {
		t.Errorf("standalone should see the entry unchanged, got %v", standalone)
	}

	uos := p.OwnsOn(true)
	want := []string{"data_retention_time_in_hours_for_others"}
	if !slices.Equal(uos, want) {
		t.Errorf("UOS set = %v, want %v", uos, want)
	}

	// Subtracting must not disturb the recorded list: the standalone
	// measurement is the thing being preserved.
	if len(p.Owns) != 3 {
		t.Errorf("OwnsOn mutated the entry: %v", p.Owns)
	}
}

// TestRetentionOwnershipIsRecordedPerRelease reads the real records, so no
// release's measurement can be deleted, or merged into another's, without a
// failure. The three data-retention windows are where the releases
// disagree, measured rather than assumed:
//
//   - 10.6.109 (the floor), standalone: auto owns all three windows.
//   - 11.0.104, which has no standalone build, inside UniFi OS: auto owns
//     only the "others" window; the console sets the other two itself.
//
// Collapsing the two would hand one release's answer to the other's users.
func TestRetentionOwnershipIsRecordedPerRelease(t *testing.T) {
	releases, err := LoadReleasePreferences()
	if err != nil {
		t.Fatalf("load the recorded ownership: %v", err)
	}
	if len(releases) != 2 {
		t.Fatalf("want the floor's and the captured release's ownership, got %d release(s)", len(releases))
	}
	all := []string{
		"data_retention_time_in_hours_for_5minutes_scale",
		"data_retention_time_in_hours_for_hourly_scale",
		"data_retention_time_in_hours_for_others",
	}
	for _, tc := range []struct {
		release, measuredOn string
		owns                []string
	}{
		{"10.6.109", "standalone", all},
		{"11.0.104", "unifi-os", []string{"data_retention_time_in_hours_for_others"}},
	} {
		var r *ReleasePreferences
		for i := range releases {
			if releases[i].Release == tc.release {
				r = &releases[i]
			}
		}
		if r == nil {
			t.Errorf("no ownership recorded for %s", tc.release)
			continue
		}
		if r.MeasuredOn != tc.measuredOn {
			t.Errorf("%s ownership measured on %q, want %q", tc.release, r.MeasuredOn, tc.measuredOn)
		}
		entry, ok := r.Tables["SettingSuperMgmt"]["data_retention_setting_preference"]
		if !ok {
			t.Errorf("%s: SettingSuperMgmt.data_retention_setting_preference is gone from the table", tc.release)
			continue
		}
		got := slices.Sorted(slices.Values(entry.Owns))
		if !slices.Equal(got, tc.owns) {
			t.Errorf("%s: data_retention_setting_preference owns %v, want %v", tc.release, got, tc.owns)
		}
	}
}
