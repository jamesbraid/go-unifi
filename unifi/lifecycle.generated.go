// Code generated from ace.jar fields *.json files
// DO NOT EDIT.

package unifi

// Lifecycle names the UniFi Network releases that carry a field. Since is the
// first release that has it and Until the first that no longer does; empty
// means the field reaches that end of the range the SDK serves.
type Lifecycle struct {
	Since string
	Until string
}

// FieldLifecycle lists, per generated type, every field that the oldest and
// newest controllers this SDK serves do not both define, keyed by wire path
// (nested fields joined with "."). The empty path is the type itself, for a
// resource one release lacks entirely. A field absent from this table exists
// on every release in range.
var FieldLifecycle = map[string]map[string]Lifecycle{
	"ClientInfo": {
		"ai_icon":            {Since: "11.0.104", Until: ""},
		"average_rssi":       {Since: "11.0.104", Until: ""},
		"device_supervisor":  {Since: "11.0.104", Until: ""},
		"device_type_id":     {Since: "11.0.104", Until: ""},
		"external_client_id": {Since: "11.0.104", Until: ""},
		"last_rssi":          {Since: "11.0.104", Until: ""},
		"matter":             {Since: "11.0.104", Until: ""},
		"token_id":           {Since: "11.0.104", Until: ""},
		"uplink_confident":   {Since: "11.0.104", Until: ""},
		"uplink_id":          {Since: "11.0.104", Until: ""},
		"uplink_name":        {Since: "11.0.104", Until: ""},
		"uplink_tbr_mac":     {Since: "11.0.104", Until: ""},
		"uplink_tbr_name":    {Since: "11.0.104", Until: ""},
	},
	"Device": {
		"alarm_relay_config":               {Since: "11.0.104", Until: ""},
		"vbms_override.rated_voltage":      {Since: "11.0.104", Until: ""},
		"vbms_override.self_test_interval": {Since: "11.0.104", Until: ""},
	},
	"FirewallPolicy": {
		"report_flow":           {Since: "11.0.104", Until: ""},
		"report_flow_supported": {Since: "11.0.104", Until: ""},
	},
	"Nat": {
		"destination_filter.address_matching_type": {Since: "11.0.104", Until: ""},
		"source_filter.address_matching_type":      {Since: "11.0.104", Until: ""},
	},
	"Network": {
		"wan_ipip_ipv6_gateway":    {Since: "11.0.104", Until: ""},
		"wan_ipip_ipv6_identifier": {Since: "11.0.104", Until: ""},
		"wan_ipip_username":        {Since: "11.0.104", Until: ""},
		"x_wan_ipip_password":      {Since: "11.0.104", Until: ""},
	},
	"SettingLte": {
		"": {Since: "11.0.104", Until: ""},
	},
	"WLANGroup": {
		"": {Since: "", Until: "11.0.104"},
	},
	"WireGuardPeer": {
		"legacy_id": {Since: "11.0.104", Until: ""},
	},
}
