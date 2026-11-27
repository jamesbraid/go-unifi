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
	"Device": {
		"alarm_relay_config":               {Since: "11.0.104", Until: ""},
		"vbms_override.rated_voltage":      {Since: "11.0.104", Until: ""},
		"vbms_override.self_test_interval": {Since: "11.0.104", Until: ""},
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
}
