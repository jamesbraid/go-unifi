//go:build integration

// unifi/probe_helpers_integration_test.go
package unifi

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ubiquiti-community/go-unifi/internal/controllertest"
	"github.com/ubiquiti-community/go-unifi/internal/fields"
	"github.com/ubiquiti-community/go-unifi/internal/probe"
)

// The probe primitives live in internal/probe so the capture-time behaviour
// stage and these tests share one implementation. These file-local wrappers
// keep the ~30 existing call sites unchanged while the definitions collapse
// to one place.

func firstData(_ *testing.T, body any) map[string]any { return probe.FirstData(body) }

func jsonEqual(a, b any) bool { return probe.JSONEqual(a, b) }

// mustTransport stops the test when the request never reached the controller.
// That is distinct from a rejection the controller reported, which every probe
// here treats as a measurement rather than a failure, so the two must not
// share a code path. t.Helper puts the failure on the caller's line.
func mustTransport(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("transport: %v", err)
	}
}

// discardedFields reports, per asked field, what the controller did not store
// as asked -- Changed or Dropped, keyed by wire name with a before/after.
func discardedFields(asked, stored map[string]any) map[string]string {
	out := map[string]string{}
	for _, r := range probe.Classify(asked, stored) {
		out[r.Wire] = r.Detail
	}
	return out
}

// probeDeps carries ids resolved from the live controller that a payload has
// to reference by value. A well-formed but nonexistent id is rejected, and a
// rejected write measures the rejection rather than the thing under test.
type probeDeps struct {
	apGroupID    string
	wanNetworkID string
}

// firstAPGroupID resolves the site's default AP group. Every site ships one,
// and a WLAN cannot be created without naming a real group.
func firstAPGroupID(ctx context.Context, t *testing.T, s *controllertest.Session, site string) string {
	t.Helper()
	body, status, err := s.GetJSON(ctx, "/v2/api/site/"+site+"/apgroups")
	if err != nil || status != 200 {
		t.Logf("no AP groups available (status %d, %v); WLAN probes will be rejected", status, err)
		return ""
	}
	items, ok := body.([]any)
	if !ok || len(items) == 0 {
		t.Logf("AP group list is empty; WLAN probes will be rejected")
		return ""
	}
	m, _ := items[0].(map[string]any)
	return objectID(m)
}

// ensureWANNetwork gives the site a WAN networkconf and returns its id.
//
// A demo site ships without one, and adoption does not create it either. The
// v2 collections reference it, and a request that names nothing is answered
// with a non-JSON HTTP 500 rather than a rejection.
func ensureWANNetwork(ctx context.Context, t *testing.T, s *controllertest.Session, site string) string {
	t.Helper()

	body, status, err := s.PostJSON(ctx, "/api/s/"+site+"/rest/networkconf", map[string]any{
		"name": "probe-wan", "purpose": PurposeWAN, "enabled": true,
		"wan_networkgroup": "WAN", "wan_type": "dhcp", "wan_type_v6": "disabled",
		// Required on create from 11.0.104 (api.err.WanLoadBalanceTypeMissing).
		"wan_load_balance_type": "failover-only",
	})
	if err != nil || (status != 200 && status != 201) {
		t.Logf("unable to seed a WAN network (status %d, %v); v2 probes will fail", status, err)
		return ""
	}
	id, _ := firstData(t, body)["_id"].(string)
	if id != "" {
		t.Cleanup(func() {
			s.DeleteJSON(context.WithoutCancel(ctx), "/api/s/"+site+"/rest/networkconf/"+id) //nolint:errcheck
		})
	}
	return id
}

