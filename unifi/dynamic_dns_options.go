package unifi

import (
	"encoding/json"
	"strings"
)

// dynamicDNSOptionsFromRaw decodes a dynamic DNS entry's options whether the
// controller sends them as a list or as one string.
//
// Network 11.0.104 stores a written list as the string Java's List.toString
// renders, "[opt1=val1, opt2=val2]", and reads it back that way, so a []string
// field could not decode any entry that had options. Splitting it is
// unambiguous: the field's own pattern, ^[^"' ]+$, admits no spaces, so ", "
// can only be the separator.
func dynamicDNSOptionsFromRaw(raw json.RawMessage) []string {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		return list
	}
	var rendered string
	if json.Unmarshal(raw, &rendered) != nil {
		return nil
	}
	rendered = strings.TrimSpace(rendered)
	rendered = strings.TrimSuffix(strings.TrimPrefix(rendered, "["), "]")
	if rendered == "" {
		return []string{}
	}
	return strings.Split(rendered, ", ")
}
