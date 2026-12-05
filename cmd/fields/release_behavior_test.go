package main

import (
	"strings"
	"testing"

	"github.com/ubiquiti-community/go-unifi/internal/behavior"
)

// flatSource renders a release behaviour table and collapses its whitespace,
// so a check does not depend on the column gofmt aligns a map's values to.
func flatSource(t *testing.T, releases []releaseBehavior) string {
	t.Helper()
	src, err := generateReleaseBehaviorFile(releases)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(strings.Fields(string(src)), " ")
}

// TestReleaseBehaviorApplicabilityEmptyWhenUnmeasured checks that a release
// nobody swept publishes the applicability tables empty rather than
// leaving them out, so a consumer reads "nothing measured", not a nil map
// it has to special-case.
func TestReleaseBehaviorApplicabilityEmptyWhenUnmeasured(t *testing.T) {
	src := flatSource(t, []releaseBehavior{{
		Release: "11.0.104",
		Measured: behavior.Artifact{Writes: map[string]behavior.WriteContract{
			"Network": {CreatePath: "api/s/{site}/rest/networkconf"},
		}},
	}})
	for _, want := range []string{
		"Branches: map[string][]string{},",
		"AppliesWhen: map[string]map[string][]string{},",
		"ReadOnly: map[string][]string{},",
		"SecretInClear: map[string][]string{},",
		"ControllerPopulates: map[string]map[string][]string{},",
		"FieldOutcomes: map[string]map[string]map[string]string{},",
		"ValidatedOn: map[string]map[string][]string{},",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("release behaviour lacks %s", want)
		}
	}
}

// TestReleaseBehaviorPublishesApplicability checks measured applicability
// reaches BehaviorFor sorted, and that a field measured everywhere and
// stored nowhere keeps its empty list: dropping it would turn "stored by no
// branch" into "not measured".
func TestReleaseBehaviorPublishesApplicability(t *testing.T) {
	const (
		manual = "purpose=vpn-client,vpn_type=wireguard-client,wireguard_client_mode=manual"
		server = "purpose=remote-user-vpn,vpn_type=wireguard-server"
	)
	src := flatSource(t, []releaseBehavior{{
		Release: "11.0.104",
		Measured: behavior.Artifact{Writes: map[string]behavior.WriteContract{
			"Network": {
				CreatePath: "api/s/{site}/rest/networkconf",
				Branches:   []string{server, manual},
				AppliesWhen: map[string][]string{
					"wireguard_client_peer_port": {manual},
					"dhcpd_dns_1":                {server, manual},
					"igmp_proxy_for":             {},
				},
				ReadOnly:      []string{"wireguard_public_key"},
				SecretInClear: []string{"x_wireguard_private_key", "x_ipsec_pre_shared_key"},
			},
		}},
	}})
	for _, want := range []string{
		`Branches: map[string][]string{ "Network": {"` + server + `", "` + manual + `"}, },`,
		`AppliesWhen: map[string]map[string][]string{ "Network": { ` +
			`"dhcpd_dns_1": {"` + server + `", "` + manual + `"}, ` +
			`"igmp_proxy_for": {}, ` +
			`"wireguard_client_peer_port": {"` + manual + `"}, }, },`,
		`ReadOnly: map[string][]string{ "Network": {"wireguard_public_key"}, },`,
		`SecretInClear: map[string][]string{ "Network": {"x_ipsec_pre_shared_key", "x_wireguard_private_key"}, },`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("release behaviour lacks\n  %s\nin:\n%s", want, src)
		}
	}
}

// TestReleaseBehaviorPublishesPerBranchFacts checks ControllerPopulates,
// FieldOutcomes and ValidatedOn reach BehaviorFor sorted, keeping the empty
// lists: a branch that filled in nothing, and a field validated nowhere,
// are measurements, not gaps.
func TestReleaseBehaviorPublishesPerBranchFacts(t *testing.T) {
	const (
		corporate = "purpose=corporate"
		guest     = "purpose=guest"
	)
	src := flatSource(t, []releaseBehavior{{
		Release: "11.0.104",
		Measured: behavior.Artifact{Writes: map[string]behavior.WriteContract{
			"Network": {
				CreatePath: "api/s/{site}/rest/networkconf",
				Branches:   []string{guest, corporate},
				ControllerPopulates: map[string][]string{
					guest:     {"mtu", "dhcpd_start"},
					corporate: {},
				},
				FieldOutcomes: map[string]map[string]string{
					corporate: {
						"vlan":         "stored",
						"vlan invalid": "refused 400 api.err.VlanUsed (sent -1)",
						"igmp_proxy":   "unmeasured: an object",
					},
					guest: {"vlan": "stripped"},
				},
				ValidatedOn: map[string][]string{"vlan": {corporate}, "mtu": {}},
			},
		}},
	}})
	for _, want := range []string{
		`ControllerPopulates: map[string]map[string][]string{ "Network": { ` +
			`"` + corporate + `": {}, "` + guest + `": {"dhcpd_start", "mtu"}, }, },`,
		`FieldOutcomes: map[string]map[string]map[string]string{ "Network": { ` +
			`"` + corporate + `": { "igmp_proxy": "unmeasured: an object", "vlan": "stored", ` +
			`"vlan invalid": "refused 400 api.err.VlanUsed (sent -1)", }, ` +
			`"` + guest + `": { "vlan": "stripped", }, }, },`,
		`ValidatedOn: map[string]map[string][]string{ "Network": { "mtu": {}, "vlan": {"` + corporate + `"}, }, },`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("release behaviour lacks\n  %s\nin:\n%s", want, src)
		}
	}
}
