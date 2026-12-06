package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDriftCompare(t *testing.T) {
	schema := map[string]any{
		"name":        "",
		"enabled":     "true|false",
		"network_ids": []any{""},
	}
	observed := []map[string]any{
		{"_id": "a", "name": "x", "enabled": true, "origin_type": "zbf"},
		{"_id": "b", "name": "y", "site_id": "s", "sorting_weight": 1},
	}

	r := driftCompare(observed, schema)

	// _id/site_id are controller envelope, ignored; origin_type and
	// sorting_weight are genuine drift.
	require.Equal(t, []string{"origin_type", "sorting_weight"}, r.LiveOnly)
	// network_ids never appeared in live output: informational.
	require.Equal(t, []string{"network_ids"}, r.SchemaOnly)
}

func TestObservedObjects(t *testing.T) {
	tests := []struct {
		name string
		body any
		want []map[string]any
	}{
		{
			name: "collection",
			body: []any{map[string]any{"_id": "a"}, map[string]any{"_id": "b"}},
			want: []map[string]any{{"_id": "a"}, {"_id": "b"}},
		},
		{
			// ospf/router and bgp/config answer with the document itself
			// rather than a one-element list.
			name: "singleton object",
			body: map[string]any{"router_id": "0.0.0.1"},
			want: []map[string]any{{"router_id": "0.0.0.1"}},
		},
		{
			name: "empty collection",
			body: []any{},
			want: nil,
		},
		{
			// Some controllers serve an empty v2 collection as JSON null.
			name: "null body",
			body: nil,
			want: nil,
		},
		{
			name: "non-object members are dropped",
			body: []any{"scalar", map[string]any{"_id": "a"}},
			want: []map[string]any{{"_id": "a"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, observedObjects(tt.body))
		})
	}
}

func TestDriftDefinitionsDirFollowsTheRunningRelease(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "schemas"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "schemas", "FLOOR_VERSION"), []byte("10.6.109\n"), 0o644))

	floor := filepath.Join(root, "schemas", "floor", "fields")
	union := filepath.Join(root, "schemas", "union", "fields")
	staged := filepath.Join(root, "schemas", "fields")

	require.Equal(t, floor, driftDefinitionsDir(root, "10.6.109"))
	// The captured release's definitions are not tracked. Without them the
	// merged ones stand in, never the floor's, which lack the captured
	// release's fields (report_flow on 11.0.104's FirewallPolicy).
	require.Equal(t, union, driftDefinitionsDir(root, "11.0.104"))

	require.NoError(t, os.MkdirAll(staged, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(staged, ".extracted"), nil, 0o644))
	require.Equal(t, staged, driftDefinitionsDir(root, "11.0.104"))
	require.Equal(t, floor, driftDefinitionsDir(root, "10.6.109"))
}

func TestSysinfoVersion(t *testing.T) {
	body := map[string]any{"data": []any{map[string]any{"version": "11.0.104"}}}
	require.Equal(t, "11.0.104", sysinfoVersion(body))
	require.Empty(t, sysinfoVersion(map[string]any{"data": []any{}}))
	require.Empty(t, sysinfoVersion(nil))
}

// TestUnionCarriesTheCapturedFirewallPolicyFlowFields pins what the seeded
// console's drift comparison relies on when the captured release's
// definitions are not staged: the merged FirewallPolicy definition declares
// the two flow-report fields 11.0.104's DTO serves.
func TestUnionCarriesTheCapturedFirewallPolicyFlowFields(t *testing.T) {
	wd, err := os.Getwd()
	require.NoError(t, err)
	raw, err := os.ReadFile(filepath.Join(findModuleRoot(wd), "schemas", "union", "fields", "FirewallPolicy.json"))
	require.NoError(t, err)
	var def map[string]any
	require.NoError(t, json.Unmarshal(raw, &def))
	require.Contains(t, def, "report_flow")
	require.Contains(t, def, "report_flow_supported")
}
