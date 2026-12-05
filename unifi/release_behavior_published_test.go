package unifi

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
)

// TestVersionSpanMatchesTheLocks pins the span a consumer reads to choose
// its test lanes: the captured release and the floor, as the locks record
// them, not a copy someone has to keep in step.
func TestVersionSpanMatchesTheLocks(t *testing.T) {
	for name, got := range map[string]string{"VERSION": UnifiVersion, "FLOOR_VERSION": FloorVersion} {
		raw, err := os.ReadFile("../schemas/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if want := strings.TrimSpace(string(raw)); got != want {
			t.Errorf("schemas/%s is %s, the generated constant is %s", name, want, got)
		}
	}
	if FloorVersion != "10.6.109" || UnifiVersion != "11.0.104" {
		t.Errorf("span is %s..%s, want 10.6.109..11.0.104", FloorVersion, UnifiVersion)
	}
}

// TestPublishedBehaviorIsPerRelease pins the 10.6 answers that Network 11
// does not share. 10.6.109 serves firewallrule and refuses a create without
// action, rule_index and ruleset; 11.0.104 acknowledges the same create and
// stores nothing. A consumer reading only the captured release would treat
// 10.6 as if it had no firewall rules.
func TestPublishedBehaviorIsPerRelease(t *testing.T) {
	for _, tc := range []struct{ version, release string }{
		{"10.6.109", "10.6.109"},
		{"10.6.200", "10.6.109"},
		{"", "10.6.109"}, // an unreadable version falls back to the oldest
		{"11.0.104", "11.0.104"},
		{"11.1.58", "11.0.104"},
	} {
		if got := BehaviorFor(tc.version).Release; got != tc.release {
			t.Errorf("BehaviorFor(%q) = %s, want %s", tc.version, got, tc.release)
		}
	}

	floor := BehaviorFor("10.6.109")
	if floor.Artifact != "schemas/behavior.floor.json" {
		t.Errorf("10.6.109 artifact = %q", floor.Artifact)
	}
	if got, want := floor.RequiredOnCreate["FirewallRule"], []string{"action", "rule_index", "ruleset"}; !slices.Equal(got, want) {
		t.Errorf("10.6.109 FirewallRule requires %v on create, want %v", got, want)
	}
	if _, ok := floor.NotServed["FirewallRule"]; ok {
		t.Error("10.6.109 is published as not serving FirewallRule")
	}

	current := BehaviorFor("11.0.104")
	if _, ok := current.NotServed["FirewallRule"]; !ok {
		t.Error("11.0.104 is not published as dropping FirewallRule creates")
	}
	if _, ok := current.RequiredOnCreate["FirewallRule"]; ok {
		t.Error("11.0.104 publishes a FirewallRule create contract it never measured")
	}
	// Network 11 added name to several create contracts; 10.6 does not
	// require it, and the floor must not inherit the stricter answer.
	if slices.Contains(floor.RequiredOnCreate["PortProfile"], "name") {
		t.Error("10.6.109 PortProfile requires name, which only 11.0.104 measured")
	}
	if !slices.Contains(current.RequiredOnCreate["PortProfile"], "name") {
		t.Error("11.0.104 PortProfile does not require name")
	}
}

// TestFirewallRuleKeepsTheFloorContractOnTheWire pins the struct tags to the
// union of the releases. FirewallRule's action and ruleset are required by
// 10.6.109 and by no 11.x measurement, and one json tag serves both, so the
// field keeps its zero value on the wire rather than leaving 10.6 callers
// with a create the controller refuses.
func TestFirewallRuleKeepsTheFloorContractOnTheWire(t *testing.T) {
	raw, err := json.Marshal(FirewallRule{})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"action", "ruleset"} {
		if _, ok := got[key]; !ok {
			t.Errorf("an empty FirewallRule leaves %s off the wire: %s", key, raw)
		}
	}
}

// TestEmptyNameStaysOffTheWire pins the names Network 11 alone requires to
// omitempty. Measured on 10.6.109, a create with name omitted is stored and
// one with name "" is refused on five of these types; on 11.0.104 an empty
// name fails either way. Sending "" would break 10.6 and fix nothing on 11.
func TestEmptyNameStaysOffTheWire(t *testing.T) {
	for name, v := range map[string]any{
		"Account":                         Account{},
		"DHCPOption":                      DHCPOption{},
		"Hotspot2Conf":                    Hotspot2Conf{},
		"Hotspot2ConfCellularNetworkList": Hotspot2ConfCellularNetworkList{},
		"HotspotOp":                       HotspotOp{},
		"HotspotPackage":                  HotspotPackage{},
		"PortProfile":                     PortProfile{},
		"RADIUSProfile":                   RADIUSProfile{},
	} {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if _, ok := got["name"]; ok {
			t.Errorf("an empty %s sends name: %s", name, raw)
		}
	}
}

