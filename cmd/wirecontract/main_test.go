package main

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ubiquiti-community/go-unifi/wirecontract"
)

// TestAddPackageReadsTheRealTree is the positive control. A walker that silently
// found nothing would still write a well-formed artifact, and every check a
// consumer builds on it would pass against an empty one.
func TestAddPackageReadsTheRealTree(t *testing.T) {
	contract := wirecontract.Contract{Types: map[string]wirecontract.Type{}}
	sources, err := schemaSources("../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, pkg := range []string{"unifi", "unifi/settings"} {
		if err := addPackage(&contract, "../..", pkg, sources[pkg]); err != nil {
			t.Fatalf("addPackage(%s): %v", pkg, err)
		}
	}
	if len(contract.Types) < 100 {
		t.Fatalf("scanned %d types; the walker is not reading the tree", len(contract.Types))
	}
	if network := contract.Types["unifi.Network"]; len(network.Fields) < 50 ||
		!slices.Contains(network.APIPaths, "networkconf") {
		t.Errorf("unifi.Network has %d fields and paths %q", len(network.Fields), network.APIPaths)
	}
	// Three type names are declared in both packages, which is why keys carry one:
	// unifi.Dashboard is a site dashboard document, unifi/settings.Dashboard is the
	// dashboard setting.
	root, setting := contract.Types["unifi.Dashboard"], contract.Types["unifi/settings.Dashboard"]
	if root.SchemaResource != "Dashboard" || setting.SchemaResource != "SettingDashboard" {
		t.Errorf("the two Dashboards resolve to %q and %q", root.SchemaResource, setting.SchemaResource)
	}
	// Hand-written, embedded by every settings document, and on every settings
	// write -- the case a scan of the generated files alone misses.
	base := contract.Types["unifi/settings.BaseSetting"]
	key := slices.IndexFunc(base.Fields, func(f wirecontract.Field) bool { return f.Wire == "key" })
	if key < 0 || base.Fields[key].OmitEmpty {
		t.Errorf("settings.BaseSetting.key = %+v, want recorded with omit_empty false", base.Fields)
	}
}

// TestGoTypeIsRecordedVerbatim pins what a consumer reads pointer-ness off.
// *int64 and int64 differ in whether the caller can leave a field unset, and
// **Elem, []Elem and []*Elem are three different shapes for a nested object.
func TestGoTypeIsRecordedVerbatim(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	src := strings.ReplaceAll(`package pkg

type Shapes struct {
	Scalar   int64   'json:"scalar"'
	Pointer  *int64  'json:"pointer,omitempty"'
	Double   **Elem  'json:"double"'
	List     []Elem  'json:"list"'
	Pointers []*Elem 'json:"pointers"'
}
`, "'", "`")
	if err := os.WriteFile(filepath.Join(root, "pkg", "shapes.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	contract := wirecontract.Contract{Types: map[string]wirecontract.Type{}}
	if err := addPackage(&contract, root, "pkg", nil); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, field := range contract.Types["pkg.Shapes"].Fields {
		got[field.Wire] = field.GoType
	}
	want := map[string]string{
		"scalar": "int64", "pointer": "*int64", "double": "**Elem",
		"list": "[]Elem", "pointers": "[]*Elem",
	}
	if !maps.Equal(got, want) {
		t.Errorf("go types = %v, want %v", got, want)
	}
}

// TestSchemaSourceNamesWhereEachTypeCameFrom checks the three sources on the
// real tree, nested types included: a consumer deciding whether a v2 type's
// missing validator means "unconstrained" or "never measured" reads this.
func TestSchemaSourceNamesWhereEachTypeCameFrom(t *testing.T) {
	sources, err := schemaSources("../..")
	if err != nil {
		t.Fatal(err)
	}
	contract := wirecontract.Contract{Types: map[string]wirecontract.Type{}}
	for _, pkg := range []string{"unifi", "unifi/settings"} {
		if err := addPackage(&contract, "../..", pkg, sources[pkg]); err != nil {
			t.Fatalf("addPackage(%s): %v", pkg, err)
		}
	}
	for key, want := range map[string]string{
		"unifi.Network":               sourceAPIFields,
		"unifi.NetworkWANDHCPOptions": sourceAPIFields,
		"unifi/settings.Ntp":          sourceAPIFields,
		"unifi.FirewallPolicy":        sourceClasses,
		"unifi.FirewallPolicySource":  sourceClasses,
		"unifi.ClientInfo":            sourceClasses,
		"unifi.Site":                  sourceOverrides,
		"unifi/settings.BaseSetting":  "",
	} {
		declared, ok := contract.Types[key]
		if !ok {
			t.Errorf("%s is not in the contract", key)
			continue
		}
		if declared.SchemaSource != want {
			t.Errorf("%s schema_source = %q, want %q", key, declared.SchemaSource, want)
		}
	}
}

// TestResourcesCarryCollectionAndEnvelope checks the published markers against
// the cases that make them worth publishing: a v2 type whose secrets are keyed
// by a collection no API path names, a v1 type with the full envelope, and a v2
// type whose own id replaced the envelope's.
func TestResourcesCarryCollectionAndEnvelope(t *testing.T) {
	contract := wirecontract.Contract{Types: map[string]wirecontract.Type{}}
	sources, err := schemaSources("../..")
	if err != nil {
		t.Fatal(err)
	}
	if err := addPackage(&contract, "../..", "unifi", sources["unifi"]); err != nil {
		t.Fatal(err)
	}
	envelope := func(name string) []string {
		var out []string
		for _, f := range contract.Types["unifi."+name].Fields {
			if f.Envelope {
				out = append(out, f.Wire)
			}
		}
		slices.Sort(out)
		return out
	}
	for name, want := range map[string]struct {
		collection string
		envelope   []string
	}{
		"WireGuardPeer":       {"wireguardpeer", []string{"_id"}},
		"Network":             {"networkconf", []string{"_id", "attr_hidden", "attr_hidden_id", "attr_no_delete", "attr_no_edit", "site_id"}},
		"NetworkMembersGroup": {"networkmembersgroup", nil},
	} {
		if got := contract.Types["unifi."+name].Collection; got != want.collection {
			t.Errorf("%s collection = %q, want %q", name, got, want.collection)
		}
		if got := envelope(name); !slices.Equal(got, want.envelope) {
			t.Errorf("%s envelope = %v, want %v", name, got, want.envelope)
		}
	}
	nested, ok := contract.Types["unifi.FirewallPolicySource"]
	if !ok {
		t.Fatal("unifi.FirewallPolicySource is not in the contract")
	}
	if nested.Collection != "" {
		t.Errorf("nested FirewallPolicySource carries collection %q; only resource types should", nested.Collection)
	}
}
