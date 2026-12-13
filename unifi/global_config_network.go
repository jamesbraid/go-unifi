package unifi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

// The site's global network configuration is one object at one path: the
// controller declares a GET that returns it and a PUT that replaces it, and
// nothing else. There is no list, id, create or delete.

func globalConfigNetworkPath(site string) string {
	return fmt.Sprintf("v2/api/site/%s/global/config/network", site)
}

// GetGlobalConfigNetwork reads the site's global network configuration.
func (c *ApiClient) GetGlobalConfigNetwork(ctx context.Context, site string) (*GlobalConfigNetwork, error) {
	return bareOne[GlobalConfigNetwork](ctx, c, http.MethodGet, globalConfigNetworkPath(site), nil)
}

// UpdateGlobalConfigNetwork replaces the site's global network configuration
// with d. Every field d leaves at its zero value is written as that value;
// use UpdateGlobalConfigNetworkFields to change only some.
func (c *ApiClient) UpdateGlobalConfigNetwork(ctx context.Context, site string, d *GlobalConfigNetwork) (*GlobalConfigNetwork, error) {
	return bareOne[GlobalConfigNetwork](ctx, c, http.MethodPut, globalConfigNetworkPath(site), d)
}

// UpdateGlobalConfigNetworkFields writes only the named wire fields of the
// site's global network configuration and leaves the rest as stored.
//
// The only write replaces the whole object, so the mask is applied to the
// object as stored and the result written back; see overlayMasked.
func (c *ApiClient) UpdateGlobalConfigNetworkFields(
	ctx context.Context,
	site string,
	d *GlobalConfigNetwork,
	fields ...string,
) (*GlobalConfigNetwork, error) {
	masked, err := maskedBody(d, fields)
	if err != nil {
		return nil, err
	}
	var stored json.RawMessage
	if err := c.do(ctx, http.MethodGet, globalConfigNetworkPath(site), nil, &stored); err != nil {
		return nil, err
	}
	merged, err := overlayMasked(stored, masked)
	if err != nil {
		return nil, err
	}
	return bareOne[GlobalConfigNetwork](ctx, c, http.MethodPut, globalConfigNetworkPath(site), merged)
}
