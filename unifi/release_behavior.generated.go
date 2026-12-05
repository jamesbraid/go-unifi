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

	// RequiredOnCreateWhen lists, per generated type, the fields a create
	// needs only on some branch of the resource, keyed by that branch: the
	// wire fields and values that select it, sorted and comma-separated
	// ("purpose=site-vpn,vpn_type=ipsec-vpn"). A create on that branch is
	// refused without them; RequiredOnCreate holds what every branch needs.
	RequiredOnCreateWhen map[string]map[string][]string

	// FieldRanges gives, per generated type and wire field, the measured
	// span of an integer field: the smallest and largest value a create
	// stores as written, each with its outside neighbour refused.
	FieldRanges map[string]map[string]IntRange

	// RequiredOnUpdateWhen lists, per generated type, the fields a write to
	// an existing object or setting is refused without on one branch, keyed
	// as RequiredOnCreateWhen is.
	RequiredOnUpdateWhen map[string]map[string][]string

	// FactoryDefaults gives, per generated type, the measured value a fresh
	// site holds for fields whose default decides what a write must carry.
	FactoryDefaults map[string]map[string]string

	// RequiresDeviceCapability gives, per generated type, the capability an
	// adopted device must have stored before a write is accepted.
	RequiresDeviceCapability map[string]string

	// RefusedOnPlatform gives, per generated type and product ("standalone",
	// "unifi-os"), the reply a write got, or "accepted".
	RefusedOnPlatform map[string]map[string]string

	// SourceVerdictsWhen gives, per generated type, branch and field, what a
	// create got for each kind of value.
	SourceVerdictsWhen map[string]map[string]map[string]map[string]string

	// ValueVerdicts gives, per generated type and field, what a create got
	// for each kind of value on every branch: "stored" when it was stored
	// and read back as written, otherwise the refusal.
	ValueVerdicts map[string]map[string]map[string]string

	// AbsentWhenUnset lists, per generated type, fields a read leaves out
	// entirely while they hold no value, so a missing key means unset.
	AbsentWhenUnset map[string][]string

	// FieldEnums gives, per generated type and dotted wire path, the
	// measured spellings of an enum-typed field: what a create stored for
	// each spelling and what a read returned, the spellings refused, and
	// the constants no create could carry. FieldValidationPatterns holds
	// only what every release round-trips; this is each release's own.
	FieldEnums map[string]map[string]EnumVocabulary

	// Branches lists, per generated type, the branches whose applicability
	// was measured, keyed as RequiredOnCreateWhen is
	// ("purpose=vpn-client,vpn_type=wireguard-client,wireguard_client_mode=manual").
	Branches map[string][]string

	// AppliesWhen gives, per generated type and wire field, the branches in
	// Branches that store the field. A field is listed only when it was
	// measured on every one of them: a field absent here was not measured,
	// and an empty list means none of them stores it. A branch that drops
	// or refuses the field is not listed for it. Branch keys can overlap
	// (a dynamic-routing site-to-site network matches the plain IPsec key
	// too), so read the most specific key an object matches.
	AppliesWhen map[string]map[string][]string

	// ReadOnly lists, per generated type, fields a branch stores but that
	// a second write of a different value left unchanged.
	ReadOnly map[string][]string

	// SecretInClear lists, per generated type, the secrets
	// (SensitiveFieldsByCollection) a read returns exactly as written.
	SecretInClear map[string][]string

	// NeverAssigned lists, per generated type, fields the controller leaves
	// unset for good when a create omits them, so a caller that needs a
	// value has to choose one.
	NeverAssigned map[string][]string

	// CoercionFloors is keyed as FieldCoercionFloors is: the value the
	// controller stored when a below-range value was written.
	CoercionFloors map[string]map[string]string

	// NotServed lists the types this release no longer serves, with the
	// reply a known-good create got.
	NotServed map[string]string
}

// IntRange is the smallest and largest value an integer field accepts.
type IntRange struct {
	Min int64
	Max int64
}

