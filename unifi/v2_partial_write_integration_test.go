//go:build integration

package unifi

import (
	"context"
	"testing"
	"time"

	"github.com/ubiquiti-community/go-unifi/internal/controllertest"
)

// TestIntegrationV2PartialWriteReplaces pins the v2 endpoints as replacing
// the stored object with a PUT body rather than merging into it, and proves
// that the v2 Update*Fields methods cope by writing the stored object back.
//
// Measured on 10.6.101 against firewall-policies and static-dns, two shapes
// each: a body of _id plus one field answers HTTP 400 with the controller's
// bean validation naming every required field the body lacks, and the stored
// object sent back minus one key stores that key cleared (a policy's
// description disappears, a record's ttl goes from 300 to 0). The v1 REST
// collections merge instead; see TestIntegrationPartialWriteMerges.
//
// This is what makes an unmodelled key dangerous on a v2 write: a newer
// controller's extra policy fields are lost by any write that does not start
// from the stored object.
func TestIntegrationV2PartialWriteReplaces(t *testing.T) {
	ctx, c, s := controllertest.MutatingHarness(t, 15*time.Minute)
	client := harnessClient(ctx, t, c)

	find := func(path, attr, want string) map[string]any {
		t.Helper()
		body, status, err := s.GetJSON(ctx, path)
		if err != nil || status != 200 {
			t.Fatalf("list %s failed (HTTP %d): %v", path, status, err)
		}
		items, _ := body.([]any)
		for _, it := range items {
			if m, _ := it.(map[string]any); m[attr] == want {
				return m
			}
		}
		return nil
	}

	t.Run("firewall-policies", func(t *testing.T) {
		zones := migrateWithClient(ctx, t, client, c.Site)
		path := "/v2/api/site/" + c.Site + "/firewall-policies"
		doc := firewallPolicyProbeBase("v2-replace", 29500, zones["internal"], zones["external"])
		doc["create_allow_respond"] = false
		doc["description"] = "seeded"
		if body, status, err := s.PostJSON(ctx, path, doc); err != nil || (status != 200 && status != 201) {
			t.Fatalf("seed rejected (HTTP %d): %v %v", status, body, err)
		}
		stored := find(path, "name", "v2-replace")
		if stored == nil {
			t.Fatal("seeded policy absent on reread")
		}
		id := objectID(stored)
		defer s.DeleteJSON(ctx, path+"/"+id) //nolint:errcheck

		if _, status, _ := s.PutJSON(ctx, path+"/"+id, map[string]any{"_id": id, "name": "v2-replace"}); status == 200 {
			t.Errorf("a partial policy PUT was accepted; it was measured as HTTP 400. " +
				"If it now merges, bareMasked could send the mask alone.")
		}
		trimmed := clone(stored)
		delete(trimmed, "description")
		if _, status, err := s.PutJSON(ctx, path+"/"+id, trimmed); err != nil || status != 200 {
			t.Fatalf("full-minus-one PUT rejected (HTTP %d): %v", status, err)
		}
		if after := find(path, "name", "v2-replace"); after["description"] == "seeded" {
			t.Errorf("description survived a PUT that omitted it; the endpoint merges now")
		}

		// Restore the description, then change one field through the client.
		if _, status, err := s.PutJSON(ctx, path+"/"+id, stored); err != nil || status != 200 {
			t.Fatalf("restore rejected (HTTP %d): %v", status, err)
		}
		if _, err := client.UpdateFirewallPolicyFields(ctx, c.Site, &FirewallPolicy{ID: id, Enabled: false}, "enabled"); err != nil {
			t.Fatalf("UpdateFirewallPolicyFields: %v", err)
		}
		after := find(path, "name", "v2-replace")
		if after["enabled"] != false {
			t.Errorf("the named field did not land: enabled = %v", after["enabled"])
		}
		for _, wire := range []string{"description", "action", "index", "logging", "source", "destination", "schedule"} {
			if !jsonEqual(after[wire], stored[wire]) {
				t.Errorf("%s changed under a masked write that did not name it: was %v, now %v", wire, stored[wire], after[wire])
			}
		}
	})

	t.Run("static-dns", func(t *testing.T) {
		path := "/v2/api/site/" + c.Site + "/static-dns"
		if body, status, err := s.PostJSON(ctx, path, map[string]any{
			"key": "v2-replace.example", "record_type": "A", "value": "10.1.2.3", "enabled": true, "ttl": 300,
		}); err != nil || status != 200 {
			t.Fatalf("seed rejected (HTTP %d): %v %v", status, body, err)
		}
		stored := find(path, "key", "v2-replace.example")
		if stored == nil {
			t.Fatal("seeded record absent on reread")
		}
		id := objectID(stored)
		defer s.DeleteJSON(ctx, path+"/"+id) //nolint:errcheck

		if _, status, _ := s.PutJSON(ctx, path+"/"+id, map[string]any{"_id": id, "value": "10.1.2.4"}); status == 200 {
			t.Errorf("a partial static-dns PUT was accepted; it was measured as HTTP 400")
		}
		trimmed := clone(stored)
		delete(trimmed, "ttl")
		if _, status, err := s.PutJSON(ctx, path+"/"+id, trimmed); err != nil || status != 200 {
			t.Fatalf("full-minus-one PUT rejected (HTTP %d): %v", status, err)
		}
		if after := find(path, "key", "v2-replace.example"); jsonEqual(after["ttl"], stored["ttl"]) {
			t.Errorf("ttl survived a PUT that omitted it; the endpoint merges now")
		}

		if _, status, err := s.PutJSON(ctx, path+"/"+id, stored); err != nil || status != 200 {
			t.Fatalf("restore rejected (HTTP %d): %v", status, err)
		}
		if _, err := client.UpdateDNSRecordFields(ctx, c.Site, &DNSRecord{ID: id, Value: "10.1.2.4"}, "value"); err != nil {
			t.Fatalf("UpdateDNSRecordFields: %v", err)
		}
		after := find(path, "key", "v2-replace.example")
		if after["value"] != "10.1.2.4" {
			t.Errorf("the named field did not land: value = %v", after["value"])
		}
		for _, wire := range []string{"key", "record_type", "enabled", "ttl"} {
			if !jsonEqual(after[wire], stored[wire]) {
				t.Errorf("%s changed under a masked write that did not name it: was %v, now %v", wire, stored[wire], after[wire])
			}
		}
	})
}

// migrateWithClient is migrateToZoneBasedFirewall through
// ApiClient.MigrateZoneBasedFirewall, so every lane also proves that method:
// 10.6 migrates, and 11.0.104, which answers the migrate route with 404,
// takes the already-migrated path. Only a probe that already holds a client
// uses it. The others keep the raw session, because building a client for
// them would log in again, and UniFi OS rate-limits logins.
func migrateWithClient(ctx context.Context, t *testing.T, client *ApiClient, site string) map[string]string {
	t.Helper()

	zones, err := client.MigrateZoneBasedFirewall(ctx, site)
	if err != nil {
		t.Fatalf("zone-based firewall migration: %v", err)
	}
	byKey := map[string]string{}
	for _, z := range zones {
		if z.ZoneKey != "" && z.ID != "" {
			byKey[z.ZoneKey] = z.ID
		}
	}
	var missing []string
	for _, k := range []string{"internal", "external", "gateway", "vpn", "hotspot", "dmz"} {
		if _, ok := byKey[k]; !ok {
			missing = append(missing, k)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("zone-based firewall migration: the site has no %v zone(s); the migration no longer "+
			"creates all the defaults. Collection: %+v", missing, zones)
	}
	return byKey
}
