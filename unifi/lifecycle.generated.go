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
		"ai_icon":            {Since: "11.1.61", Until: ""},
		"average_rssi":       {Since: "11.1.61", Until: ""},
		"device_supervisor":  {Since: "11.1.61", Until: ""},
		"device_type_id":     {Since: "11.1.61", Until: ""},
		"external_client_id": {Since: "11.1.61", Until: ""},
		"guest_details":      {Since: "11.1.61", Until: ""},
		"last_rssi":          {Since: "11.1.61", Until: ""},
		"matter":             {Since: "11.1.61", Until: ""},
		"shared_usage_bytes": {Since: "11.1.61", Until: ""},
		"support_wol":        {Since: "11.1.61", Until: ""},
		"token_id":           {Since: "11.1.61", Until: ""},
		"traffic_shares":     {Since: "11.1.61", Until: ""},
		"uplink_confident":   {Since: "11.1.61", Until: ""},
		"uplink_id":          {Since: "11.1.61", Until: ""},
		"uplink_name":        {Since: "11.1.61", Until: ""},
		"uplink_tbr_mac":     {Since: "11.1.61", Until: ""},
		"uplink_tbr_name":    {Since: "11.1.61", Until: ""},
		"wan_usage_bytes":    {Since: "11.1.61", Until: ""},
	},
	"ContentFiltering": {
		"cloud_template.order": {Since: "11.1.61", Until: ""},
	},
	"DNSRecord": {
		"cloud_template.order": {Since: "11.1.61", Until: ""},
	},
	"Device": {
		"alarm_relay_config":                               {Since: "11.1.61", Until: ""},
		"port_overrides.dot1x_identity_scope":              {Since: "11.1.61", Until: ""},
		"port_overrides.dot1x_identity_ulp_user_group_ids": {Since: "11.1.61", Until: ""},
		"port_overrides.dot1x_identity_ulp_user_ids":       {Since: "11.1.61", Until: ""},
		"usb_enabled":                      {Since: "11.1.61", Until: ""},
		"usb_over_ip_client_mac":           {Since: "11.1.61", Until: ""},
		"vbms_override.rated_voltage":      {Since: "11.1.61", Until: ""},
		"vbms_override.self_test_interval": {Since: "11.1.61", Until: ""},
	},
	"FirewallPolicy": {
		"cloud_template.order":     {Since: "11.1.61", Until: ""},
		"report_flow":              {Since: "11.1.61", Until: ""},
		"report_flow_supported":    {Since: "11.1.61", Until: ""},
		"source.web_domains":       {Since: "11.1.61", Until: ""},
		"source.web_group_id":      {Since: "11.1.61", Until: ""},
		"source.web_matching_type": {Since: "11.1.61", Until: ""},
	},
	"FirewallZone": {
		"cloud_template.order": {Since: "11.1.61", Until: ""},
	},
	"Nat": {
		"destination_filter.address_matching_type": {Since: "11.1.61", Until: ""},
		"source_filter.address_matching_type":      {Since: "11.1.61", Until: ""},
	},
	"Network": {
		"lte_lan_enabled_devices":  {Since: "11.1.61", Until: ""},
		"tagged_networkconf_ids":   {Since: "11.1.61", Until: ""},
		"wan_ipip_ipv6_gateway":    {Since: "11.1.61", Until: ""},
		"wan_ipip_ipv6_identifier": {Since: "11.1.61", Until: ""},
		"wan_ipip_username":        {Since: "11.1.61", Until: ""},
		"wan_vlan_networkconf_id":  {Since: "11.1.61", Until: ""},
		"x_wan_ipip_password":      {Since: "11.1.61", Until: ""},
	},
	"PortProfile": {
		"dot1x_identity_scope":              {Since: "11.1.61", Until: ""},
		"dot1x_identity_ulp_user_group_ids": {Since: "11.1.61", Until: ""},
		"dot1x_identity_ulp_user_ids":       {Since: "11.1.61", Until: ""},
	},
	"SettingGlobalSwitch": {
		"port_automation_identification_wait_minutes": {Since: "11.1.61", Until: ""},
	},
	"SettingGuestAccess": {
		"data_limit_slowdown_enabled":                {Since: "11.1.61", Until: ""},
		"external_authorization_custom_fields":       {Since: "11.1.61", Until: ""},
		"external_authorization_enabled":             {Since: "11.1.61", Until: ""},
		"external_authorization_first_name_enabled":  {Since: "11.1.61", Until: ""},
		"external_authorization_last_name_enabled":   {Since: "11.1.61", Until: ""},
		"external_authorization_room_number_enabled": {Since: "11.1.61", Until: ""},
		"external_authorization_timeout_message":     {Since: "11.1.61", Until: ""},
		"external_authorization_timeout_seconds":     {Since: "11.1.61", Until: ""},
		"guest_data_webhook_consent_required":        {Since: "11.1.61", Until: ""},
		"guest_data_webhook_enabled":                 {Since: "11.1.61", Until: ""},
		"guest_data_webhook_signing_enabled":         {Since: "11.1.61", Until: ""},
		"personal_wifi_password_change_enabled":      {Since: "11.1.61", Until: ""},
		"personal_wifi_password_enabled":             {Since: "11.1.61", Until: ""},
		"personal_wifi_password_isolate_guests":      {Since: "11.1.61", Until: ""},
		"personal_wifi_password_network_id":          {Since: "11.1.61", Until: ""},
		"personal_wifi_password_webhook_enabled":     {Since: "11.1.61", Until: ""},
		"personal_wifi_password_wlan_id":             {Since: "11.1.61", Until: ""},
		"portal_customized_collect_email_enabled":    {Since: "11.1.61", Until: ""},
		"portal_customized_marketing_opt_in_enabled": {Since: "11.1.61", Until: ""},
		"portal_customized_powered_by_enabled":       {Since: "11.1.61", Until: ""},
		"walled_garden_link_enabled":                 {Since: "11.1.61", Until: ""},
		"walled_garden_link_text":                    {Since: "11.1.61", Until: ""},
		"walled_garden_link_url":                     {Since: "11.1.61", Until: ""},
		"x_external_authorization_secret":            {Since: "11.1.61", Until: ""},
		"x_external_authorization_url":               {Since: "11.1.61", Until: ""},
		"x_guest_data_webhook_secret":                {Since: "11.1.61", Until: ""},
		"x_guest_data_webhook_url":                   {Since: "11.1.61", Until: ""},
	},
	"TrafficRoute": {
		"cloud_template.order": {Since: "11.1.61", Until: ""},
	},
	"WLANGroup": {
		"": {Since: "", Until: "11.1.61"},
	},
	"WireGuardPeer": {
		"legacy_id": {Since: "11.1.61", Until: ""},
	},
}
