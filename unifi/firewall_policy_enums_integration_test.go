//go:build integration

package unifi

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ubiquiti-community/go-unifi/internal/controllertest"
	"github.com/ubiquiti-community/go-unifi/internal/fields"
)

// enumClassRe pulls the accepted values out of the controller's own
// deserialization failure, which names the Java enum and lists its
// constants: `... not one of the values accepted for Enum class: [A, B]`.
var enumClassRe = regexp.MustCompile(`not one of the values accepted for Enum class: \[([^\]]*)\]`)

// classEnumCandidates reads what the controller's classes say an enum-typed
// v2 field may carry: the side file the definition reader writes beside each
// v2 document (cmd/fields/v2classes.go). The floor snapshot's copy is read,
// because the integration harnesses boot the floor release
// (schemas/FLOOR_VERSION) and it is the snapshot kept in the tree.
//
// The definition types these fields as plain strings and publishes no value
// list; these candidates are what a measurement confirms.
func classEnumCandidates(t *testing.T, release, document, path string) (constants []string, jsonValues map[string]string) {
	t.Helper()
	entry := classEnumEntry(t, release, document, path)
	return entry.Constants, entry.JSONValue
}

// classEnumEntryDoc is one field's entry in a class enum-candidates side
// file. SubtypeNames is set on a discriminator: the constants that have a
// subtype class of their own.
type classEnumEntryDoc struct {
	Constants    []string          `json:"constants"`
	JSONValue    map[string]string `json:"json_value"`
	SubtypeNames []string          `json:"subtype_names"`
}

// classEnumEntry reads one field's entry from the class enum-candidates
// side file of release, the floor's or the captured one's, failing when it
// names no constants. The two differ: 11.1.61 added WEB to the source
// matching targets, which the floor's classes lack.
func classEnumEntry(t *testing.T, release, document, path string) classEnumEntryDoc {
	t.Helper()
	root := fields.ModuleRoot()
	if root == "" {
		t.Fatal("unable to locate the module root (go.mod)")
	}
	var dir string
	switch release {
	case FloorVersion:
		dir = filepath.Join(root, "schemas", "floor", "fields")
	case UnifiVersion:
		dir = filepath.Join(root, "schemas", "fields")
	default:
		t.Fatalf("no class enum candidates for UniFi Network %s: the captured release is %s and the floor %s",
			release, UnifiVersion, FloorVersion)
	}
	file := filepath.Join(dir, "v2", document+".enum-candidates.json")
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read the class enum candidates: %v", err)
	}
	var doc map[string]classEnumEntryDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("decode %s: %v", file, err)
	}
	entry, ok := doc[path]
	if !ok || len(entry.Constants) == 0 {
		t.Fatalf("%s names no enum constants for %s", file, path)
	}
	return entry
}

// classEnumConstants is classEnumCandidates' constant names alone.
func classEnumConstants(t *testing.T, release, document, path string) []string {
	t.Helper()
	constants, _ := classEnumCandidates(t, release, document, path)
	return constants
}

// matchEnumNames pairs the constant names a controller's deserializer lists
// with a class's constants. The controller lists each constant the way the
// wire spells it, which is the constant name, its @JsonValue string, or a
// serializer's form the class does not show (Nat setting_preference declares
// AUTO and MANUAL and lists auto and manual). So a listed name matches a
// constant whose name or @JsonValue string it equals, or failing that, one
// it equals ignoring case. spelled maps a matched constant to the listed
// name when the two differ; classLacks and controllerLacks are what is left
// on each side, sorted.
func matchEnumNames(constants []string, jsonValues map[string]string, listed []string) (spelled map[string]string, classLacks, controllerLacks []string) {
	spelled = map[string]string{}
	matched := map[string]bool{}
	owner := func(name string, same func(a, b string) bool) string {
		for _, c := range constants {
			if matched[c] {
				continue
			}
			if same(name, c) || (jsonValues[c] != "" && same(name, jsonValues[c])) {
				return c
			}
		}
		return ""
	}
	exact := func(a, b string) bool { return a == b }
	var unmatched []string
	for _, name := range listed {
		if c := owner(name, exact); c != "" {
			matched[c] = true
			if name != c {
				spelled[c] = name
			}
			continue
		}
		unmatched = append(unmatched, name)
	}
	for _, name := range unmatched {
		if c := owner(name, strings.EqualFold); c != "" {
			matched[c] = true
			spelled[c] = name
			continue
		}
		classLacks = append(classLacks, name)
	}
	for _, c := range constants {
		if !matched[c] {
			controllerLacks = append(controllerLacks, c)
		}
	}
	slices.Sort(classLacks)
	slices.Sort(controllerLacks)
	return spelled, classLacks, controllerLacks
}

