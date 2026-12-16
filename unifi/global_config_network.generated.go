// Code generated from the controller schema in the capture lock
// DO NOT EDIT.

package unifi

import (
	"encoding/json"
	"fmt"
)

type GlobalConfigNetwork struct {
	ID     string `json:"_id,omitempty"`
	SiteID string `json:"site_id,omitempty"`

	Hidden   bool   `json:"attr_hidden,omitempty"`
	HiddenID string `json:"attr_hidden_id,omitempty"`
	NoDelete bool   `json:"attr_no_delete,omitempty"`
	NoEdit   bool   `json:"attr_no_edit,omitempty"`

	DefaultSecurityPosture             string                                   `json:"default_security_posture,omitempty"`
	FloodUnknownMulticastForNetworkIDs []string                                 `json:"flood_unknown_multicast_for_network_ids,omitempty"`
	IGMPFastleaveForNetworkIDs         []string                                 `json:"igmp_fastleave_for_network_ids,omitempty"`
	IGMPQuerierSwitches                []GlobalConfigNetworkIGMPQuerierSwitches `json:"igmp_querier_switches,omitempty"`
	IGMPSnoopingFor                    string                                   `json:"igmp_snooping_for,omitempty"`
	IGMPSnoopingForNetworkIDs          []string                                 `json:"igmp_snooping_for_network_ids,omitempty"`
	IPV6PDInterfaces                   []GlobalConfigNetworkIPV6PDInterfaces    `json:"ipv6_pd_interfaces,omitempty"`
	MdnsEnabledFor                     string                                   `json:"mdns_enabled_for,omitempty"` // all|none|some
	MdnsEnabledForNetworkIDs           []string                                 `json:"mdns_enabled_for_network_ids,omitempty"`
}

func (dst *GlobalConfigNetwork) UnmarshalJSON(b []byte) error {
	type Alias GlobalConfigNetwork
	aux := &struct {
		*Alias
	}{
		Alias: (*Alias)(dst),
	}

	err := json.Unmarshal(b, &aux)
	if err != nil {
		return fmt.Errorf("unable to unmarshal alias: %w", err)
	}

	return nil
}

type GlobalConfigNetworkIGMPQuerierSwitches struct {
	MAC            string `json:"mac,omitempty"`
	NetworkID      string `json:"network_id,omitempty"`
	QuerierAddress string `json:"querier_address,omitempty"`
}

func (dst *GlobalConfigNetworkIGMPQuerierSwitches) UnmarshalJSON(b []byte) error {
	type Alias GlobalConfigNetworkIGMPQuerierSwitches
	aux := &struct {
		*Alias
	}{
		Alias: (*Alias)(dst),
	}

	err := json.Unmarshal(b, &aux)
	if err != nil {
		return fmt.Errorf("unable to unmarshal alias: %w", err)
	}

	return nil
}

type GlobalConfigNetworkIPV6PDInterfaces struct {
	WANID           string `json:"wan_id,omitempty"`
	WANNetworkGroup string `json:"wan_networkgroup,omitempty"`
}

func (dst *GlobalConfigNetworkIPV6PDInterfaces) UnmarshalJSON(b []byte) error {
	type Alias GlobalConfigNetworkIPV6PDInterfaces
	aux := &struct {
		*Alias
	}{
		Alias: (*Alias)(dst),
	}

	err := json.Unmarshal(b, &aux)
	if err != nil {
		return fmt.Errorf("unable to unmarshal alias: %w", err)
	}

	return nil
}