// TestPublishedBranchRequirementsArePerRelease pins the purpose-conditional
// requirements a consumer reads at runtime. Network 11 refuses a WAN create
// without wan_load_balance_type (api.err.WanLoadBalanceTypeMissing), and
// 10.6.109 accepts one with nothing beyond the purpose; one struct tag cannot
// say "on 11 only", so the rule lives here.
func TestPublishedBranchRequirementsArePerRelease(t *testing.T) {
	const wan = "purpose=wan"
	floor := BehaviorFor(FloorVersion).RequiredOnCreateWhen["Network"]
	current := BehaviorFor(UnifiVersion).RequiredOnCreateWhen["Network"]
	if got, ok := floor[wan]; !ok || len(got) != 0 {
		t.Errorf("10.6.109 %s requires %v (recorded: %v); want a measured empty set", wan, got, ok)
	}
	if got := current[wan]; !slices.Equal(got, []string{"wan_load_balance_type"}) {
		t.Errorf("11.0.104 %s requires %v, want [wan_load_balance_type]", wan, got)
	}
	// Measured on the forge (record run 2761) on both releases. The sweep's
	// minimal body omits ipsec_interface, and without it 10.6.109 also
	// refuses a dynamic-routing create that names no local address; with
	// the interface set, only 11.0.104 does.
	const dynamic = "ipsec_dynamic_routing=true,purpose=site-vpn,vpn_type=ipsec-vpn"
	for _, r := range []string{FloorVersion, UnifiVersion} {
		if !slices.Contains(BehaviorFor(r).RequiredOnCreateWhen["Network"][dynamic], "ipsec_local_ip") {
			t.Errorf("%s %s does not require ipsec_local_ip", r, dynamic)
		}
	}

	const sitevpn = "purpose=site-vpn,vpn_type=ipsec-vpn"
	for _, r := range []string{FloorVersion, UnifiVersion} {
		if !slices.Contains(BehaviorFor(r).RequiredOnCreateWhen["Network"][sitevpn], "ipsec_peer_ip") {
			t.Errorf("%s %s does not require ipsec_peer_ip", r, sitevpn)
		}
	}
}

// TestPublishedIgmpQuerierRule pins the IGMP snooping querier facts, recorded
// on the forge (record run 2805). Both releases start a site at
// PRIMARY_AND_FAILOVER with no querier named. Network 11 refuses an enabling
// write that leaves the mode there without a primary querier; 10.6.109 does
// not, and its empty list is a measurement, not a gap.
func TestPublishedIgmpQuerierRule(t *testing.T) {
	const branch = "enabled=true,querier_mode=PRIMARY_AND_FAILOVER"
	for _, tc := range []struct {
		release string
		want    []string
	}{
		{FloorVersion, []string{}},
		{UnifiVersion, []string{"primary_querier"}},
	} {
		b := BehaviorFor(tc.release)
		got, ok := b.RequiredOnUpdateWhen["SettingIgmpSnooping"][branch]
		if !ok || !slices.Equal(got, tc.want) {
			t.Errorf("%s %s requires %v (recorded: %v), want %v", tc.release, branch, got, ok, tc.want)
		}
		d := b.FactoryDefaults["SettingIgmpSnooping"]
		if d["querier_mode"] != "PRIMARY_AND_FAILOVER" || d["primary_querier"] != "" || d["failover_querier"] != "" {
			t.Errorf("%s IGMP defaults = %v", tc.release, d)
		}
	}
}

// TestPublishedNatRuleIndexRange pins the NAT rule_index facts, recorded on
// the forge (record run 2811) on every lane: 0 to 2147483647, the
// controller's int range, and never assigned when a create omits it, so a
// consumer has to allocate a free index itself.
func TestPublishedNatRuleIndexRange(t *testing.T) {
	for _, r := range []string{FloorVersion, UnifiVersion} {
		b := BehaviorFor(r)
		if got := b.FieldRanges["Nat"]["rule_index"]; got != (IntRange{Min: 0, Max: 2147483647}) {
			t.Errorf("%s Nat.rule_index range = %+v, want 0..2147483647", r, got)
		}
		if !slices.Contains(b.NeverAssigned["Nat"], "rule_index") {
			t.Errorf("%s does not publish Nat.rule_index as never assigned", r)
		}
	}
}

