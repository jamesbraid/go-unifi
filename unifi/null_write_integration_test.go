//go:build integration

// unifi/null_write_integration_test.go
package unifi

import (
	"context"
	"testing"
	"time"

	"github.com/ubiquiti-community/go-unifi/internal/controllertest"
)

// nullWriteCase is one field the client serializes unconditionally whose zero
// value marshals as null, and what the controller does with that null.
type nullWriteCase struct {
	field string // "Struct.wire_name", as cmd/apidiff names a wire-floor field
	wire  string

	// prepare returns the endpoint of an object to write and the object as
	// the controller stores it. An empty path means this resource cannot be
	// exercised on a bare harness, which is reported rather than skipped
	// silently.
	prepare func(ctx context.Context, t *testing.T, s *controllertest.Session, site string) (string, map[string]any)

	// want is the measured outcome: "accepted" or "rejected". Empty means
	// unmeasured, and the test reports it rather than passing quietly.
	want string
}

// TestIntegrationNullWrites measures what the controller does with a null in
// each field the client sends unconditionally.
//
// WLAN.schedule_with_duration was one of these. The client sent null whenever
// the caller had not set a schedule, the controller answered
// api.err.InvalidPayload, and every read-modify-write of a WLAN failed. The
// remaining fields of that shape had never been measured, so this establishes
// whether any of them does the same thing.
//
// Device.port_overrides is not here: it needs an adopted device, so it lives
// with the rest of the device work in
// TestIntegrationDevicePortOverridePreference.
func TestIntegrationNullWrites(t *testing.T) {
	ctx, c, s := controllertest.MutatingHarness(t, 20*time.Minute)

	// A 10.6 site has no zones until it is migrated to the zone-based
	// firewall, and without them the zone and policy cases had nothing to
	// write and skipped as unmeasured. 11.0.104 sites are zone-based from
	// creation, and the helper accepts that.
	zones := migrateToZoneBasedFirewall(ctx, t, s, c.Site)

	for _, tc := range nullWriteCases(zones) {
		t.Run(tc.field, func(t *testing.T) {
			path, stored := tc.prepare(ctx, t, s, c.Site)
			if path == "" {
				t.Skipf("%s cannot be exercised on this harness; the null behaviour of %s is unmeasured",
					tc.field, tc.wire)
			}

			// Control: the controller must accept its own object, or the
			// comparison below measures something else.
			if body, status, err := s.PutJSON(ctx, path, clone(stored)); err != nil || (status != 200 && status != 201) {
				t.Fatalf("control write rejected (HTTP %d): %v %v", status, errCode(body), err)
			}

			withNull := clone(stored)
			withNull[tc.wire] = nil

			// Pinned as accepted or rejected rather than by message: these
			// come back as Spring validation prose with obfuscated class
			// names, not an api.err.* code, and that text is not a stable
			// thing to assert on.
			got := "accepted"
			body, status, err := s.PutJSON(ctx, path, withNull)
			if err != nil || (status != 200 && status != 201) {
				got = "rejected"
				t.Logf("rejected (HTTP %d): %v %v", status, body, err)
			}

			if tc.want == "" {
				t.Errorf("UNPINNED %s: null -> %s. Record it in nullWriteCases.", tc.field, got)
				return
			}
			if got != tc.want {
				t.Errorf("%s: null -> %q, want %q", tc.field, got, tc.want)
			}
		})
	}
}

