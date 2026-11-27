package unifi

import (
	"encoding/json"
	"slices"
	"testing"
)

// Network 11.0.104 reads dynamic DNS options back as Java's rendering of the
// list it was given; 10.6 returns the list. Both must decode to the list.
func TestDynamicDNSOptionsDecodeEitherShape(t *testing.T) {
	want := []string{"opt1=val1", "opt2=val2"}
	for _, raw := range []string{
		`{"options":["opt1=val1","opt2=val2"]}`,
		`{"options":"[opt1=val1, opt2=val2]"}`,
	} {
		var d DynamicDNS
		if err := json.Unmarshal([]byte(raw), &d); err != nil {
			t.Fatalf("decode %s: %v", raw, err)
		}
		if !slices.Equal(d.Options, want) {
			t.Errorf("decode %s: options = %q, want %q", raw, d.Options, want)
		}
	}
	var empty DynamicDNS
	if err := json.Unmarshal([]byte(`{"options":"[]"}`), &empty); err != nil || len(empty.Options) != 0 {
		t.Errorf(`decode "[]": options = %q, err %v; want empty`, empty.Options, err)
	}
}