// TestPublishedBGPCapabilityGate pins the bgp/config gate, recorded
// 2026-12-05 on both releases: every create is refused with
// api.err.BgpUnsupportedDevice until an adopted gateway has stored udapi_caps
// with bit 22 set, and the same create is then stored. A consumer reads this
// to tell "adopt a capable gateway first" apart from a bad payload.
func TestPublishedBGPCapabilityGate(t *testing.T) {
	for _, r := range []string{FloorVersion, UnifiVersion} {
		got := BehaviorFor(r).RequiresDeviceCapability["BGPConfig"]
		if !strings.Contains(got, "udapi_caps bit 22") {
			t.Errorf("%s BGPConfig requires capability %q, want udapi_caps bit 22", r, got)
		}
	}
}

// TestPublishedLocalePlatformRule pins SettingLocale as a platform rule, not
// a release one (measured 2026-12-05). Inside UniFi OS the console owns the
// timezone and refuses the write on 10.6.109 and 11.0.104 alike; the
// standalone 10.6.109 controller accepts it. Network 11 has no standalone
// build, so its release publishes only the UniFi OS answer.
func TestPublishedLocalePlatformRule(t *testing.T) {
	const refused = "400 api.err.NoEdit"
	floor := BehaviorFor(FloorVersion).RefusedOnPlatform["SettingLocale"]
	if floor["unifi-os"] != refused || floor["standalone"] != "accepted" {
		t.Errorf("10.6.109 SettingLocale by platform = %v, want unifi-os %q and standalone accepted", floor, refused)
	}
	current := BehaviorFor(UnifiVersion).RefusedOnPlatform["SettingLocale"]
	if current["unifi-os"] != refused {
		t.Errorf("11.0.104 SettingLocale on unifi-os = %q, want %q", current["unifi-os"], refused)
	}
	if v, ok := current["standalone"]; ok {
		t.Errorf("11.0.104 publishes a standalone SettingLocale answer (%q) no standalone build could measure", v)
	}
}

// TestPublishedDynamicRoutingLocalIPVerdicts pins which local addresses a
// dynamic-routing site VPN may name (measured 2026-12-05 on every lane). Any
// address the site owns is stored, whichever interface the tunnel names: its
// static WAN, a second WAN's address and a LAN gateway. "any" and an address
// the site does not own are refused on both releases. Omitting the address is
// where they part: 10.6.109 stores it, Network 11 refuses it.
func TestPublishedDynamicRoutingLocalIPVerdicts(t *testing.T) {
	const branch = "ipsec_dynamic_routing=true,purpose=site-vpn,vpn_type=ipsec-vpn"
	for _, tc := range []struct {
		release, omitted string
	}{
		{FloorVersion, "stored"},
		{UnifiVersion, "400 api.err.IpsecDynamicRoutingRequiresLocalIPAddress"},
	} {
		got := BehaviorFor(tc.release).SourceVerdictsWhen["Network"][branch]["ipsec_local_ip"]
		want := map[string]string{
			"static WAN address":                      "stored",
			"static WAN address on its own interface": "stored",
			"another WAN's address":                   "stored",
			"LAN gateway address":                     "stored",
			"any":                                     "400 api.err.IpsecDynamicRoutingRequiresLocalIPAddress",
			"unowned address":                         "400 api.err.UnrecognizedLocalIp",
			"omitted":                                 tc.omitted,
		}
		if !maps.Equal(got, want) {
			t.Errorf("%s ipsec_local_ip verdicts = %v, want %v", tc.release, got, want)
		}
	}
}

// TestPublishedDeclaredBranchesArePerRelease pins the class-declared
// branches to each release's own classes: 11.0.104's ClientInfo declares a
// Matter/Thread subtype 10.6.109's does not, and a consumer of the floor
// must not be told such clients exist there.
func TestPublishedDeclaredBranchesArePerRelease(t *testing.T) {
	floor, current := BehaviorFor("10.6.109"), BehaviorFor("11.0.104")
	if got, want := floor.Branches["ClientInfo"], []string{"type=VPN", "type=WIRED", "type=WIRELESS"}; !slices.Equal(got, want) {
		t.Errorf("10.6.109 ClientInfo branches = %v, want %v", got, want)
	}
	if !slices.Contains(current.Branches["ClientInfo"], "type=MATTER_THREAD") {
		t.Errorf("11.0.104 ClientInfo branches = %v, want type=MATTER_THREAD among them", current.Branches["ClientInfo"])
	}
	if got := current.AppliesWhen["FirewallPolicy"]["destination.ips"]; !slices.Equal(got, []string{"destination.matching_target=IP"}) {
		t.Errorf("11.0.104 FirewallPolicy destination.ips applies when %v", got)
	}
}
