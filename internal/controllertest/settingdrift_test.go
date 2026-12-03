package controllertest

import (
	"encoding/json"
	"fmt"
	"sort"
	"testing"
)

// lazySettingDefaults are the settings documents a controller adds to a new
// site some time after creating it, with nothing written to the site, and
// the values they arrive with. Measured on the seeded 11.0.104 console:
// ssl_inspection appeared on site B partway through this test in forge runs
// 2697 and 2924, later than the settle window above. Only a document listed
// here, carrying exactly these values, may appear; any other added, changed
// or removed document fails, so a new lazy default gets measured and added
// here rather than passing unseen.
var lazySettingDefaults = map[string]map[string]any{
	"ssl_inspection": {"identity_certificate_all_users": true, "state": "off"},
}

// settingDrift compares two get/setting replies document by document and
// describes every difference lazySettingDefaults does not allow.
func settingDrift(before, after string) []string {
	byKey := func(raw string) map[string]map[string]any {
		var body struct {
			Data []map[string]any `json:"data"`
		}
		_ = json.Unmarshal([]byte(raw), &body)
		out := map[string]map[string]any{}
		for _, d := range body.Data {
			key, _ := d["key"].(string)
			out[key] = d
		}
		return out
	}
	b, a := byKey(before), byKey(after)
	var diffs []string
	for key, doc := range a {
		old, existed := b[key]
		switch {
		case !existed:
			if !isLazyDefault(key, doc) {
				diffs = append(diffs, fmt.Sprintf("added %s %v", key, doc))
			}
		case fmt.Sprint(old) != fmt.Sprint(doc):
			diffs = append(diffs, fmt.Sprintf("changed %s: %v -> %v", key, old, doc))
		}
	}
	for key := range b {
		if _, ok := a[key]; !ok {
			diffs = append(diffs, "removed "+key)
		}
	}
	sort.Strings(diffs)
	return diffs
}

// isLazyDefault reports whether an added settings document is a measured
// lazy default with exactly its measured values. The site's own _id,
// site_id and key are not values.
func isLazyDefault(key string, doc map[string]any) bool {
	want, ok := lazySettingDefaults[key]
	if !ok {
		return false
	}
	got := map[string]any{}
	for k, v := range doc {
		if k != "_id" && k != "site_id" && k != "key" {
			got[k] = v
		}
	}
	return fmt.Sprint(got) == fmt.Sprint(want)
}

// TestSettingDriftAllowsOnlyTheMeasuredLazyDefault pins what the isolation
// check forgives: the measured lazy default with its measured values, and
// nothing else.
func TestSettingDriftAllowsOnlyTheMeasuredLazyDefault(t *testing.T) {
	doc := func(docs ...string) string { return `{"data":[` + join(docs) + `]}` }
	ntp := `{"key":"ntp","ntp_server_1":"pool"}`
	cases := []struct {
		name          string
		before, after string
		want          int
	}{
		{"unchanged", doc(ntp), doc(ntp), 0},
		{"measured lazy default", doc(ntp), doc(ntp, `{"_id":"x","site_id":"s","key":"ssl_inspection","identity_certificate_all_users":true,"state":"off"}`), 0},
		{"lazy default with other values", doc(ntp), doc(ntp, `{"key":"ssl_inspection","identity_certificate_all_users":true,"state":"on"}`), 1},
		{"unknown added document", doc(ntp), doc(ntp, `{"key":"something_new","enabled":true}`), 1},
		{"changed document", doc(ntp), doc(`{"key":"ntp","ntp_server_1":"192.0.2.1"}`), 1},
		{"removed document", doc(ntp), doc(), 1},
	}
	for _, tc := range cases {
		if got := settingDrift(tc.before, tc.after); len(got) != tc.want {
			t.Errorf("%s: %d difference(s) %v, want %d", tc.name, len(got), got, tc.want)
		}
	}
}

func join(docs []string) string {
	out := ""
	for i, d := range docs {
		if i > 0 {
			out += ","
		}
		out += d
	}
	return out
}
