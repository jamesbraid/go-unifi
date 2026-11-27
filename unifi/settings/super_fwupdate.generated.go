// Code generated from the controller schema in the capture lock
// DO NOT EDIT.

package settings

import (
	"encoding/json"
	"fmt"
)

type SuperFwupdate struct {
	BaseSetting

	ControllerChannel string `json:"controller_channel,omitempty"` // dev|qa|internal|alpha|beta|release-candidate|lts|release
	FirmwareChannel   string `json:"firmware_channel,omitempty"`   // dev|qa|internal|alpha|beta|release-candidate|lts|release
	SsoEnabled        bool   `json:"sso_enabled"`
}

func (dst *SuperFwupdate) UnmarshalJSON(b []byte) error {
	type Alias SuperFwupdate
	aux := &struct {
		*Alias
	}{
		Alias: (*Alias)(dst),
	}

	// First unmarshal base setting
	if err := json.Unmarshal(b, &dst.BaseSetting); err != nil {
		return fmt.Errorf("unable to unmarshal base setting: %w", err)
	}

	err := json.Unmarshal(b, &aux)
	if err != nil {
		return fmt.Errorf("unable to unmarshal alias: %w", err)
	}

	return nil
}
