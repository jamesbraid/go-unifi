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

type DNSRecord struct {
	ID     string `json:"_id,omitempty"`
	SiteID string `json:"site_id,omitempty"`

	Hidden   bool   `json:"attr_hidden,omitempty"`
	HiddenID string `json:"attr_hidden_id,omitempty"`
	NoDelete bool   `json:"attr_no_delete,omitempty"`
	NoEdit   bool   `json:"attr_no_edit,omitempty"`

	CloudTemplate *DNSRecordCloudTemplate `json:"cloud_template,omitempty"`
	Enabled       bool                    `json:"enabled"`
	Key           string                  `json:"key"`
	Port          *int64                  `json:"port,omitempty"`
	Priority      *int64                  `json:"priority,omitempty"`
	RecordType    string                  `json:"record_type"` // A|AAAA|CNAME|MX|NS|SRV|TXT
	Ttl           *int64                  `json:"ttl,omitempty"`
	Value         string                  `json:"value"`
	Weight        *int64                  `json:"weight,omitempty"`
}

func (dst *DNSRecord) UnmarshalJSON(b []byte) error {
	type Alias DNSRecord
	aux := &struct {
		Port     *types.Number `json:"port"`
		Priority *types.Number `json:"priority"`
		Ttl      *types.Number `json:"ttl"`
		Weight   *types.Number `json:"weight"`

		*Alias
	}{
		Alias: (*Alias)(dst),
	}

	err := json.Unmarshal(b, &aux)
	if err != nil {
		return fmt.Errorf("unable to unmarshal alias: %w", err)
	}
	if aux.Port != nil {
		if val, err := aux.Port.Int64(); err == nil {
			dst.Port = &val
		} else if string(*aux.Port) == "" {
			var zero int64
			dst.Port = &zero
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
	if aux.Ttl != nil {
		if val, err := aux.Ttl.Int64(); err == nil {
			dst.Ttl = &val
		} else if string(*aux.Ttl) == "" {
			var zero int64
			dst.Ttl = &zero
		}
	}
	if aux.Weight != nil {
		if val, err := aux.Weight.Int64(); err == nil {
			dst.Weight = &val
		} else if string(*aux.Weight) == "" {
			var zero int64
			dst.Weight = &zero
		}
	}

	return nil
}

type DNSRecordCloudTemplate struct {
	AllowOverrides  bool   `json:"allow_overrides"`
	ConfigID        string `json:"config_id,omitempty"`
	Detached        bool   `json:"detached"`
	OrchestrationID string `json:"orchestration_id,omitempty"`
	Order           *int64 `json:"order,omitempty"`
	OrganizationID  string `json:"organization_id,omitempty"`
	RevisionID      string `json:"revision_id,omitempty"`
	TemplateID      string `json:"template_id,omitempty"`
}

func (dst *DNSRecordCloudTemplate) UnmarshalJSON(b []byte) error {
	type Alias DNSRecordCloudTemplate
	aux := &struct {
		Order *types.Number `json:"order"`

		*Alias
	}{
		Alias: (*Alias)(dst),
	}

	err := json.Unmarshal(b, &aux)
	if err != nil {
		return fmt.Errorf("unable to unmarshal alias: %w", err)
	}
	if aux.Order != nil {
		if val, err := aux.Order.Int64(); err == nil {
			dst.Order = &val
		} else if string(*aux.Order) == "" {
			var zero int64
			dst.Order = &zero
		}
	}

	return nil
}

func (c *ApiClient) ListDNSRecord(ctx context.Context, site string) ([]DNSRecord, error) {
	return bareList[DNSRecord](ctx, c, fmt.Sprintf("v2/api/site/%s/static-dns", site))
}

func (c *ApiClient) GetDNSRecord(ctx context.Context, site string, id string) (*DNSRecord, error) {
	stored, err := c.ListDNSRecord(ctx, site)
	if err != nil {
		return nil, err
	}
	return findByID(stored, id, func(v *DNSRecord) string { return v.ID })
}

func (c *ApiClient) DeleteDNSRecord(ctx context.Context, site string, id string) error {
	return deleteResource(ctx, c, fmt.Sprintf("v2/api/site/%s/static-dns/%s", site, id))
}

func (c *ApiClient) CreateDNSRecord(ctx context.Context, site string, d *DNSRecord) (*DNSRecord, error) {
	return bareOne[DNSRecord](ctx, c, http.MethodPost, fmt.Sprintf("v2/api/site/%s/static-dns", site), d)
}

// UpdateDNSRecordFields writes only the named wire fields and leaves
// the rest of the stored object untouched. Use it when the caller models some
// of the object rather than all of it: an unnamed field keeps its stored
// value, where a full write would assert this struct's zero value for it.
// See maskedBody for how the named fields become the request body.
func (c *ApiClient) UpdateDNSRecordFields(ctx context.Context, site string, d *DNSRecord, fields ...string) (*DNSRecord, error) {
	return bareMasked(ctx, c, fmt.Sprintf("v2/api/site/%s/static-dns", site), fmt.Sprintf("v2/api/site/%s/static-dns/%s", site, d.ID), d.ID, d, fields)
}

func (c *ApiClient) UpdateDNSRecord(ctx context.Context, site string, d *DNSRecord) (*DNSRecord, error) {
	return bareOne[DNSRecord](ctx, c, http.MethodPut, fmt.Sprintf("v2/api/site/%s/static-dns/%s", site, d.ID), d)
}
