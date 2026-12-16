//go:build integration

package unifi

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ubiquiti-community/go-unifi/internal/controllertest"
)

// TestIntegrationEmptyNameOnCreate measures what a create does with name
// omitted and with name "" on the types whose name the generated structs
// always send. Network 11 requires name on create, and one json tag serves
// every release, so a 10.6 caller that leaves Name empty now sends "" where
// it used to send nothing. This records whether the floor treats the two
// alike.
//
// It does not: measured on 10.6.109 an omitted name is stored and "" is
// refused on six of the eight shapes, and on 11.1.61 both fail except
// where "" is stored. portconf is the exception on 11.1.61: an omitted
// name is stored as "Unnamed Port Profile". That is why these names keep
// omitempty; see
// sharedWriteContracts in cmd/fields.
//
// The verdicts are "stored" (created, with the name read back alongside),
// "rejected <code>", or "no-id" (acknowledged and not stored).
func TestIntegrationEmptyNameOnCreate(t *testing.T) {
	ctx, c, s := controllertest.MutatingHarness(t, 20*time.Minute)
	running := runningControllerVersion(ctx, t, s, c.Site)

	const (
		stored  = "stored"
		refused = "rejected HTTP 400 api.err.InvalidValue"
		missing = "rejected HTTP 500"
	)
	// want[release] is the omitted verdict, then the empty one, as a prefix.
	type verdicts struct{ omitted, empty string }
	refusesEmpty := map[string]verdicts{FloorVersion: {stored, refused}, UnifiVersion: {missing, refused}}
	storesEmpty := map[string]verdicts{FloorVersion: {stored, stored}, UnifiVersion: {missing, stored}}
	elementName := map[string]verdicts{FloorVersion: {stored, refused}, UnifiVersion: {stored, refused}}
	portconfDefault := map[string]verdicts{
		FloorVersion: {stored, stored}, UnifiVersion: {`stored, name "Unnamed Port Profile"`, stored},
	}

	cases := []struct {
		collection string
		seed       func(name string) map[string]any
		// nested places name inside a list element instead of on the
		// resource, for the element types that share the leaf name.
		nested string
		want   map[string]verdicts
	}{
		{collection: "account", want: refusesEmpty, seed: func(n string) map[string]any {
			return map[string]any{
				"name": n, "x_password": "probe-secret",
				"tunnel_config_type": "vpn", "tunnel_medium_type": 6, "tunnel_type": 13, "vlan": 100,
			}
		}},
		{collection: "dhcpoption", want: refusesEmpty, seed: func(n string) map[string]any {
			return map[string]any{"type": "text", "code": 60, "name": n, "signed": true, "width": 16}
		}},
		{collection: "hotspot2conf", want: refusesEmpty, seed: hotspot2ConfSeed},
		{collection: "hotspot2conf", nested: "cellular_network_list", want: elementName, seed: func(n string) map[string]any {
			doc := hotspot2ConfSeed("h2-cellular")
			doc["cellular_network_list"] = []any{map[string]any{"mcc": 310, "mnc": 410, "name": n}}
			return doc
		}},
		{collection: "hotspotop", want: refusesEmpty, seed: func(n string) map[string]any {
			return map[string]any{"name": n, "note": "empty-name probe", "x_password": "probe-secret-1"}
		}},
		{collection: "hotspotpackage", want: storesEmpty, seed: func(n string) map[string]any {
			return map[string]any{
				"name": n, "charged_as": "hour", "currency": "USD",
				"trial_duration_minutes": 60, "trial_reset": 24,
			}
		}},
		{collection: "portconf", want: portconfDefault, seed: func(n string) map[string]any {
			return map[string]any{"name": n, "forward": "all", "op_mode": "switch"}
		}},
		{collection: "radiusprofile", want: refusesEmpty, seed: func(n string) map[string]any {
			return map[string]any{
				"name": n,
				"auth_servers": []any{
					map[string]any{"ip": "192.0.2.10", "x_secret": "probe-secret-1", "port": 1812},
				},
			}
		}},
	}

	for i, tc := range cases {
		label := tc.collection
		if tc.nested != "" {
			label += "." + tc.nested
		}
		path := "/api/s/" + c.Site + "/rest/" + tc.collection

		create := func(doc map[string]any) string {
			body, status, err := s.PostJSON(ctx, path, doc)
			if status == 0 {
				t.Fatalf("transport to %s: %v", path, err)
			}
			created := firstData(t, body)
			id := objectID(created)
			switch {
			case status/100 != 2:
				return fmt.Sprintf("rejected HTTP %d %s", status, v1ErrCode(body))
			case id == "":
				return fmt.Sprintf("no-id HTTP %d", status)
			}
			defer s.DeleteJSON(ctx, path+"/"+id) //nolint:errcheck
			got, _, _ := s.GetJSON(ctx, path+"/"+id)
			stored := firstData(t, got)
			if tc.nested != "" {
				list, _ := stored[tc.nested].([]any)
				if len(list) == 0 {
					return "stored, element dropped"
				}
				stored, _ = list[0].(map[string]any)
			}
			name, present := stored["name"]
			if !present {
				return "stored, no name"
			}
			return fmt.Sprintf("stored, name %q", name)
		}

		named := create(tc.seed(fmt.Sprintf("empty-name-%d", i)))
		omitted := tc.seed("")
		if tc.nested != "" {
			delete(omitted[tc.nested].([]any)[0].(map[string]any), "name")
		} else {
			delete(omitted, "name")
		}
		without := create(omitted)
		empty := create(tc.seed(""))

		t.Logf("%-36s named: %-28s omitted: %-32s empty: %s", label, named, without, empty)

		if !strings.HasPrefix(named, stored) {
			t.Errorf("%s: the known-good create was not stored (%s); the seed needs fixing", label, named)
			continue
		}
		want, ok := tc.want[running]
		if !ok {
			t.Fatalf("no measured answer for UniFi Network %s", running)
		}
		if !strings.HasPrefix(without, want.omitted) || !strings.HasPrefix(empty, want.empty) {
			t.Errorf("%s on %s: omitted %q, empty %q; measured %q and %q",
				label, running, without, empty, want.omitted, want.empty)
		}
	}
}

func hotspot2ConfSeed(name string) map[string]any {
	return map[string]any{
		"name": name, "hessid": "02:00:00:aa:bb:01", "domain_name_list": []any{"example.com"},
		"network_auth_type": 2, "network_type": 2, "venue_group": 3, "venue_type": 5,
		"network_access_internet": true, "osu_ssid": "probe-osu",
	}
}