// EnumVocabulary is what one enum-typed field was measured to take.
type EnumVocabulary struct {
	// Accepted maps each spelling a create stored to the value a read then
	// returned; a spelling mapped to itself round-trips.
	Accepted map[string]string

	// Refused lists the spellings refused on account of the value itself.
	Refused []string

	// Unmeasured lists the class constants no create could carry, so
	// whether the controller takes them is unknown.
	Unmeasured []string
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
		RequiredOnCreateWhen: map[string]map[string][]string{
			"Client": {
				"local_dns_record_enabled=true": {"local_dns_record", "use_fixedip"},
				"use_fixedip=true":              {"fixed_ip"},
			},
			"DynamicDNS": {
				"service=custom": {"server"},
			},
			"Network": {
				"ipsec_dynamic_routing=true,purpose=site-vpn,vpn_type=ipsec-vpn": {"ipsec_local_ip", "ipsec_peer_ip", "remote_vpn_subnets", "vpn_type", "x_ipsec_pre_shared_key"},
				"purpose=corporate": {"vlan", "vlan_enabled"},
				"purpose=guest":     {"vlan", "vlan_enabled"},
				"purpose=remote-user-vpn,vpn_type=openvpn-server": {"local_port", "radiusprofile_id", "vpn_type"},
				"purpose=site-vpn,vpn_type=ipsec-vpn":             {"ipsec_interface", "ipsec_peer_ip", "remote_vpn_subnets", "vpn_type", "x_ipsec_pre_shared_key"},
				"purpose=vlan-only":                               {"vlan", "vlan_enabled"},
				"purpose=vpn-client,vpn_type=wireguard-client":    {"dhcpd_dns_1", "ip_subnet", "wireguard_client_peer_ip", "wireguard_client_peer_port", "wireguard_client_peer_public_key", "x_wireguard_private_key"},
				"purpose=wan": {},
			},
			"Routing": {
				"static-route_type=blackhole":       {},
				"static-route_type=interface-route": {"static-route_interface"},
				"static-route_type=nexthop-route":   {"static-route_nexthop"},
			},
			"WLAN": {
				"security=open":   {"ap_group_ids"},
				"security=osen":   {"ap_group_ids", "radiusprofile_id"},
				"security=wep":    {"ap_group_ids"},
				"security=wpaeap": {"ap_group_ids", "radiusprofile_id"},
				"security=wpapsk": {"ap_group_ids"},
			},
		},
		FieldRanges: map[string]map[string]IntRange{
			"Nat": {
				"rule_index": {Min: 0, Max: 2147483647},
			},
		},
		RequiredOnUpdateWhen: map[string]map[string][]string{
			"SettingIgmpSnooping": {
				"enabled=true,querier_mode=PRIMARY_AND_FAILOVER": {},
			},
		},
		FactoryDefaults: map[string]map[string]string{
			"SettingIgmpSnooping": {
				"failover_querier": "",
				"primary_querier":  "",
				"querier_mode":     "PRIMARY_AND_FAILOVER",
			},
		},
		RequiresDeviceCapability: map[string]string{
			"BGPConfig": "udapi_caps bit 22 (UNIFI_UDAPI_CAP_ROUTES_BGP) stored for an adopted device",
		},
		RefusedOnPlatform: map[string]map[string]string{
			"SettingLocale": {
				"standalone": "accepted",
				"unifi-os":   "400 api.err.NoEdit",
			},
		},
		SourceVerdictsWhen: map[string]map[string]map[string]map[string]string{
			"Network": {
				"ipsec_dynamic_routing=true,purpose=site-vpn,vpn_type=ipsec-vpn": {
					"ipsec_local_ip": {
						"LAN gateway address":   "stored",
						"another WAN's address": "stored",
						"any":                   "400 api.err.IpsecDynamicRoutingRequiresLocalIPAddress",
						"omitted":               "stored",
						"static WAN address":    "stored",
						"static WAN address on its own interface": "stored",
						"unowned address":                         "400 api.err.UnrecognizedLocalIp",
					},
				},
			},
		},
		ValueVerdicts:   map[string]map[string]map[string]string{},
		AbsentWhenUnset: map[string][]string{},
		FieldEnums:      map[string]map[string]EnumVocabulary{},
		Branches:        map[string][]string{},
		AppliesWhen:     map[string]map[string][]string{},
		ReadOnly:        map[string][]string{},
		SecretInClear:   map[string][]string{},
		NeverAssigned: map[string][]string{
			"Nat": {"rule_index"},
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
		RequiredOnCreateWhen: map[string]map[string][]string{
			"Client": {
				"local_dns_record_enabled=true": {"local_dns_record", "use_fixedip"},
				"use_fixedip=true":              {"fixed_ip"},
			},
			"DynamicDNS": {
				"service=custom": {"server"},
			},
			"Network": {
				"ipsec_dynamic_routing=true,purpose=site-vpn,vpn_type=ipsec-vpn": {"ipsec_local_ip", "ipsec_peer_ip", "remote_vpn_subnets", "vpn_type", "x_ipsec_pre_shared_key"},
				"purpose=corporate": {"vlan", "vlan_enabled"},
				"purpose=guest":     {"vlan", "vlan_enabled"},
				"purpose=remote-user-vpn,vpn_type=openvpn-server": {"local_port", "radiusprofile_id", "vpn_type"},
				"purpose=site-vpn,vpn_type=ipsec-vpn":             {"ipsec_interface", "ipsec_peer_ip", "remote_vpn_subnets", "vpn_type", "x_ipsec_pre_shared_key"},
				"purpose=vlan-only":                               {"vlan", "vlan_enabled"},
				"purpose=vpn-client,vpn_type=wireguard-client":    {"dhcpd_dns_1", "ip_subnet", "wireguard_client_peer_ip", "wireguard_client_peer_port", "wireguard_client_peer_public_key", "x_wireguard_private_key"},
				"purpose=wan": {"wan_load_balance_type"},
			},
			"Routing": {
				"static-route_type=blackhole":       {},
				"static-route_type=interface-route": {"static-route_interface"},
				"static-route_type=nexthop-route":   {"static-route_nexthop"},
			},
			"WLAN": {
				"security=open":   {"ap_group_ids"},
				"security=osen":   {"ap_group_ids", "radiusprofile_id"},
				"security=wep":    {"ap_group_ids"},
				"security=wpaeap": {"ap_group_ids", "radiusprofile_id"},
				"security=wpapsk": {"ap_group_ids"},
			},
		},
		FieldRanges: map[string]map[string]IntRange{
			"Nat": {
				"rule_index": {Min: 0, Max: 2147483647},
			},
		},
		RequiredOnUpdateWhen: map[string]map[string][]string{
			"SettingIgmpSnooping": {
				"enabled=true,querier_mode=PRIMARY_AND_FAILOVER": {"primary_querier"},
			},
		},
		FactoryDefaults: map[string]map[string]string{
			"SettingIgmpSnooping": {
				"failover_querier": "",
				"primary_querier":  "",
				"querier_mode":     "PRIMARY_AND_FAILOVER",
			},
		},
		RequiresDeviceCapability: map[string]string{
			"BGPConfig": "udapi_caps bit 22 (UNIFI_UDAPI_CAP_ROUTES_BGP) stored for an adopted device",
		},
		RefusedOnPlatform: map[string]map[string]string{
			"SettingLocale": {
				"unifi-os": "400 api.err.NoEdit",
			},
		},
		SourceVerdictsWhen: map[string]map[string]map[string]map[string]string{
			"Network": {
				"ipsec_dynamic_routing=true,purpose=site-vpn,vpn_type=ipsec-vpn": {
					"ipsec_local_ip": {
						"LAN gateway address":   "stored",
						"another WAN's address": "stored",
						"any":                   "400 api.err.IpsecDynamicRoutingRequiresLocalIPAddress",
						"omitted":               "400 api.err.IpsecDynamicRoutingRequiresLocalIPAddress",
						"static WAN address":    "stored",
						"static WAN address on its own interface": "stored",
						"unowned address":                         "400 api.err.UnrecognizedLocalIp",
					},
				},
			},
		},
		ValueVerdicts:   map[string]map[string]map[string]string{},
		AbsentWhenUnset: map[string][]string{},
		FieldEnums:      map[string]map[string]EnumVocabulary{},
		Branches:        map[string][]string{},
		AppliesWhen:     map[string]map[string][]string{},
		ReadOnly:        map[string][]string{},
		SecretInClear:   map[string][]string{},
		NeverAssigned: map[string][]string{
			"Nat": {"rule_index"},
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