func nullWriteCases(zones map[string]string) []nullWriteCase {
	return []nullWriteCase{
		{
			// A group of our own, not the site default: writing the default
			// back verbatim is rejected outright, because the controller
			// requires attr_hidden_id to be absent and attr_no_delete to be
			// false, and the default carries both.
			field: "APGroup.device_macs", wire: "device_macs", want: "rejected",
			prepare: func(ctx context.Context, t *testing.T, s *controllertest.Session, site string) (string, map[string]any) {
				base := "/v2/api/site/" + site + "/apgroups"
				body, status, err := s.PostJSON(ctx, base, map[string]any{
					"name": "null-write", "device_macs": []string{},
				})
				if err != nil || (status != 200 && status != 201) {
					t.Logf("cannot create an AP group (HTTP %d): %v", status, errCode(body))
					return "", nil
				}
				stored := firstData(t, body)
				id := objectID(stored)
				if id == "" {
					return "", nil
				}
				t.Cleanup(func() {
					s.DeleteJSON(context.WithoutCancel(ctx), base+"/"+id) //nolint:errcheck
				})
				return base + "/" + id, stored
			},
		},
		{
			// Measured on 11.0.104: null is rejected, which is why the SDK
			// sends [] for an unset list.
			field: "FirewallZone.network_ids", wire: "network_ids", want: "rejected",
			// The zone write DTO refuses the server-assigned keys a read
			// carries ("Unrecognized field attr_no_edit"), so the control
			// write sends the stored zone without them, as the SDK does.
			prepare: withoutStoredKeys(existingV2Object("firewall/zone"), FirewallZone{}.readOnlyWire()),
		},
		{
			// A migrated site with no gateway converts no rules, so the
			// collection starts empty and the probe seeds its own policy.
			// Measured on every lane (forge run 2722): null is rejected
			// ("Cannot invoke Iterable.iterator() because <parameter1> is
			// null"), which is why the SDK always sends the list.
			field: "FirewallPolicy.connection_states", wire: "connection_states", want: "rejected",
			prepare: func(ctx context.Context, t *testing.T, s *controllertest.Session, site string) (string, map[string]any) {
				base := "/v2/api/site/" + site + "/firewall-policies"
				// Internal to external may not create its own respond rule
				// (api.err.FirewallPolicyCreateRespondTrafficPolicyNotAllowed).
				doc := firewallPolicyProbeBase("null-write", 25000, zones["internal"], zones["external"])
				doc["create_allow_respond"] = false
				body, status, err := s.PostJSON(ctx, base, doc)
				if err != nil || (status != 200 && status != 201) {
					t.Fatalf("cannot create a firewall policy on a migrated site (HTTP %d): %v", status, errCode(body))
				}
				stored := firstData(t, body)
				id := objectID(stored)
				if id == "" {
					t.Fatalf("firewall policy create answered no id: %v", body)
				}
				t.Cleanup(func() {
					s.DeleteJSON(context.WithoutCancel(ctx), base+"/"+id) //nolint:errcheck
				})
				return base + "/" + id, stored
			},
		},
		{
			// The singular path, which is the one that serves every verb but
			// the list. type is an enum of USERS|CLIENTS, not an address
			// family -- the controller names the accepted values when a
			// wrong one is sent, which is how this was found.
			field: "NetworkMembersGroup.members", wire: "members", want: "rejected",
			prepare: func(ctx context.Context, t *testing.T, s *controllertest.Session, site string) (string, map[string]any) {
				base := "/v2/api/site/" + site + "/network-members-group"
				body, status, err := s.PostJSON(ctx, base, map[string]any{
					"name": "null-write", "type": "CLIENTS", "members": []string{},
				})
				if err != nil || (status != 200 && status != 201) {
					t.Logf("cannot create a network members group (HTTP %d): %v", status, errCode(body))
					return "", nil
				}
				stored := firstData(t, body)
				id := objectID(stored)
				if id == "" {
					return "", nil
				}
				t.Cleanup(func() {
					s.DeleteJSON(context.WithoutCancel(ctx), base+"/"+id) //nolint:errcheck
				})
				return base + "/" + id, stored
			},
		},
	}
}

// existingV2Object writes against whatever the controller already has in a v2
// collection, since these resources are gateway-gated and cannot be created
// on a bare harness.
func existingV2Object(collection string) func(context.Context, *testing.T, *controllertest.Session, string) (string, map[string]any) {
	return func(ctx context.Context, t *testing.T, s *controllertest.Session, site string) (string, map[string]any) {
		base := "/v2/api/site/" + site + "/" + collection
		body, status, err := s.GetJSON(ctx, base)
		if err != nil || status != 200 {
			t.Logf("cannot list %s (HTTP %d): %v", collection, status, err)
			return "", nil
		}
		items, ok := body.([]any)
		if !ok || len(items) == 0 {
			t.Logf("%s is empty on this harness", collection)
			return "", nil
		}
		stored, _ := items[0].(map[string]any)
		id := objectID(stored)
		if id == "" {
			return "", nil
		}
		return base + "/" + id, stored
	}
}

func objectID(m map[string]any) string {
	if id, ok := m["_id"].(string); ok && id != "" {
		return id
	}
	id, _ := m["id"].(string)
	return id
}

func clone(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// withoutStoredKeys drops keys from the object prepare returns, for a
// resource whose write refuses fields its read reports.
func withoutStoredKeys(
	prepare func(context.Context, *testing.T, *controllertest.Session, string) (string, map[string]any),
	keys []string,
) func(context.Context, *testing.T, *controllertest.Session, string) (string, map[string]any) {
	return func(ctx context.Context, t *testing.T, s *controllertest.Session, site string) (string, map[string]any) {
		path, stored := prepare(ctx, t, s, site)
		for _, k := range keys {
			delete(stored, k)
		}
		return path, stored
	}
}
