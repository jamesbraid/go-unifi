package unifi

import "testing"

// fieldCandidate is one encoder-allowlist wire field to verify against a
// live controller: create a network of Purpose with Value (plus Prereq
// siblings), read back, and see whether the controller kept it.
type fieldCandidate struct {
	Wire    string
	Purpose string
	Value   any
	Prereq  map[string]any
}

// mergePrereq layers extra on top of a copy of base so each site-vpn
// candidate can add its own gating field without repeating the base config
// or mutating the shared map.
func mergePrereq(base map[string]any, extra map[string]any) map[string]any {
	m := make(map[string]any, len(base)+len(extra))
	for k, v := range base {
		m[k] = v
	}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

// networkFieldCandidates lists every networkEncoderAllowlist entry in
// network_encode_coverage_test.go that is still a TODO after the probe sweep's wiring
// pass -- one fieldCandidate per wire name that came back STRIPPED or
// REJECTED from the live probe (see network_encode_coverage_test.go for the
// measured outcome of each). Values follow the generated struct's type and
// validation comment for each wire name (see network.generated.go); Prereq
// carries the sibling fields (mode selectors, enable flags) the controller
// needs before it will accept the candidate value at all.
//
// This table originally held 39 entries (one per allowlisted wire name at
// the start of the sweep). 35 came back PERSISTED -- some only after their
// Prereq was enriched with a sibling the controller required first (a
// local_port, an L2TP PSK, both PPPoE credentials, a real radiusprofile_id,
// or a fuller site-vpn base config; see the corresponding git history for
// the before/after) -- and were wired into network_encode.go and removed
// from both this table and networkEncoderPresenceAllowlistTODOs.
//
// Of the 4 left, the 3 route-based site-vpn fields came back PERSISTED in
// 2026-08 once the probe seeded a static WAN for their ipsec_local_ip. They
// stay here until the encoder emits them; the table is then their regression
// cover, since a controller that stops persisting one logs STRIPPED.
var networkFieldCandidates = []fieldCandidate{
	// igmp_proxy_downstream_networkconf_ids: shape of a referenced networkconf
	// id; a real id must be substituted to test acceptance live.
	{
		Wire:    "igmp_proxy_downstream_networkconf_ids",
		Purpose: PurposeCorporate,
		Value:   []string{"000000000000000000000000"},
		Prereq:  nil,
	},

	// Added by the 10.6.101 regeneration. Purposes below are where each
	// field's neighbours already live, which is a starting point for the
	// probe, not a claim: the verdict the probe measures is what decides
	// whether the encoder emits it.

	// WiFi uplink ("WiFi tethering") WAN: a WAN whose upstream is a wireless
	// network rather than a wired port. The six fields describe that radio
	// link, so they are probed together on one WAN and gated by the flag
	// that turns the mode on.
	{Wire: "is_wifi_tethering", Purpose: PurposeWAN, Value: true, Prereq: wifiUplinkWANPrereq(nil)},
	{
		Wire:    "uplink_ssid",
		Purpose: PurposeWAN,
		Value:   "probe-uplink",
		Prereq:  wifiUplinkWANPrereq(nil),
	},
	{
		Wire:    "uplink_band",
		Purpose: PurposeWAN,
		Value:   "ng",
		Prereq:  wifiUplinkWANPrereq(map[string]any{"uplink_ssid": "probe-uplink"}),
	},
	{
		Wire:    "uplink_security",
		Purpose: PurposeWAN,
		Value:   "WPA2-Personal",
		Prereq:  wifiUplinkWANPrereq(map[string]any{"uplink_ssid": "probe-uplink"}),
	},
	{
		Wire:    "x_uplink_password",
		Purpose: PurposeWAN,
		Value:   "probe-uplink-pass",
		Prereq: wifiUplinkWANPrereq(
			map[string]any{"uplink_ssid": "probe-uplink", "uplink_security": "WPA2-Personal"},
		),
	},
	{
		Wire:    "uplink_identity",
		Purpose: PurposeWAN,
		Value:   "probe-identity",
		Prereq: wifiUplinkWANPrereq(
			map[string]any{"uplink_ssid": "probe-uplink", "uplink_security": "WPA2-Enterprise"},
		),
	},

	// IPv4-over-IPv6 (IPIP) WANs, new in 11.0.104: the tunnel Japanese ISPs
	// offer alongside MAP-E and DS-Lite. Each field is probed on an "ipip,ntt"
	// WAN, the type that carries it.
	{Wire: "wan_ipip_ipv6_gateway", Purpose: PurposeWAN, Value: "2001:db8::1", Prereq: probeIPIPWAN},
	{Wire: "wan_ipip_ipv6_identifier", Purpose: PurposeWAN, Value: "::1:2:3:4", Prereq: probeIPIPWAN},
	{Wire: "wan_ipip_username", Purpose: PurposeWAN, Value: "probe-user", Prereq: probeIPIPWAN},
	{Wire: "x_wan_ipip_password", Purpose: PurposeWAN, Value: "probe-pass", Prereq: probeIPIPWAN},

	// New in 11.1.61. The two network references are checked only on a
	// WAN, so that is where each is probed, naming the default LAN.
	{Wire: "tagged_networkconf_ids", Purpose: PurposeWAN, Value: []string{"@defaultnetwork"}, Prereq: probeWANBase},
	{Wire: "wan_vlan_networkconf_id", Purpose: PurposeWAN, Value: "@defaultnetwork", Prereq: probeWANBase},
	{Wire: "lte_lan_enabled_devices", Purpose: PurposeCorporate, Value: []string{"02:00:00:00:00:01"}},
}

// probeWANBase is a WAN the controller accepts: a DHCP upstream in a slot
// the probe's own seeded static WAN does not hold. Each candidate network is
// deleted when its subtest ends, so one slot serves them all.
var probeWANBase = map[string]any{
	"wan_networkgroup":      "WAN4",
	"wan_type":              "dhcp",
	"wan_type_v6":           "disabled",
	"wan_load_balance_type": "failover-only",
	"report_wan_event":      false,
}

// probeIPIPWAN is probeWANBase as an IPv4-over-IPv6 tunnel WAN.
var probeIPIPWAN = mergePrereq(probeWANBase, map[string]any{"wan_type": "ipip,ntt"})

// wifiUplinkWANPrereq is probeWANBase with WiFi tethering turned on, plus
// whichever sibling fields the candidate under test needs to be meaningful.
// is_wifi_tethering is itself a candidate, so it appears here as a prereq
// for the others and as the value under test for itself -- the probe
// overwrites the key it is measuring.
func wifiUplinkWANPrereq(extra map[string]any) map[string]any {
	return mergePrereq(mergePrereq(probeWANBase, map[string]any{"is_wifi_tethering": true}), extra)
}

// TestFieldCandidatesCoverAllTODOs keeps networkFieldCandidates and
// networkEncoderPresenceAllowlistTODOs (network_encode_coverage_test.go) in
// lockstep: every TODO wire name must have exactly one candidate, and every
// candidate must correspond to a TODO wire name (not an already-wired or
// stale entry).
func TestFieldCandidatesCoverAllTODOs(t *testing.T) {
	want := map[string]bool{}
	for _, w := range networkEncoderPresenceAllowlistTODOs {
		want[w] = true
	}
	got := map[string]bool{}
	for _, c := range networkFieldCandidates {
		if got[c.Wire] {
			t.Errorf("duplicate candidate %q", c.Wire)
		}
		got[c.Wire] = true
	}
	for w := range want {
		if !got[w] {
			t.Errorf("allowlist TODO %q has no candidate entry", w)
		}
	}
	for w := range got {
		if !want[w] {
			t.Errorf("candidate %q is not an allowlist TODO (already wired or stale?)", w)
		}
	}
}