// firewallZonePair seeds two probe zones and returns ids to address a
// policy's source and destination with. Empty ids mean the controller
// offered no zones at all; each caller decides whether that is a skip or a
// failure. Three tests used to carry this block each.
func firewallZonePair(ctx context.Context, t *testing.T, s *controllertest.Session, site string) (src, dst string) {
	t.Helper()
	for _, name := range []string{"probe-zone-src", "probe-zone-dst"} {
		s.PostJSON(ctx, "/v2/api/site/"+site+"/firewall/zone", //nolint:errcheck
			map[string]any{"name": name, "network_ids": []string{}})
	}
	zones, status, err := s.GetJSON(ctx, "/v2/api/site/"+site+"/firewall/zone")
	if err != nil || status != 200 {
		t.Fatalf("list zones (HTTP %d): %v", status, err)
	}
	var ids []string
	for _, z := range asSlice(zones) {
		if m, _ := z.(map[string]any); m != nil {
			if id, _ := m["_id"].(string); id != "" {
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return "", ""
	}
	return ids[0], ids[len(ids)-1]
}

// natDNATBranch is what a DNAT rule needs beside its type, by dotted path,
// on a base body built for MASQUERADE: no out_interface, the WAN as
// in_interface, and a tcp port translated to an address. A rule that
// translates a port must also filter on a destination port: 10.6.109 and
// 11.0.104 refuse it otherwise with api.err.NatRuleInvalidParameters ("If a
// port/IP translation is set, a corresponding destination filter must also
// be set"). The same DNAT without the port is stored with no destination
// filter, and a destination filter of this shape is stored on a DNAT
// (TestIntegrationV2ClassTypesNat).
func natDNATBranch(wanID string) map[string]any {
	return map[string]any{
		"out_interface": nil, "in_interface": wanID,
		"ip_address": "192.168.1.50", "protocol": "tcp", "port": "8080",
		"destination_filter.filter_type": "ADDRESS_AND_PORT",
		"destination_filter.address":     "198.51.100.7",
		"destination_filter.port":        "8080",
	}
}

// firewallPolicyProbeBase is the smallest policy body the controller
// accepts, addressed at the given zones. index must be unique among the
// policies one probe creates: the controller refuses a duplicate index.
func firewallPolicyProbeBase(name string, index int, src, dst string) map[string]any {
	return map[string]any{
		"name": name, "enabled": true,
		"action": "ALLOW", "predefined": false, "index": index,
		"protocol": "all", "ip_version": "BOTH",
		"connection_state_type": "ALL", "connection_states": []string{},
		"source":      map[string]any{"zone_id": src, "matching_target": "ANY"},
		"destination": map[string]any{"zone_id": dst, "matching_target": "ANY"},
		"logging":     false, "create_allow_respond": true,
		"schedule": map[string]any{"mode": "ALWAYS", "time_all_day": true, "repeat_on_days": []string{}},
	}
}

// wlanBase is the smallest WLAN a bare controller accepts. Without
// ap_group_ids the create is rejected with api.err.ApGroupMissing.
func wlanBase(name string, deps probeDeps) map[string]any {
	return map[string]any{
		"name":          name,
		"enabled":       true,
		"security":      "wpapsk",
		"wpa_mode":      "wpa2",
		"wpa_enc":       "ccmp",
		"x_passphrase":  "preference-probe",
		"ap_group_ids":  []string{deps.apGroupID},
		"ap_group_mode": "all",
	}
}

// hotspotZoneID returns the site's built-in hotspot zone, or "" on a site
// that has none (anything before Network 11 that was never migrated to the
// zone-based firewall).
//
// It matters for guest networks. On 11.0.104 a network's purpose follows its
// zone: a purpose=guest create that names no zone is stored as corporate in
// the Internal zone, and one that names the hotspot zone stays a guest
// network. A guest probe that does not name the zone measures a corporate
// network.
//
// It reads the zone collection, so it must not run before a test's own first
// zone POST on a pre-11 site; see seedFirewallZone.
func hotspotZoneID(ctx context.Context, t *testing.T, s *controllertest.Session, site string) string {
	t.Helper()
	return zoneIDByKey(ctx, t, s, site, "hotspot")
}

// asGuest names the hotspot zone on a purpose=guest seed that names no zone,
// so it stays a guest network on Network 11. It leaves every other seed, and
// any site without a hotspot zone, untouched.
func asGuest(seed map[string]any, hotspotZone string) {
	if seed["purpose"] != PurposeGuest || hotspotZone == "" {
		return
	}
	if _, named := seed["firewall_zone_id"]; !named {
		seed["firewall_zone_id"] = hotspotZone
	}
}

// forRelease returns floor on the floor release (schemas/FLOOR_VERSION) and
// captured on the captured release (schemas/VERSION), for an assertion
// whose measured answer differs between them. Any other release fails: an
// expectation nobody measured is not one to assert.
//
// Each value stays strict. This picks which measured outcome to hold the
// controller to; it never accepts either.
func forRelease[T any](ctx context.Context, t *testing.T, s *controllertest.Session, site string, floor, captured T) T {
	t.Helper()
	root, capturedVersion := capturedBehaviorVersion(t)
	running := runningControllerVersion(ctx, t, s, site)
	if running == capturedVersion {
		return captured
	}
	raw, _ := os.ReadFile(filepath.Join(root, "schemas", "FLOOR_VERSION"))
	if running == strings.TrimSpace(string(raw)) {
		return floor
	}
	t.Fatalf("no measured expectation for UniFi Network %s: the captured release is %s and the floor %q",
		running, capturedVersion, strings.TrimSpace(string(raw)))
	return captured
}

// statusAsMeasured reports whether an HTTP status is the measured outcome:
// any 2xx when the measurement was a success (200), the exact status when it
// was a failure.
func statusAsMeasured(got, want int) bool {
	if want/100 == 2 {
		return got/100 == 2
	}
	return got == want
}

// zoneIDByKey returns the id of the site's built-in zone with zone_key key,
// or "" on a site that has none. It reads the zone collection, so on a pre-11
// site it must not run before a test's own first zone POST.
func zoneIDByKey(ctx context.Context, t *testing.T, s *controllertest.Session, site, key string) string {
	t.Helper()
	body, status, err := s.GetJSON(ctx, "/v2/api/site/"+site+"/firewall/zone")
	if err != nil || status != 200 {
		return ""
	}
	items, _ := body.([]any)
	for _, it := range items {
		if m, _ := it.(map[string]any); m["zone_key"] == key {
			id, _ := m["_id"].(string)
			return id
		}
	}
	return ""
}

// recordedOwnership returns the auto|manual ownership recorded for the
// running release: the floor's on 10.6.109, the captured release's on
// 11.0.104. Reading only the captured release's record made every ownership
// probe on the floor skip as "recorded on 11.0.104", so the floor's record
// was never checked.
func recordedOwnership(t *testing.T, live string) map[string]map[string]fields.Preference {
	t.Helper()
	releases, err := fields.LoadReleasePreferences()
	if err != nil {
		t.Fatalf("load the recorded ownership: %v", err)
	}
	for _, r := range releases {
		if r.Release == live {
			return r.Tables
		}
	}
	t.Fatalf("no ownership recorded for UniFi Network %s", live)
	return nil
}

// settledReader wraps a read of something that applies writes
// asynchronously, such as an adopted device: it returns a read only once
// three reads two seconds apart agree, so a check right after a write sees
// the value the write left rather than the one before it.
func settledReader(read func() map[string]any) func() map[string]any {
	return func() map[string]any {
		got := read()
		for agreed, tries := 1, 0; agreed < 3 && tries < 10; tries++ {
			time.Sleep(2 * time.Second)
			next := read()
			if jsonEqual(next, got) {
				agreed++
			} else {
				agreed = 1
			}
			got = next
		}
		return got
	}
}
