//go:build integration

package controllertest

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"strings"
	"testing"
	"time"
)

// TestIntegrationSharedSitesAreIsolated is what shared mode rests on: a probe
// writes through one site and every other site reads exactly as before. It
// writes each kind of site-scoped state the suite's probes write -- site
// settings, a network, a firewall zone and policy, a DNS record -- on site A,
// and compares site B's documents before and after, byte for byte.
//
// BGP is not here. Its write needs an adopted gateway, and adoption is
// controller-wide, so the BGP probes run on a private controller anyway.
func TestIntegrationSharedSitesAreIsolated(t *testing.T) {
	// Measured on the UniFi OS harness, which reaches Network directly with
	// a classic session: a site created by add-site refuses the session
	// with 401 for a full minute, before and after logging in again. Seen
	// on 5.1.42 in two CI runs and again on 6.0.24 (2026-12-16). Shared
	// mode cannot run there, and the suite does not use it there.
	if strings.EqualFold(os.Getenv("UNIFI_TEST_HARNESS"), "uos") {
		t.Skip("UniFi OS in network-direct mode never grants a site created after login to the session, even after logging in again")
	}
	t.Setenv(sharedEnv, "1")
	c, s := sharedController(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	a := freshSite(ctx, t, s)
	b := freshSite(ctx, t, s)

	reads := []string{
		"/api/s/%s/get/setting",
		"/api/s/%s/rest/networkconf",
		"/v2/api/site/%s/firewall/zone",
		"/v2/api/site/%s/firewall-policies",
		"/v2/api/site/%s/static-dns",
	}
	snapshot := func(site string) map[string]string {
		t.Helper()
		out := map[string]string{}
		for _, r := range reads {
			path := fmt.Sprintf(r, site)
			body, status, err := s.GetJSON(ctx, path)
			if err != nil || status != 200 {
				t.Fatalf("read %s: HTTP %d: %v", path, status, err)
			}
			raw, _ := json.Marshal(body)
			out[r] = string(raw)
		}
		return out
	}
	// A new site's settings are not all there at once: on 11.0.104 the
	// ssl_inspection document appeared on site B partway through the test,
	// with nothing written to B, and read as a leak. Snapshot each site only
	// once two reads five seconds apart agree.
	settled := func(site string) map[string]string {
		t.Helper()
		prev := snapshot(site)
		for i := 0; i < 12; i++ {
			time.Sleep(5 * time.Second)
			next := snapshot(site)
			if maps.Equal(prev, next) {
				return next
			}
			prev = next
		}
		t.Fatalf("site %s's documents kept changing for a minute with nothing written to it", site)
		return nil
	}
	before := settled(b)
	aBefore := settled(a)

	write := func(method, path string, body any) {
		t.Helper()
		var (
			reply  any
			status int
			err    error
		)
		if method == "PUT" {
			reply, status, err = s.PutJSON(ctx, path, body)
		} else {
			reply, status, err = s.PostJSON(ctx, path, body)
		}
		if err != nil || status/100 != 2 {
			t.Fatalf("%s %s on site A: HTTP %d: %v %v", method, path, status, reply, err)
		}
	}
	write("PUT", fmt.Sprintf("/api/s/%s/set/setting/ntp", a), map[string]any{
		"key": "ntp", "setting_preference": "manual", "ntp_server_1": "192.0.2.1",
	})
	write("PUT", fmt.Sprintf("/api/s/%s/set/setting/mgmt", a), map[string]any{
		"key": "mgmt", "led_enabled": false,
	})
	write("POST", fmt.Sprintf("/api/s/%s/rest/networkconf", a), map[string]any{
		"name": "isolation-probe", "purpose": "corporate", "enabled": true,
		"ip_subnet": "10.199.0.1/24", "vlan_enabled": true, "vlan": 1990, "networkgroup": "LAN",
	})
	// Before Network 11 a zone POST on a site with no hotspot zone answers
	// 404 CouldNotFindHotspotFirewallZone and stores the zone anyway, so the
	// status says nothing here; site B's zone list below is the check.
	if _, status, err := s.PostJSON(ctx, fmt.Sprintf("/v2/api/site/%s/firewall/zone", a), map[string]any{
		"name": "isolation-probe", "network_ids": []string{},
	}); err != nil || (status/100 != 2 && status != 404) {
		t.Fatalf("POST firewall/zone on site A: HTTP %d: %v", status, err)
	}
	write("POST", fmt.Sprintf("/v2/api/site/%s/static-dns", a), map[string]any{
		"key": "isolation.example", "record_type": "A", "value": "192.0.2.2", "enabled": true,
	})

	// A policy needs two zones. A Network 11 site has the built-in ones from
	// creation; an older site has none until it migrates, and then the
	// policy check below is skipped rather than faked.
	zoneIDs := map[string]string{}
	if body, status, err := s.GetJSON(ctx, fmt.Sprintf("/v2/api/site/%s/firewall/zone", a)); err == nil && status == 200 {
		items, _ := body.([]any)
		for _, it := range items {
			m, _ := it.(map[string]any)
			key, _ := m["zone_key"].(string)
			id, _ := m["_id"].(string)
			if key != "" && id != "" {
				zoneIDs[key] = id
			}
		}
	}
	policyWritten := zoneIDs["internal"] != "" && zoneIDs["external"] != ""
	if policyWritten {
		write("POST", fmt.Sprintf("/v2/api/site/%s/firewall-policies", a), map[string]any{
			"name": "isolation-probe", "enabled": true, "action": "ALLOW", "index": 29900,
			"protocol": "all", "ip_version": "BOTH", "connection_state_type": "ALL",
			"connection_states": []string{}, "logging": false, "create_allow_respond": false,
			"source":      map[string]any{"zone_id": zoneIDs["internal"], "matching_target": "ANY"},
			"destination": map[string]any{"zone_id": zoneIDs["external"], "matching_target": "ANY"},
			"schedule":    map[string]any{"mode": "ALWAYS", "time_all_day": true, "repeat_on_days": []string{}},
		})
	} else {
		t.Log("site A has no built-in zones; no policy written, and firewall-policies is checked on B only")
	}

	// The proof is empty unless the writes reached site A.
	aAfter := snapshot(a)
	for _, r := range reads {
		if r == "/v2/api/site/%s/firewall-policies" && !policyWritten {
			continue
		}
		if aBefore[r] == aAfter[r] {
			t.Errorf("site A's %s did not change after writing to it; the isolation check proves nothing",
				fmt.Sprintf(r, a))
		}
	}

	after := snapshot(b)
	for _, r := range reads {
		if before[r] == after[r] {
			continue
		}
		if r == "/api/s/%s/get/setting" {
			if diffs := settingDrift(before[r], after[r]); len(diffs) > 0 {
				t.Errorf("site B's %s changed after writes to site A only: %s",
					fmt.Sprintf(r, b), strings.Join(diffs, "; "))
			}
			continue
		}
		t.Errorf("site B's %s changed after writes to site A only.\nbefore: %s\nafter:  %s",
			fmt.Sprintf(r, b), before[r], after[r])
	}
	t.Logf("shared controller %s: sites %s and %s stayed isolated", c.BaseURL, a, b)
}
