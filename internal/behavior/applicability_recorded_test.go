package behavior

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The branches each networkconf applicability probe owns, as the probes in
// unifi/network_applicability_integration_test.go split them.
var networkProbeBranches = map[string][]string{
	"WireGuardClient": {
		"purpose=vpn-client,vpn_type=wireguard-client,wireguard_client_mode=file",
		"purpose=vpn-client,vpn_type=wireguard-client,wireguard_client_mode=manual",
	},
	"WireGuardServer": {"purpose=remote-user-vpn,vpn_type=wireguard-server"},
	"LAN":             {"purpose=corporate", "purpose=guest"},
	"VLANOnlyAndWAN":  {"purpose=vlan-only", "purpose=wan"},
	"SiteVPN": {
		"ipsec_dynamic_routing=true,purpose=site-vpn,vpn_type=ipsec-vpn",
		"purpose=site-vpn,vpn_type=ipsec-vpn",
	},
	"OpenVPN": {"purpose=remote-user-vpn,vpn_type=openvpn-server"},
}

// recordedNetwork loads both recorded artifacts' networkconf contracts.
func recordedNetwork(t *testing.T) map[string]WriteContract {
	t.Helper()
	root := filepath.Join("..", "..")
	out := map[string]WriteContract{}
	for _, rel := range []string{Path, FloorPath} {
		a, ok, err := LoadAt(root, rel)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			t.Fatalf("%s is missing", rel)
		}
		w, ok := a.Writes["Network"]
		if !ok || len(w.FieldOutcomes) == 0 {
			t.Fatalf("%s records no networkconf applicability sweep", rel)
		}
		out[a.ControllerVersion] = w
	}
	return out
}

// TestRecordedNetworkAppliesWhen checks the recorded applies_when on each
// release: the WireGuard client's peer and key fields, which its manual
// base body sends and its file branch stored as candidates, list both
// client branches, and every field a branch stored as a candidate lists
// that branch.
func TestRecordedNetworkAppliesWhen(t *testing.T) {
	manual := "purpose=vpn-client,vpn_type=wireguard-client,wireguard_client_mode=manual"
	file := "purpose=vpn-client,vpn_type=wireguard-client,wireguard_client_mode=file"
	for version, w := range recordedNetwork(t) {
		for _, f := range []string{
			"wireguard_client_peer_ip", "wireguard_client_peer_port",
			"wireguard_client_peer_public_key", "x_wireguard_private_key",
		} {
			if got := w.AppliesWhen[f]; !slices.Contains(got, manual) || !slices.Contains(got, file) {
				t.Errorf("%s: applies_when %s = %q, want both WireGuard client branches", version, f, got)
			}
		}
		if got := w.AppliesWhen["dhcpd_dns_1"]; w.FieldOutcomes["purpose=corporate"]["dhcpd_dns_1"] != OutcomeStored ||
			!slices.Contains(got, "purpose=corporate") {
			t.Errorf("%s: dhcpd_dns_1 on corporate is %q and applies_when lists %q, want stored and corporate listed",
				version, w.FieldOutcomes["purpose=corporate"]["dhcpd_dns_1"], got)
		}
		for b, byField := range w.FieldOutcomes {
			for f, o := range byField {
				if o == OutcomeStored && !slices.Contains(w.AppliesWhen[f], b) {
					t.Errorf("%s: %s stored %s, but applies_when lists %q", version, b, f, w.AppliesWhen[f])
				}
			}
		}
	}
}

// TestRecordedNetworkIsDerived checks the recorded applies_when and
// validated_on are what the derivation draws from the recorded outcomes, so
// cmd/rederive-applicability leaves the artifacts unchanged.
func TestRecordedNetworkIsDerived(t *testing.T) {
	for version, w := range recordedNetwork(t) {
		again := Rederive(w)
		if !reflect.DeepEqual(again.AppliesWhen, w.AppliesWhen) {
			t.Errorf("%s: recorded applies_when is not derived from field_outcomes; run go run ./cmd/rederive-applicability", version)
		}
		if !reflect.DeepEqual(again.ValidatedOn, w.ValidatedOn) {
			t.Errorf("%s: recorded validated_on is not derived from field_outcomes", version)
		}
	}
}

// TestRecordedNetworkHasNoDrift replays each applicability probe from the
// recorded outcomes, as a bare run that measured the same thing would hand
// its sweep to ApplicabilityDrift, and checks nothing is reported. The
// read-only and in-clear flags a probe measures are not in the outcomes, so
// each stored field takes the flag the recorded lists give it.
func TestRecordedNetworkHasNoDrift(t *testing.T) {
	for version, w := range recordedNetwork(t) {
		var owned []string
		for probe, branches := range networkProbeBranches {
			owned = append(owned, branches...)
			s := ApplicabilitySweep{
				Owned:     branches,
				Measured:  map[string]map[string]FieldApplicability{},
				Populates: map[string][]string{},
				Outcomes:  map[string]map[string]string{},
			}
			for _, b := range branches {
				outcomes, ok := w.FieldOutcomes[b]
				if !ok {
					t.Fatalf("%s: %s records no outcomes for %s", version, probe, b)
				}
				s.Outcomes[b] = outcomes
				s.Populates[b] = w.ControllerPopulates[b]
				s.Measured[b] = map[string]FieldApplicability{}
				for f, o := range outcomes {
					switch {
					case o == OutcomeStored:
						a := FieldApplicability{Stored: true, ReadOnly: flag(slices.Contains(w.ReadOnly, f))}
						if slices.Contains(w.SecretInClear, f) {
							a.InClear = flag(true)
						}
						s.Measured[b][f] = a
					case o == OutcomeStripped:
						s.Measured[b][f] = FieldApplicability{}
					case strings.HasPrefix(o, outcomeRefusedPrefix):
						s.Measured[b][f] = FieldApplicability{Refused: true}
					}
				}
			}
			for _, line := range ApplicabilityDrift(w, s) {
				t.Errorf("%s: %s drifted: %s", version, probe, line)
			}
		}
		slices.Sort(owned)
		if !slices.Equal(owned, w.Branches) {
			t.Errorf("%s: the probes own %q, the artifact lists %q", version, owned, w.Branches)
		}
	}
}
