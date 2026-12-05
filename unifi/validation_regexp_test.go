package unifi

import (
	"regexp"
	"testing"
)

// perlOnlyPatterns are the controller validators Go cannot compile, because
// they use lookahead or lookbehind and Go's regexp is RE2, which has neither.
//
// They are published verbatim rather than rewritten. An equivalent without
// lookaround would be a rule this project invented, and a rule that differs
// from the controller's by a little rejects input the controller accepts --
// the failure this table exists to prevent. A consumer that compiles every
// pattern needs to know which four to skip, and that is what this list is
// for.
//
// All four use lookaround only to assert an overall length around an
// alternation, which is why they resist a mechanical rewrite: the length
// applies to the whole match, not to any one branch.
var perlOnlyPatterns = map[string][]string{
	"DHCPOption": {"code"},
	"Network":    {"dhcpd_boot_server", "domain_name", "pptpc_server_ip"},
}

// TestFieldValidationPatternsCompile checks every published pattern against
// Go's regexp, so a controller release that adds another unusable one says so
// rather than surfacing as a compile failure in somebody else's generator.
func TestFieldValidationPatternsCompile(t *testing.T) {
	expected := map[string]bool{}
	for typeName, wires := range perlOnlyPatterns {
		for _, wire := range wires {
			expected[typeName+"."+wire] = true
		}
	}

	seen := map[string]bool{}
	checked := 0
	for typeName, byWire := range FieldValidationPatterns {
		for wire, pattern := range byWire {
			checked++
			key := typeName + "." + wire
			_, err := regexp.Compile(pattern)
			switch {
			case err == nil && expected[key]:
				t.Errorf("%s compiles now; take it off perlOnlyPatterns", key)
			case err != nil && !expected[key]:
				t.Errorf("%s does not compile under Go's regexp: %v\n\n"+
					"pattern: %s\n\n"+
					"Do not rewrite the controller's validator to suit Go -- an equivalent "+
					"this project invents can reject input the controller accepts. Add it to "+
					"perlOnlyPatterns so consumers know to skip it.", key, err, pattern)
			}
			if err != nil {
				seen[key] = true
			}
		}
	}

	for key := range expected {
		if !seen[key] {
			t.Errorf("perlOnlyPatterns lists %s, but no such pattern failed to compile; "+
				"the entry is stale", key)
		}
	}
	if checked == 0 {
		t.Fatal("no patterns were checked")
	}
	t.Logf("checked %d patterns; %d need lookaround Go does not have", checked, len(seen))
}
