// Code generated from the controller schema in the capture lock
// DO NOT EDIT.

package unifi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/ubiquiti-community/go-unifi/unifi/types"
)

type OSPFRouter struct {
	ID     string `json:"_id,omitempty"`
	SiteID string `json:"site_id,omitempty"`

	Hidden   bool   `json:"attr_hidden,omitempty"`
	HiddenID string `json:"attr_hidden_id,omitempty"`
	NoDelete bool   `json:"attr_no_delete,omitempty"`
	NoEdit   bool   `json:"attr_no_edit,omitempty"`

	AnnounceDefaultRoute                  bool                   `json:"announce_default_route"`
	Areas                                 []OSPFRouterAreas      `json:"areas,omitempty"`
	DeviceMAC                             string                 `json:"device_mac,omitempty"`
	Enabled                               bool                   `json:"enabled"`
	Interfaces                            []OSPFRouterInterfaces `json:"interfaces,omitempty"`
	RedistributeBgpRoutes                 bool                   `json:"redistribute_bgp_routes"`
	RedistributeBgpRoutesMetricType       string                 `json:"redistribute_bgp_routes_metric_type,omitempty"` // e1|e2
	RedistributeConnectedRoutes           bool                   `json:"redistribute_connected_routes"`
	RedistributeConnectedRoutesMetricType string                 `json:"redistribute_connected_routes_metric_type,omitempty"` // e1|e2
	RedistributeStaticRoutes              bool                   `json:"redistribute_static_routes"`
	RedistributeStaticRoutesMetricType    string                 `json:"redistribute_static_routes_metric_type,omitempty"` // e1|e2
	RouterID                              string                 `json:"router_id"`
}

func (dst *OSPFRouter) UnmarshalJSON(b []byte) error {
	type Alias OSPFRouter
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

type OSPFRouterAreas struct {
	AreaID     string   `json:"area_id,omitempty"`
	AreaType   string   `json:"area_type,omitempty"` // normal|nssa|stub
	Name       string   `json:"name,omitempty"`
	NetworkIDs []string `json:"network_ids,omitempty"`
}

func (dst *OSPFRouterAreas) UnmarshalJSON(b []byte) error {
	type Alias OSPFRouterAreas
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

type OSPFRouterInterfaces struct {
	AuthenticationType         string                            `json:"authentication_type,omitempty"` // off
	Cost                       *int64                            `json:"cost,omitempty"`
	DeadInterval               *int64                            `json:"dead_interval,omitempty"`
	HelloInterval              *int64                            `json:"hello_interval,omitempty"`
	Md5AuthenticationKeys      []OSPFRouterMd5AuthenticationKeys `json:"md5_authentication_keys,omitempty"`
	NetworkID                  string                            `json:"network_id,omitempty"`
	PassiveInterface           bool                              `json:"passive_interface"`
	PlainTextAuthenticationKey string                            `json:"plain_text_authentication_key,omitempty"`
	Priority                   *int64                            `json:"priority,omitempty"`
}

func (dst *OSPFRouterInterfaces) UnmarshalJSON(b []byte) error {
	type Alias OSPFRouterInterfaces
	aux := &struct {
		Cost          *types.Number `json:"cost"`
		DeadInterval  *types.Number `json:"dead_interval"`
		HelloInterval *types.Number `json:"hello_interval"`
		Priority      *types.Number `json:"priority"`

		*Alias
	}{
		Alias: (*Alias)(dst),
	}

	err := json.Unmarshal(b, &aux)
	if err != nil {
		return fmt.Errorf("unable to unmarshal alias: %w", err)
	}
	if aux.Cost != nil {
		if val, err := aux.Cost.Int64(); err == nil {
			dst.Cost = &val
		} else if string(*aux.Cost) == "" {
			var zero int64
			dst.Cost = &zero
		}
	}
	if aux.DeadInterval != nil {
		if val, err := aux.DeadInterval.Int64(); err == nil {
			dst.DeadInterval = &val
		} else if string(*aux.DeadInterval) == "" {
			var zero int64
			dst.DeadInterval = &zero
		}
	}
	if aux.HelloInterval != nil {
		if val, err := aux.HelloInterval.Int64(); err == nil {
			dst.HelloInterval = &val
		} else if string(*aux.HelloInterval) == "" {
			var zero int64
			dst.HelloInterval = &zero
		}
	}
	if aux.Priority != nil {
		if val, err := aux.Priority.Int64(); err == nil {
			dst.Priority = &val
		} else if string(*aux.Priority) == "" {
			var zero int64
			dst.Priority = &zero
		}
	}

	return nil
}

type OSPFRouterMd5AuthenticationKeys struct {
	ID  *int64 `json:"id,omitempty"`
	Key string `json:"key,omitempty"`
}

func (dst *OSPFRouterMd5AuthenticationKeys) UnmarshalJSON(b []byte) error {
	type Alias OSPFRouterMd5AuthenticationKeys
	aux := &struct {
		ID *types.Number `json:"id"`

		*Alias
	}{
		Alias: (*Alias)(dst),
	}

	err := json.Unmarshal(b, &aux)
	if err != nil {
		return fmt.Errorf("unable to unmarshal alias: %w", err)
	}
	if aux.ID != nil {
		if val, err := aux.ID.Int64(); err == nil {
			dst.ID = &val
		} else if string(*aux.ID) == "" {
			var zero int64
			dst.ID = &zero
		}
	}

	return nil
}

func (c *ApiClient) ListOSPFRouter(ctx context.Context, site string) ([]OSPFRouter, error) {
	return bareList[OSPFRouter](ctx, c, fmt.Sprintf("v2/api/site/%s/ospf/router", site))
}

func (c *ApiClient) GetOSPFRouter(ctx context.Context, site string, id string) (*OSPFRouter, error) {
	stored, err := c.ListOSPFRouter(ctx, site)
	if err != nil {
		return nil, err
	}
	return findByID(stored, id, func(v *OSPFRouter) string { return v.ID })
}

func (c *ApiClient) DeleteOSPFRouter(ctx context.Context, site string, id string) error {
	return deleteResource(ctx, c, fmt.Sprintf("v2/api/site/%s/ospf/router/%s", site, id))
}

func (c *ApiClient) CreateOSPFRouter(ctx context.Context, site string, d *OSPFRouter) (*OSPFRouter, error) {
	return bareOne[OSPFRouter](ctx, c, http.MethodPost, fmt.Sprintf("v2/api/site/%s/ospf/router", site), d)
}

// UpdateOSPFRouterFields writes only the named wire fields and leaves
// the rest of the stored object untouched. Use it when the caller models some
// of the object rather than all of it: an unnamed field keeps its stored
// value, where a full write would assert this struct's zero value for it.
// See maskedBody for how the named fields become the request body.
func (c *ApiClient) UpdateOSPFRouterFields(ctx context.Context, site string, d *OSPFRouter, fields ...string) (*OSPFRouter, error) {
	return bareMasked(ctx, c, fmt.Sprintf("v2/api/site/%s/ospf/router", site), fmt.Sprintf("v2/api/site/%s/ospf/router/%s", site, d.ID), d.ID, d, fields)
}

func (c *ApiClient) UpdateOSPFRouter(ctx context.Context, site string, d *OSPFRouter) (*OSPFRouter, error) {
	return bareOne[OSPFRouter](ctx, c, http.MethodPut, fmt.Sprintf("v2/api/site/%s/ospf/router/%s", site, d.ID), d)
}