// checkEnumNames fails when the constants the controller lists for a field
// and the class's constants for it are not the same set, matched the way
// matchEnumNames matches them. How each constant is spelled is not checked
// here: the enum spelling probes measure which spellings a create stores.
// A spelling that differs from the constant name is logged.
func checkEnumNames(t *testing.T, release, name, document, path string, listed []string) {
	t.Helper()
	constants, jsonValues := classEnumCandidates(t, release, document, path)
	spelled, classLacks, controllerLacks := matchEnumNames(constants, jsonValues, listed)
	for _, c := range slices.Sorted(maps.Keys(spelled)) {
		t.Logf("%s: the controller lists constant %s as %s", name, c, spelled[c])
	}
	if len(classLacks) > 0 || len(controllerLacks) > 0 {
		t.Errorf("the classes give %s the constants %v; the controller lists %v. "+
			"The controller lists %v that the classes lack, and the classes have %v that it does not list.\n\n"+
			"The definition reader (cmd/fields/v2classes.go) picked the wrong enum "+
			"class for this field.", name, constants, listed, classLacks, controllerLacks)
	}
}

// TestIntegrationFirewallPolicyEnumsMatchTheController checks the enum
// constants the controller's classes give the firewall policy against the
// controller itself.
//
// These are v2 fields, read from the controller's compiled classes rather
// than from its own schema files, and a class read is checked by nothing
// except a measurement. The controller turns out to be a good oracle for the
// enum-typed ones: handed a value it cannot deserialize, it answers with the
// enum class and every constant in it, which is the list this compares
// against.
func TestIntegrationFirewallPolicyEnumsMatchTheController(t *testing.T) {
	ctx, c, s := controllertest.MutatingHarness(t, 20*time.Minute)
	running := runningControllerVersion(ctx, t, s, c.Site)
	path := "/v2/api/site/" + c.Site + "/firewall-policies"

	src, dst := firewallZonePair(ctx, t, s, c.Site)
	if src == "" {
		t.Skip("no firewall zones to address a policy with")
	}

	n := 0
	post := func(overrides map[string]any) (int, map[string]any) {
		n++
		payload := firewallPolicyProbeBase(fmt.Sprintf("enum-probe-%d", n), 22000+n, src, dst)
		for k, v := range overrides {
			payload[k] = v
		}
		body, status, err := s.PostJSON(ctx, path, payload)
		mustTransport(t, err)
		m, _ := body.(map[string]any)
		if status == 200 || status == 201 {
			if id, _ := m["_id"].(string); id != "" {
				s.DeleteJSON(ctx, path+"/"+id) //nolint:errcheck
			}
		}
		return status, m
	}

	// Ask the controller to name an enum's constants by handing it one it
	// cannot parse.
	controllerEnum := func(field string) []string {
		t.Helper()
		_, body := post(map[string]any{field: "NOT_A_VALID_VALUE_XYZ"})
		msg, _ := body["message"].(string)
		match := enumClassRe.FindStringSubmatch(msg)
		if match == nil {
			t.Fatalf("%s: the controller did not answer with an enum class list, so this "+
				"test cannot read its accepted values. It said: %s", field, msg)
		}
		values := strings.Split(match[1], ", ")
		slices.Sort(values)
		return values
	}

	for _, field := range []string{"connection_state_type", "ip_version"} {
		t.Run(field, func(t *testing.T) {
			checkEnumNames(t, running, field, "FirewallPolicy", field, controllerEnum(field))
		})
	}

	// The nested source and destination objects carry their own enums, and
	// the two sides accept different matching targets -- the definition used
	// to share one union list across both, which is how DEVICE (accepted by
	// neither side) survived in it for so long.
	for _, tc := range []struct {
		name     string
		override map[string]any
	}{
		{
			name:     "source.matching_target",
			override: map[string]any{"source": map[string]any{"matching_target": "NOT_A_VALID_VALUE_XYZ"}},
		},
		{
			name:     "destination.matching_target",
			override: map[string]any{"destination": map[string]any{"matching_target": "NOT_A_VALID_VALUE_XYZ"}},
		},
		{
			name:     "source.matching_target_type",
			override: map[string]any{"source": map[string]any{"matching_target": "ANY", "matching_target_type": "NOT_A_VALID_VALUE_XYZ"}},
		},
		{
			name:     "source.port_matching_type",
			override: map[string]any{"source": map[string]any{"matching_target": "ANY", "port_matching_type": "NOT_A_VALID_VALUE_XYZ"}},
		},
		{
			name:     "connection_states",
			override: map[string]any{"connection_state_type": "CUSTOM", "connection_states": []string{"NOT_A_VALID_VALUE_XYZ"}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, body := post(tc.override)
			msg, _ := body["message"].(string)
			match := enumClassRe.FindStringSubmatch(msg)
			if match == nil {
				t.Fatalf("%s: the controller did not answer with an enum class list, so this "+
					"test cannot read its accepted values. It said: %s", tc.name, msg)
			}
			want := strings.Split(match[1], ", ")
			slices.Sort(want)
			checkEnumNames(t, running, tc.name, "FirewallPolicy", tc.name, want)
		})
	}

	// The ICMP typenames are not enum-typed on the write DTO: any string
	// deserializes, and an unknown one is silently coerced to ANY on the
	// stored object. The stored object's enum is the only set of values a
	// policy can carry, so what is checkable live is the mechanism: a real
	// constant survives the round trip, an invented one comes back ANY.
	t.Run("icmp_typename", func(t *testing.T) {
		status, body := post(map[string]any{
			"protocol": "icmp", "ip_version": "IPV4", "icmp_typename": "ECHO_REQUEST",
		})
		if status != 200 && status != 201 {
			t.Fatalf("icmp policy with ECHO_REQUEST was refused (HTTP %d): %v", status, body["message"])
		}
		if got, _ := body["icmp_typename"].(string); got != "ECHO_REQUEST" {
			t.Errorf("icmp_typename ECHO_REQUEST was stored as %q", got)
		}
		status, body = post(map[string]any{
			"protocol": "icmp", "ip_version": "IPV4", "icmp_typename": "NOT_A_VALID_VALUE_XYZ",
		})
		if status != 200 && status != 201 {
			t.Fatalf("icmp policy with an unknown typename was refused (HTTP %d): %v -- "+
				"the silent-coercion behaviour this test pins has changed", status, body["message"])
		}
		if got, _ := body["icmp_typename"].(string); got != "ANY" {
			t.Errorf("an unknown icmp_typename was stored as %q, not coerced to ANY", got)
		}
	})

	// protocol is not an enum on the wire: it takes protocol names and
	// numbers, and the class declares it a plain string. What matters is
	// that these names are really accepted, and that the two ICMP flavours
	// are, since they were missing until measured.
	t.Run("protocol", func(t *testing.T) {
		for _, tc := range []struct{ proto, version string }{
			{"all", "BOTH"}, {"tcp_udp", "IPV4"}, {"icmp", "IPV4"}, {"icmpv6", "IPV6"}, {"6", "IPV4"},
		} {
			status, body := post(map[string]any{"protocol": tc.proto, "ip_version": tc.version})
			if status != 200 && status != 201 {
				msg, _ := body["message"].(string)
				t.Errorf("protocol %q with ip_version %q was refused (HTTP %d): %s",
					tc.proto, tc.version, status, msg)
			}
		}

		// And the pairing that makes protocol impossible to validate on its
		// own: icmp is a real protocol name, refused only because the IP
		// version does not suit it. A consumer cannot check this from the
		// field's own pattern, which is why the pattern does not try.
		status, body := post(map[string]any{"protocol": "icmp", "ip_version": "IPV6"})
		msg, _ := body["message"].(string)
		if status == 200 || status == 201 {
			t.Log("note: this controller now accepts icmp on IPV6; the pairing recorded here has gone")
		} else if !strings.Contains(msg, "unsupported on IP version") {
			t.Errorf("icmp on IPV6 was refused with %q, not the IP-version pairing message; "+
				"the reason a protocol is refused has changed", msg)
		}
	})
}

func asSlice(v any) []any {
	out, _ := v.([]any)
	return out
}
