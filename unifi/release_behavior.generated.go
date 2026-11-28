// Code generated from schemas/behavior.json and schemas/behavior.floor.json
// DO NOT EDIT.

package unifi

// ReleaseBehavior is what one UniFi Network release was measured to do on a
// write.
type ReleaseBehavior struct {
	// Release is the controller build the probes measured.
	Release string

	// Artifact is the module-relative path of the full measurement, for a
	// consumer that needs more than the tables below.
	Artifact string

	// RequiredOnCreate lists, per generated type, the wire paths the
	// controller refuses a create without. Nested fields are dotted, and an
	// array element is marked "[]" ("areas[].network_ids").
	RequiredOnCreate map[string][]string

	// CoercionFloors is keyed as FieldCoercionFloors is: the value the
	// controller stored when a below-range value was written.
	CoercionFloors map[string]map[string]string

	// NotServed lists the types this release no longer serves, with the
	// reply a known-good create got.
	NotServed map[string]string
}

// BehaviorByRelease is the measured behaviour of every release the SDK
// serves, oldest first. The generated types always send a field only when
// every release serving the resource requires it on create, so the
// difference between releases lives here. Use BehaviorFor to pick by the
// controller's reported version.
var BehaviorByRelease = []ReleaseBehavior{
	{
		Release:  "10.6.109",
		Artifact: "schemas/behavior.floor.json",
		RequiredOnCreate: map[string][]string{
			"APGroup":             {"device_macs", "name"},
			"BGPConfig":           {"frr_bgpd_config", "uploaded_file_name"},
			"Client":              {"mac"},
			"ContentFiltering":    {"categories", "name", "schedule"},
			"DHCPOption":          {"type"},
			"DNSRecord":           {"key", "record_type", "value"},
			"FirewallGroup":       {"group_type", "name"},
			"FirewallPolicy":      {"destination.zone_id", "source.zone_id"},
			"FirewallRule":        {"action", "rule_index", "ruleset"},
			"HotspotPackage":      {"trial_duration_minutes"},
			"Nat":                 {"destination_filter", "protocol", "source_filter"},
			"NetworkMembersGroup": {"members", "name", "type"},
			"OSPFRouter":          {"areas", "areas[].network_ids", "router_id"},
			"RADIUSProfile":       {"acct_servers.ip", "acct_servers.x_secret", "auth_servers.ip", "auth_servers.x_secret"},
			"Routing":             {"static-route_network", "static-route_type", "type"},
			"ScheduleTask":        {"action", "cron_expr"},
			"SpatialRecord":       {"devices", "devices.mac", "devices.position", "devices.position.x", "devices.position.y", "devices.position.z", "name"},
			"TrafficRoute":        {"matching_target", "network_id", "target_devices"},
			"WLAN":                {"ap_group_ids"},
		},
		CoercionFloors: map[string]map[string]string{
			"HotspotPackage": {},
			"SettingUsg":     {},
		},
		NotServed: map[string]string{},
	},
	{
		Release:  "11.0.104",
		Artifact: "schemas/behavior.json",
		RequiredOnCreate: map[string][]string{
			"APGroup":             {"device_macs", "name"},
			"Account":             {"name"},
			"BGPConfig":           {"frr_bgpd_config", "uploaded_file_name"},
			"Client":              {"mac"},
			"ContentFiltering":    {"categories", "name", "schedule"},
			"DHCPOption":          {"name", "type"},
			"DNSRecord":           {"key", "record_type", "value"},
			"DeviceTag":           {"name"},
			"FirewallGroup":       {"group_type", "name"},
			"FirewallPolicy":      {"destination.zone_id", "source.zone_id"},
			"Hotspot2Conf":        {"name"},
			"HotspotOp":           {"name"},
			"HotspotPackage":      {"name", "trial_duration_minutes"},
			"Nat":                 {"destination_filter", "protocol", "source_filter"},
			"NetworkMembersGroup": {"members", "name", "type"},
			"OSPFRouter":          {"areas", "areas[].network_ids", "router_id"},
			"PortProfile":         {"name"},
			"RADIUSProfile":       {"acct_servers.ip", "acct_servers.x_secret", "auth_servers.ip", "auth_servers.x_secret", "name"},
			"Routing":             {"static-route_network", "static-route_type", "type"},
			"ScheduleTask":        {"action", "cron_expr"},
			"SpatialRecord":       {"devices", "devices.mac", "devices.position", "devices.position.x", "devices.position.y", "devices.position.z", "name"},
			"TrafficRoute":        {"matching_target", "network_id", "target_devices"},
			"WLAN":                {"ap_group_ids"},
			"WireGuardPeer":       {"name", "public_key"},
		},
		CoercionFloors: map[string]map[string]string{
			"HotspotPackage": {
				"trial_reset": "24",
			},
			"SettingUsg": {},
		},
		NotServed: map[string]string{
			"ChannelPlan":  "known-good create refused: HTTP 500 no reason given",
			"DpiApp":       "known-good create answered HTTP 200 with no _id and stored nothing",
			"DpiGroup":     "known-good create refused: HTTP 400 api.err.InvalidValue",
			"FirewallRule": "known-good create answered HTTP 200 with no _id and stored nothing",
			"WLANGroup":    "known-good create refused: HTTP 400 api.err.InvalidObject",
		},
	},
}

// BehaviorFor returns the behaviour measured on the newest release at or
// below version, or on the oldest release when version is older than all of
// them or cannot be read -- the same rule as PreferencesFor. Pass
// ApiClient.Version().
func BehaviorFor(version string) ReleaseBehavior {
	if len(BehaviorByRelease) == 0 {
		return ReleaseBehavior{}
	}
	pick := BehaviorByRelease[0]
	for _, r := range BehaviorByRelease {
		if compareReleases(r.Release, version) <= 0 {
			pick = r
		}
	}
	return pick
}
