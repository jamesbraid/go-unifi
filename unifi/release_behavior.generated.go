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

	// Branches lists, per generated type, the branches AppliesWhen speaks
	// for, keyed as RequiredOnCreateWhen is
	// ("purpose=vpn-client,vpn_type=wireguard-client,wireguard_client_mode=manual").
	// A v1 type's come from a measured sweep. A polymorphic v2 type's come
	// from its classes, one key per subtype with the discriminator's dotted
	// path ("type=WIRED", "source.matching_target=IP"); a type with two
	// discriminators has keys for both, and an object matches one of each.
	Branches map[string][]string

	// AppliesWhen gives, per generated type and wire field, the branches in
	// Branches that store the field. A field is listed only when it was
	// measured on every one of them: a field absent here was not measured,
	// and an empty list means none of them stores it. A branch that drops
	// or refuses the field is not listed for it. Branch keys can overlap
	// (a dynamic-routing site-to-site network matches the plain IPsec key
	// too), so read the most specific key an object matches.
	//
	// For a v2 type the lists say which subtypes declare the field, and a
	// list only names keys of the discriminator above the field. A field
	// outside every polymorphic object, and the discriminator itself, are
	// absent: no branch governs them.
	AppliesWhen map[string]map[string][]string

	// ReadOnly lists, per generated type, fields a branch stores but that
	// a second write of a different value left unchanged.
	ReadOnly map[string][]string

	// SecretInClear lists, per generated type, the secrets
	// (SensitiveFieldsByCollection) a read returns exactly as written.
	SecretInClear map[string][]string

	// ControllerPopulates gives, per generated type and branch in
	// Branches, the wire fields the controller fills in on its own when a
	// network is created from that branch's minimal body: the defaults it
	// chose for that kind of network. Storage is a weak signal, since a
	// branch stores nearly every field; this says what the branch itself
	// sets. A field is listed when two identical creates read it back with
	// the same value that is not null, "", false, 0, [] or {}; fields the
	// body sent, the branch key's fields, and values that differ between
	// creates (ids, timestamps, generated keys) are never listed. An empty
	// list means measured and nothing filled in.
	ControllerPopulates map[string]map[string][]string

	// FieldOutcomes gives, per generated type, branch and wire field, what
	// the applicability sweep saw, so "stripped" can be told from "never
	// measured": "stored", "stripped", "refused <status> <code> (sent
	// <value>)" or "unmeasured: <reason>". A field missing for a branch was
	// part of the branch's own body or key. A stored field has a second
	// key, "<field> invalid", for a create with a value its pattern
	// refuses: "refused ...", "stored", "accepted, not stored as sent" or
	// "skipped: <reason>". A secret's refusal gives only the length of the
	// value sent.
	FieldOutcomes map[string]map[string]map[string]string

	// ValidatedOn gives, per generated type and wire field, the branches
	// that refused a value the field's pattern rules out, among those that
	// stored a valid one: where the controller validates the field's value,
	// a per-branch signal storage cannot give. An empty list means tried
	// and accepted on every branch that stores the field; a field never
	// tried (a boolean, no pattern) is absent.
	ValidatedOn map[string]map[string][]string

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
		Branches: map[string][]string{
			"ClientInfo":     {"type=VPN", "type=WIRED", "type=WIRELESS"},
			"FirewallPolicy": {"destination.matching_target=ANY", "destination.matching_target=APP", "destination.matching_target=APP_CATEGORY", "destination.matching_target=IID", "destination.matching_target=IP", "destination.matching_target=NETWORK", "destination.matching_target=REGION", "destination.matching_target=WEB", "source.matching_target=ANY", "source.matching_target=CLIENT", "source.matching_target=IID", "source.matching_target=IP", "source.matching_target=MAC", "source.matching_target=NETWORK", "source.matching_target=REGION", "source.matching_target=USER_IDENTITY", "source.matching_target=VPN_USER"},
		},
		AppliesWhen: map[string]map[string][]string{
			"ClientInfo": {
				"1x_identity":                    {"type=WIRED", "type=WIRELESS"},
				"anomalies":                      {"type=WIRED", "type=WIRELESS"},
				"ap_mac":                         {"type=WIRELESS"},
				"assigned_user":                  {"type=WIRED", "type=WIRELESS"},
				"assoc_time":                     {"type=VPN", "type=WIRED", "type=WIRELESS"},
				"authorized":                     {"type=WIRED", "type=WIRELESS"},
				"blocked":                        {"type=WIRED", "type=WIRELESS"},
				"bssid":                          {"type=WIRELESS"},
				"ccq":                            {"type=WIRELESS"},
				"channel":                        {"type=WIRELESS"},
				"channel_width":                  {"type=WIRELESS"},
				"detailed_states":                {"type=WIRED", "type=WIRELESS"},
				"dhcpend_time":                   {"type=WIRED", "type=WIRELESS"},
				"display_name":                   {"type=VPN", "type=WIRED", "type=WIRELESS"},
				"eagerly_discovered":             {"type=WIRELESS"},
				"essid":                          {"type=WIRELESS"},
				"fingerprint":                    {"type=WIRED", "type=WIRELESS"},
				"first_seen":                     {"type=WIRED", "type=WIRELESS"},
				"fixed_ap_enabled":               {"type=WIRELESS"},
				"fixed_ap_mac":                   {"type=WIRELESS"},
				"fixed_ip":                       {"type=WIRED", "type=WIRELESS"},
				"graceful_shutdown_triggered_at": {"type=WIRED", "type=WIRELESS"},
				"gw_mac":                         {"type=WIRED", "type=WIRELESS"},
				"hostname":                       {"type=WIRED", "type=WIRELESS"},
				"id":                             {"type=VPN", "type=WIRED", "type=WIRELESS"},
				"idletime":                       {"type=WIRED", "type=WIRELESS"},
				"ip":                             {"type=VPN", "type=WIRED", "type=WIRELESS"},
				"ipv4_lease_expiration_timestamp_seconds": {"type=WIRED", "type=WIRELESS"},
				"ipv6_address":                     {"type=VPN", "type=WIRED", "type=WIRELESS"},
				"is_allowed_in_visual_programming": {"type=WIRED", "type=WIRELESS"},
				"is_guest":                         {"type=WIRED", "type=WIRELESS"},
				"is_mlo":                           {"type=WIRELESS"},
				"is_wired":                         {"type=WIRED", "type=WIRELESS"},
				"last_connection_network_id":       {"type=WIRED", "type=WIRELESS"},
				"last_connection_network_name":     {"type=WIRED", "type=WIRELESS"},
				"last_ip":                          {"type=WIRED", "type=WIRELESS"},
				"last_ipv6":                        {"type=WIRED", "type=WIRELESS"},
				"last_radio":                       {"type=WIRELESS"},
				"last_seen":                        {"type=VPN", "type=WIRED", "type=WIRELESS"},
				"last_uplink_mac":                  {"type=WIRED", "type=WIRELESS"},
				"last_uplink_name":                 {"type=WIRED", "type=WIRELESS"},
				"last_uplink_remote_port":          {"type=WIRED"},
				"last_uplink_remote_unit_id":       {"type=WIRED"},
				"latest_assoc_time":                {"type=WIRED", "type=WIRELESS"},
				"local_dns_record":                 {"type=WIRED", "type=WIRELESS"},
				"local_dns_record_enabled":         {"type=WIRED", "type=WIRELESS"},
				"mac":                              {"type=WIRED", "type=WIRELESS"},
				"mimo":                             {"type=WIRELESS"},
				"mld_mac":                          {"type=WIRELESS"},
				"mlo_details":                      {"type=WIRELESS"},
				"model_name":                       {"type=VPN", "type=WIRED", "type=WIRELESS"},
				"name":                             {"type=VPN", "type=WIRED", "type=WIRELESS"},
				"network_id":                       {"type=VPN", "type=WIRED", "type=WIRELESS"},
				"network_members_group_ids":        {"type=VPN", "type=WIRED", "type=WIRELESS"},
				"network_name":                     {"type=VPN", "type=WIRED", "type=WIRELESS"},
				"noise":                            {"type=WIRELESS"},
				"note":                             {"type=WIRED", "type=WIRELESS"},
				"noted":                            {"type=WIRED", "type=WIRELESS"},
				"oui":                              {"type=WIRED", "type=WIRELESS"},
				"peer_id":                          {"type=VPN"},
				"powersave_enabled":                {"type=WIRELESS"},
				"radio":                            {"type=WIRELESS"},
				"radio_name":                       {"type=WIRELESS"},
				"radio_proto":                      {"type=WIRELESS"},
				"rate_imbalance":                   {"type=WIRELESS"},
				"remote_ip":                        {"type=VPN"},
				"roam_count":                       {"type=WIRELESS"},
				"rssi":                             {"type=WIRELESS"},
				"rx_bytes":                         {"type=VPN", "type=WIRED", "type=WIRELESS"},
				"rx_bytes-r":                       {"type=VPN", "type=WIRED", "type=WIRELESS"},
				"rx_packets":                       {"type=VPN", "type=WIRED", "type=WIRELESS"},
				"rx_rate":                          {"type=WIRED", "type=WIRELESS"},
				"signal":                           {"type=WIRELESS"},
				"status":                           {"type=VPN", "type=WIRED", "type=WIRELESS"},
				"sw_port":                          {"type=WIRED"},
				"sw_port_unit_id":                  {"type=WIRED"},
				"tags":                             {"type=WIRED", "type=WIRELESS"},
				"tx_bytes":                         {"type=VPN", "type=WIRED", "type=WIRELESS"},
				"tx_bytes-r":                       {"type=VPN", "type=WIRED", "type=WIRELESS"},
				"tx_mcs_index":                     {"type=WIRELESS"},
				"tx_packets":                       {"type=VPN", "type=WIRED", "type=WIRELESS"},
				"tx_rate":                          {"type=WIRED", "type=WIRELESS"},
				"unifi_device":                     {"type=WIRED", "type=WIRELESS"},
				"unifi_device_info":                {"type=WIRED", "type=WIRELESS"},
				"uplink_mac":                       {"type=WIRED", "type=WIRELESS"},
				"ups_device":                       {"type=WIRED", "type=WIRELESS"},
				"uptime":                           {"type=VPN", "type=WIRED", "type=WIRELESS"},
				"usage_bytes":                      {"type=WIRED", "type=WIRELESS"},
				"use_fixedip":                      {"type=WIRED", "type=WIRELESS"},
				"user_id":                          {"type=WIRED", "type=WIRELESS"},
				"usergroup_id":                     {"type=WIRED", "type=WIRELESS"},
				"virtual_network_override_enabled": {"type=WIRED", "type=WIRELESS"},
				"virtual_network_override_id":      {"type=WIRED", "type=WIRELESS"},
				"vlan":                             {"type=WIRED", "type=WIRELESS"},
				"vpn_interface":                    {"type=VPN"},
				"vpn_type":                         {"type=VPN"},
				"wifi_experience_average":          {"type=WIRELESS"},
				"wifi_experience_score":            {"type=WIRELESS"},
				"wifi_tx_attempts":                 {"type=WIRELESS"},
				"wifi_tx_retries_percentage":       {"type=WIRELESS"},
				"wired_rate_mbps":                  {"type=WIRED"},
				"wlanconf_id":                      {"type=WIRELESS"},
			},
			"FirewallPolicy": {
				"destination.app_category_ids":        {"destination.matching_target=APP_CATEGORY"},
				"destination.app_ids":                 {"destination.matching_target=APP"},
				"destination.iid":                     {"destination.matching_target=IID"},
				"destination.ip_group_id":             {"destination.matching_target=IP"},
				"destination.ips":                     {"destination.matching_target=IP"},
				"destination.match_opposite_iid":      {"destination.matching_target=IID"},
				"destination.match_opposite_ips":      {"destination.matching_target=IP"},
				"destination.match_opposite_networks": {"destination.matching_target=NETWORK"},
				"destination.match_opposite_ports":    {"destination.matching_target=ANY", "destination.matching_target=APP", "destination.matching_target=APP_CATEGORY", "destination.matching_target=IID", "destination.matching_target=IP", "destination.matching_target=NETWORK", "destination.matching_target=REGION", "destination.matching_target=WEB"},
				"destination.matching_target_type":    {"destination.matching_target=ANY", "destination.matching_target=APP", "destination.matching_target=APP_CATEGORY", "destination.matching_target=IID", "destination.matching_target=IP", "destination.matching_target=NETWORK", "destination.matching_target=REGION", "destination.matching_target=WEB"},
				"destination.network_ids":             {"destination.matching_target=NETWORK"},
				"destination.port":                    {"destination.matching_target=ANY", "destination.matching_target=APP", "destination.matching_target=APP_CATEGORY", "destination.matching_target=IID", "destination.matching_target=IP", "destination.matching_target=NETWORK", "destination.matching_target=REGION", "destination.matching_target=WEB"},
				"destination.port_group_id":           {"destination.matching_target=ANY", "destination.matching_target=APP", "destination.matching_target=APP_CATEGORY", "destination.matching_target=IID", "destination.matching_target=IP", "destination.matching_target=NETWORK", "destination.matching_target=REGION", "destination.matching_target=WEB"},
				"destination.port_matching_type":      {"destination.matching_target=ANY", "destination.matching_target=APP", "destination.matching_target=APP_CATEGORY", "destination.matching_target=IID", "destination.matching_target=IP", "destination.matching_target=NETWORK", "destination.matching_target=REGION", "destination.matching_target=WEB"},
				"destination.regions":                 {"destination.matching_target=REGION"},
				"destination.web_domains":             {"destination.matching_target=WEB"},
				"destination.web_group_id":            {"destination.matching_target=WEB"},
				"destination.web_matching_type":       {"destination.matching_target=WEB"},
				"destination.zone_id":                 {"destination.matching_target=ANY", "destination.matching_target=APP", "destination.matching_target=APP_CATEGORY", "destination.matching_target=IID", "destination.matching_target=IP", "destination.matching_target=NETWORK", "destination.matching_target=REGION", "destination.matching_target=WEB"},
				"source.client_macs":                  {"source.matching_target=CLIENT"},
				"source.iid":                          {"source.matching_target=IID"},
				"source.ip_group_id":                  {"source.matching_target=IP"},
				"source.ips":                          {"source.matching_target=IP"},
				"source.mac":                          {"source.matching_target=IID", "source.matching_target=IP", "source.matching_target=NETWORK"},
				"source.mac_group_id":                 {"source.matching_target=MAC"},
				"source.macs":                         {"source.matching_target=MAC"},
				"source.match_mac":                    {"source.matching_target=IID", "source.matching_target=IP", "source.matching_target=NETWORK"},
				"source.match_opposite_iid":           {"source.matching_target=IID"},
				"source.match_opposite_ips":           {"source.matching_target=IP"},
				"source.match_opposite_networks":      {"source.matching_target=NETWORK"},
				"source.match_opposite_ports":         {"source.matching_target=ANY", "source.matching_target=CLIENT", "source.matching_target=IID", "source.matching_target=IP", "source.matching_target=MAC", "source.matching_target=NETWORK", "source.matching_target=REGION", "source.matching_target=USER_IDENTITY", "source.matching_target=VPN_USER"},
				"source.matching_target_type":         {"source.matching_target=ANY", "source.matching_target=CLIENT", "source.matching_target=IID", "source.matching_target=IP", "source.matching_target=MAC", "source.matching_target=NETWORK", "source.matching_target=REGION", "source.matching_target=USER_IDENTITY", "source.matching_target=VPN_USER"},
				"source.network_ids":                  {"source.matching_target=NETWORK"},
				"source.port":                         {"source.matching_target=ANY", "source.matching_target=CLIENT", "source.matching_target=IID", "source.matching_target=IP", "source.matching_target=MAC", "source.matching_target=NETWORK", "source.matching_target=REGION", "source.matching_target=USER_IDENTITY", "source.matching_target=VPN_USER"},
				"source.port_group_id":                {"source.matching_target=ANY", "source.matching_target=CLIENT", "source.matching_target=IID", "source.matching_target=IP", "source.matching_target=MAC", "source.matching_target=NETWORK", "source.matching_target=REGION", "source.matching_target=USER_IDENTITY", "source.matching_target=VPN_USER"},
				"source.port_matching_type":           {"source.matching_target=ANY", "source.matching_target=CLIENT", "source.matching_target=IID", "source.matching_target=IP", "source.matching_target=MAC", "source.matching_target=NETWORK", "source.matching_target=REGION", "source.matching_target=USER_IDENTITY", "source.matching_target=VPN_USER"},
				"source.radius_user_ids":              {"source.matching_target=VPN_USER"},
				"source.regions":                      {"source.matching_target=REGION"},
				"source.ulp_user_group_ids":           {"source.matching_target=USER_IDENTITY"},
				"source.ulp_user_ids":                 {"source.matching_target=USER_IDENTITY"},
				"source.wireguard_user_ids":           {"source.matching_target=VPN_USER"},
				"source.zone_id":                      {"source.matching_target=ANY", "source.matching_target=CLIENT", "source.matching_target=IID", "source.matching_target=IP", "source.matching_target=MAC", "source.matching_target=NETWORK", "source.matching_target=REGION", "source.matching_target=USER_IDENTITY", "source.matching_target=VPN_USER"},
			},
		},
		ReadOnly:            map[string][]string{},
		SecretInClear:       map[string][]string{},
		ControllerPopulates: map[string]map[string][]string{},
		FieldOutcomes:       map[string]map[string]map[string]string{},
		ValidatedOn:         map[string]map[string][]string{},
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
		Branches: map[string][]string{
			"ClientInfo":     {"type=MATTER_THREAD", "type=TELEPORT", "type=VPN", "type=WIRED", "type=WIRELESS"},
			"FirewallPolicy": {"destination.matching_target=ANY", "destination.matching_target=APP", "destination.matching_target=APP_CATEGORY", "destination.matching_target=IID", "destination.matching_target=IP", "destination.matching_target=NETWORK", "destination.matching_target=REGION", "destination.matching_target=WEB", "source.matching_target=ANY", "source.matching_target=CLIENT", "source.matching_target=IID", "source.matching_target=IP", "source.matching_target=MAC", "source.matching_target=NETWORK", "source.matching_target=REGION", "source.matching_target=USER_IDENTITY", "source.matching_target=VPN_USER"},
		},
		AppliesWhen: map[string]map[string][]string{
			"ClientInfo": {
				"1x_identity":                    {"type=WIRED", "type=WIRELESS"},
				"ai_icon":                        {"type=MATTER_THREAD", "type=WIRED", "type=WIRELESS"},
				"anomalies":                      {"type=WIRED", "type=WIRELESS"},
				"ap_mac":                         {"type=WIRELESS"},
				"assigned_user":                  {"type=WIRED", "type=WIRELESS"},
				"assoc_time":                     {"type=MATTER_THREAD", "type=TELEPORT", "type=VPN", "type=WIRED", "type=WIRELESS"},
				"authorized":                     {"type=WIRED", "type=WIRELESS"},
				"average_rssi":                   {"type=MATTER_THREAD"},
				"blocked":                        {"type=WIRED", "type=WIRELESS"},
				"bssid":                          {"type=WIRELESS"},
				"ccq":                            {"type=WIRELESS"},
				"channel":                        {"type=MATTER_THREAD", "type=WIRELESS"},
				"channel_width":                  {"type=WIRELESS"},
				"detailed_states":                {"type=WIRED", "type=WIRELESS"},
				"device_supervisor":              {"type=WIRED", "type=WIRELESS"},
				"device_type_id":                 {"type=MATTER_THREAD"},
				"dhcpend_time":                   {"type=WIRED", "type=WIRELESS"},
				"display_name":                   {"type=MATTER_THREAD", "type=TELEPORT", "type=VPN", "type=WIRED", "type=WIRELESS"},
				"eagerly_discovered":             {"type=WIRELESS"},
				"essid":                          {"type=WIRELESS"},
				"external_client_id":             {"type=TELEPORT"},
				"fingerprint":                    {"type=WIRED", "type=WIRELESS"},
				"first_seen":                     {"type=MATTER_THREAD", "type=WIRED", "type=WIRELESS"},
				"fixed_ap_enabled":               {"type=WIRELESS"},
				"fixed_ap_mac":                   {"type=WIRELESS"},
				"fixed_ip":                       {"type=WIRED", "type=WIRELESS"},
				"graceful_shutdown_triggered_at": {"type=WIRED", "type=WIRELESS"},
				"gw_mac":                         {"type=WIRED", "type=WIRELESS"},
				"hostname":                       {"type=WIRED", "type=WIRELESS"},
				"id":                             {"type=MATTER_THREAD", "type=TELEPORT", "type=VPN", "type=WIRED", "type=WIRELESS"},
				"idletime":                       {"type=WIRED", "type=WIRELESS"},
				"ip":                             {"type=MATTER_THREAD", "type=TELEPORT", "type=VPN", "type=WIRED", "type=WIRELESS"},
				"ipv4_lease_expiration_timestamp_seconds": {"type=WIRED", "type=WIRELESS"},
				"ipv6_address":                     {"type=MATTER_THREAD", "type=TELEPORT", "type=VPN", "type=WIRED", "type=WIRELESS"},
				"is_allowed_in_visual_programming": {"type=WIRED", "type=WIRELESS"},
				"is_guest":                         {"type=WIRED", "type=WIRELESS"},
				"is_mlo":                           {"type=WIRELESS"},
				"is_wired":                         {"type=WIRED", "type=WIRELESS"},
				"last_connection_network_id":       {"type=WIRED", "type=WIRELESS"},
				"last_connection_network_name":     {"type=WIRED", "type=WIRELESS"},
				"last_ip":                          {"type=WIRED", "type=WIRELESS"},
				"last_ipv6":                        {"type=WIRED", "type=WIRELESS"},
				"last_radio":                       {"type=WIRELESS"},
				"last_rssi":                        {"type=MATTER_THREAD"},
				"last_seen":                        {"type=MATTER_THREAD", "type=TELEPORT", "type=VPN", "type=WIRED", "type=WIRELESS"},
				"last_uplink_mac":                  {"type=WIRED", "type=WIRELESS"},
				"last_uplink_name":                 {"type=WIRED", "type=WIRELESS"},
				"last_uplink_remote_port":          {"type=WIRED"},
				"last_uplink_remote_unit_id":       {"type=WIRED"},
				"latest_assoc_time":                {"type=WIRED", "type=WIRELESS"},
				"local_dns_record":                 {"type=WIRED", "type=WIRELESS"},
				"local_dns_record_enabled":         {"type=WIRED", "type=WIRELESS"},
				"mac":                              {"type=WIRED", "type=WIRELESS"},
				"matter":                           {"type=MATTER_THREAD", "type=WIRED", "type=WIRELESS"},
				"mimo":                             {"type=WIRELESS"},
				"mld_mac":                          {"type=WIRELESS"},
				"mlo_details":                      {"type=WIRELESS"},
				"model_name":                       {"type=MATTER_THREAD", "type=TELEPORT", "type=VPN", "type=WIRED", "type=WIRELESS"},
				"name":                             {"type=MATTER_THREAD", "type=TELEPORT", "type=VPN", "type=WIRED", "type=WIRELESS"},
				"network_id":                       {"type=MATTER_THREAD", "type=TELEPORT", "type=VPN", "type=WIRED", "type=WIRELESS"},
				"network_members_group_ids":        {"type=MATTER_THREAD", "type=TELEPORT", "type=VPN", "type=WIRED", "type=WIRELESS"},
				"network_name":                     {"type=MATTER_THREAD", "type=TELEPORT", "type=VPN", "type=WIRED", "type=WIRELESS"},
				"noise":                            {"type=WIRELESS"},
				"note":                             {"type=WIRED", "type=WIRELESS"},
				"noted":                            {"type=WIRED", "type=WIRELESS"},
				"oui":                              {"type=WIRED", "type=WIRELESS"},
				"peer_id":                          {"type=VPN"},
				"powersave_enabled":                {"type=WIRELESS"},
				"radio":                            {"type=WIRELESS"},
				"radio_name":                       {"type=WIRELESS"},
				"radio_proto":                      {"type=WIRELESS"},
				"rate_imbalance":                   {"type=WIRELESS"},
				"remote_ip":                        {"type=VPN"},
				"roam_count":                       {"type=WIRELESS"},
				"rssi":                             {"type=WIRELESS"},
				"rx_bytes":                         {"type=MATTER_THREAD", "type=TELEPORT", "type=VPN", "type=WIRED", "type=WIRELESS"},
				"rx_bytes-r":                       {"type=MATTER_THREAD", "type=TELEPORT", "type=VPN", "type=WIRED", "type=WIRELESS"},
				"rx_packets":                       {"type=MATTER_THREAD", "type=TELEPORT", "type=VPN", "type=WIRED", "type=WIRELESS"},
				"rx_rate":                          {"type=WIRED", "type=WIRELESS"},
				"signal":                           {"type=MATTER_THREAD", "type=WIRELESS"},
				"status":                           {"type=MATTER_THREAD", "type=TELEPORT", "type=VPN", "type=WIRED", "type=WIRELESS"},
				"sw_port":                          {"type=WIRED"},
				"sw_port_unit_id":                  {"type=WIRED"},
				"tags":                             {"type=WIRED", "type=WIRELESS"},
				"token_id":                         {"type=TELEPORT"},
				"tx_bytes":                         {"type=MATTER_THREAD", "type=TELEPORT", "type=VPN", "type=WIRED", "type=WIRELESS"},
				"tx_bytes-r":                       {"type=MATTER_THREAD", "type=TELEPORT", "type=VPN", "type=WIRED", "type=WIRELESS"},
				"tx_mcs_index":                     {"type=WIRELESS"},
				"tx_packets":                       {"type=MATTER_THREAD", "type=TELEPORT", "type=VPN", "type=WIRED", "type=WIRELESS"},
				"tx_rate":                          {"type=WIRED", "type=WIRELESS"},
				"unifi_device":                     {"type=WIRED", "type=WIRELESS"},
				"unifi_device_info":                {"type=WIRED", "type=WIRELESS"},
				"uplink_confident":                 {"type=MATTER_THREAD"},
				"uplink_id":                        {"type=MATTER_THREAD"},
				"uplink_mac":                       {"type=WIRED", "type=WIRELESS"},
				"uplink_name":                      {"type=MATTER_THREAD"},
				"uplink_tbr_mac":                   {"type=MATTER_THREAD"},
				"uplink_tbr_name":                  {"type=MATTER_THREAD"},
				"ups_device":                       {"type=WIRED", "type=WIRELESS"},
				"uptime":                           {"type=MATTER_THREAD", "type=TELEPORT", "type=VPN", "type=WIRED", "type=WIRELESS"},
				"usage_bytes":                      {"type=WIRED", "type=WIRELESS"},
				"use_fixedip":                      {"type=WIRED", "type=WIRELESS"},
				"user_id":                          {"type=WIRED", "type=WIRELESS"},
				"usergroup_id":                     {"type=WIRED", "type=WIRELESS"},
				"virtual_network_override_enabled": {"type=WIRED", "type=WIRELESS"},
				"virtual_network_override_id":      {"type=WIRED", "type=WIRELESS"},
				"vlan":                             {"type=WIRED", "type=WIRELESS"},
				"vpn_interface":                    {"type=VPN"},
				"vpn_type":                         {"type=VPN"},
				"wifi_experience_average":          {"type=WIRELESS"},
				"wifi_experience_score":            {"type=WIRELESS"},
				"wifi_tx_attempts":                 {"type=WIRELESS"},
				"wifi_tx_retries_percentage":       {"type=WIRELESS"},
				"wired_rate_mbps":                  {"type=WIRED"},
				"wlanconf_id":                      {"type=WIRELESS"},
			},
			"FirewallPolicy": {
				"destination.app_category_ids":        {"destination.matching_target=APP_CATEGORY"},
				"destination.app_ids":                 {"destination.matching_target=APP"},
				"destination.iid":                     {"destination.matching_target=IID"},
				"destination.ip_group_id":             {"destination.matching_target=IP"},
				"destination.ips":                     {"destination.matching_target=IP"},
				"destination.match_opposite_iid":      {"destination.matching_target=IID"},
				"destination.match_opposite_ips":      {"destination.matching_target=IP"},
				"destination.match_opposite_networks": {"destination.matching_target=NETWORK"},
				"destination.match_opposite_ports":    {"destination.matching_target=ANY", "destination.matching_target=APP", "destination.matching_target=APP_CATEGORY", "destination.matching_target=IID", "destination.matching_target=IP", "destination.matching_target=NETWORK", "destination.matching_target=REGION", "destination.matching_target=WEB"},
				"destination.matching_target_type":    {"destination.matching_target=ANY", "destination.matching_target=APP", "destination.matching_target=APP_CATEGORY", "destination.matching_target=IID", "destination.matching_target=IP", "destination.matching_target=NETWORK", "destination.matching_target=REGION", "destination.matching_target=WEB"},
				"destination.network_ids":             {"destination.matching_target=NETWORK"},
				"destination.port":                    {"destination.matching_target=ANY", "destination.matching_target=APP", "destination.matching_target=APP_CATEGORY", "destination.matching_target=IID", "destination.matching_target=IP", "destination.matching_target=NETWORK", "destination.matching_target=REGION", "destination.matching_target=WEB"},
				"destination.port_group_id":           {"destination.matching_target=ANY", "destination.matching_target=APP", "destination.matching_target=APP_CATEGORY", "destination.matching_target=IID", "destination.matching_target=IP", "destination.matching_target=NETWORK", "destination.matching_target=REGION", "destination.matching_target=WEB"},
				"destination.port_matching_type":      {"destination.matching_target=ANY", "destination.matching_target=APP", "destination.matching_target=APP_CATEGORY", "destination.matching_target=IID", "destination.matching_target=IP", "destination.matching_target=NETWORK", "destination.matching_target=REGION", "destination.matching_target=WEB"},
				"destination.regions":                 {"destination.matching_target=REGION"},
				"destination.web_domains":             {"destination.matching_target=WEB"},
				"destination.web_group_id":            {"destination.matching_target=WEB"},
				"destination.web_matching_type":       {"destination.matching_target=WEB"},
				"destination.zone_id":                 {"destination.matching_target=ANY", "destination.matching_target=APP", "destination.matching_target=APP_CATEGORY", "destination.matching_target=IID", "destination.matching_target=IP", "destination.matching_target=NETWORK", "destination.matching_target=REGION", "destination.matching_target=WEB"},
				"source.client_macs":                  {"source.matching_target=CLIENT"},
				"source.iid":                          {"source.matching_target=IID"},
				"source.ip_group_id":                  {"source.matching_target=IP"},
				"source.ips":                          {"source.matching_target=IP"},
				"source.mac":                          {"source.matching_target=IID", "source.matching_target=IP", "source.matching_target=NETWORK"},
				"source.mac_group_id":                 {"source.matching_target=MAC"},
				"source.macs":                         {"source.matching_target=MAC"},
				"source.match_mac":                    {"source.matching_target=IID", "source.matching_target=IP", "source.matching_target=NETWORK"},
				"source.match_opposite_iid":           {"source.matching_target=IID"},
				"source.match_opposite_ips":           {"source.matching_target=IP"},
				"source.match_opposite_networks":      {"source.matching_target=NETWORK"},
				"source.match_opposite_ports":         {"source.matching_target=ANY", "source.matching_target=CLIENT", "source.matching_target=IID", "source.matching_target=IP", "source.matching_target=MAC", "source.matching_target=NETWORK", "source.matching_target=REGION", "source.matching_target=USER_IDENTITY", "source.matching_target=VPN_USER"},
				"source.matching_target_type":         {"source.matching_target=ANY", "source.matching_target=CLIENT", "source.matching_target=IID", "source.matching_target=IP", "source.matching_target=MAC", "source.matching_target=NETWORK", "source.matching_target=REGION", "source.matching_target=USER_IDENTITY", "source.matching_target=VPN_USER"},
				"source.network_ids":                  {"source.matching_target=NETWORK"},
				"source.port":                         {"source.matching_target=ANY", "source.matching_target=CLIENT", "source.matching_target=IID", "source.matching_target=IP", "source.matching_target=MAC", "source.matching_target=NETWORK", "source.matching_target=REGION", "source.matching_target=USER_IDENTITY", "source.matching_target=VPN_USER"},
				"source.port_group_id":                {"source.matching_target=ANY", "source.matching_target=CLIENT", "source.matching_target=IID", "source.matching_target=IP", "source.matching_target=MAC", "source.matching_target=NETWORK", "source.matching_target=REGION", "source.matching_target=USER_IDENTITY", "source.matching_target=VPN_USER"},
				"source.port_matching_type":           {"source.matching_target=ANY", "source.matching_target=CLIENT", "source.matching_target=IID", "source.matching_target=IP", "source.matching_target=MAC", "source.matching_target=NETWORK", "source.matching_target=REGION", "source.matching_target=USER_IDENTITY", "source.matching_target=VPN_USER"},
				"source.radius_user_ids":              {"source.matching_target=VPN_USER"},
				"source.regions":                      {"source.matching_target=REGION"},
				"source.ulp_user_group_ids":           {"source.matching_target=USER_IDENTITY"},
				"source.ulp_user_ids":                 {"source.matching_target=USER_IDENTITY"},
				"source.wireguard_user_ids":           {"source.matching_target=VPN_USER"},
				"source.zone_id":                      {"source.matching_target=ANY", "source.matching_target=CLIENT", "source.matching_target=IID", "source.matching_target=IP", "source.matching_target=MAC", "source.matching_target=NETWORK", "source.matching_target=REGION", "source.matching_target=USER_IDENTITY", "source.matching_target=VPN_USER"},
			},
		},
		ReadOnly:            map[string][]string{},
		SecretInClear:       map[string][]string{},
		ControllerPopulates: map[string]map[string][]string{},
		FieldOutcomes:       map[string]map[string]map[string]string{},
		ValidatedOn:         map[string]map[string][]string{},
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
