package unifi

import (
	"encoding/json"
	"testing"
)

// Network 11.0.104 stores a hotspot package's trial_reset as a string even
// when it was written as a number. Both shapes must decode.
func TestFloatFieldDecodesANumberOrAQuotedNumber(t *testing.T) {
	for _, raw := range []string{`{"trial_reset":24}`, `{"trial_reset":"24"}`, `{"trial_reset":24.5}`} {
		var p HotspotPackage
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			t.Fatalf("decode %s: %v", raw, err)
		}
		if p.TrialReset != 24 && p.TrialReset != 24.5 {
			t.Errorf("decode %s: TrialReset = %v", raw, p.TrialReset)
		}
	}
}
