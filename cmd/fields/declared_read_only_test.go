package main

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/ubiquiti-community/go-unifi/internal/behavior"
)

func TestReleaseReadOnlyJoinsDeclaredToMeasured(t *testing.T) {
	r := releaseBehavior{
		Release: "11.0.104", Artifact: "schemas/behavior.json",
		Measured: behavior.Artifact{Writes: map[string]behavior.WriteContract{
			"Network":        {ReadOnly: []string{"attr_no_edit"}},
			"FirewallPolicy": {ReadOnly: []string{"hits", "report_flow_supported"}},
		}},
		DeclaredReadOnly: map[string][]string{
			"FirewallPolicy": {"report_flow_supported"},
			"TrafficRoute":   {"z", "a"},
		},
	}
	got, err := releaseReadOnly(r)
	require.NoError(t, err)
	require.Equal(t, map[string][]string{
		"Network":        {"attr_no_edit"},
		"FirewallPolicy": {"hits", "report_flow_supported"},
		"TrafficRoute":   {"a", "z"},
	}, got)

	// A field the classes declare read-only that a measurement wrote is a
	// disagreement, never published either way.
	r.DeclaredReadOnly["FirewallPolicy"] = []string{"name"}
	_, err = releaseReadOnly(r)
	require.ErrorContains(t, err, "FirewallPolicy.name read-only")
}
