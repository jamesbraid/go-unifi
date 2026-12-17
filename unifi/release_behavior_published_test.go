package unifi

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/ubiquiti-community/go-unifi/wirecontract"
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
	if FloorVersion != "10.6.109" || UnifiVersion != "11.1.61" {
		t.Errorf("span is %s..%s, want 10.6.109..11.1.61", FloorVersion, UnifiVersion)
	}
}

// TestPublishedBehaviorIsPerRelease pins the 10.6 answers that Network 11
// does not share. 10.6.109 serves firewallrule and refuses a create without
// action, rule_index and ruleset; 11.1.61 acknowledges the same create and
// stores nothing. A consumer reading only the captured release would treat
// 10.6 as if it had no firewall rules.
func TestPublishedBehaviorIsPerRelease(t *testing.T) {
	for _, tc := range []struct{ version, release string }{
		{"10.6.109", "10.6.109"},
		{"10.6.200", "10.6.109"},
		{"", "10.6.109"},         // an unreadable version falls back to the oldest
		{"11.0.104", "10.6.109"}, // no artifact of its own any more
		{"11.1.61", "11.1.61"},
		{"11.2.0", "11.1.61"},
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

	current := BehaviorFor("11.1.61")
	if _, ok := current.NotServed["FirewallRule"]; !ok {
		t.Error("11.1.61 is not published as dropping FirewallRule creates")
	}
	if _, ok := current.RequiredOnCreate["FirewallRule"]; ok {
		t.Error("11.1.61 publishes a FirewallRule create contract it never measured")
	}
	// Network 11 added name to several create contracts, and 10.6 does not
	// require it. PortProfile is where they agree again: 11.1.61 stores an
	// empty body and names it "Unnamed Port Profile", where 11.0.104
	// refused one with HTTP 500.
	for _, b := range []ReleaseBehavior{floor, current} {
		if slices.Contains(b.RequiredOnCreate["PortProfile"], "name") {
			t.Errorf("%s PortProfile requires name", b.Release)
		}
	}
	if !slices.Contains(current.RequiredOnCreate["Account"], "name") {
		t.Error("11.1.61 Account does not require name")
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
// one with name "" is refused on five of these types; on 11.1.61 an empty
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
		t.Errorf("11.1.61 %s requires %v, want [wan_load_balance_type]", wan, got)
	}
	// Measured on both releases. The sweep's minimal body omits
	// ipsec_interface, and without it 10.6.109 also refuses a dynamic-routing
	// create that names no local address; with the interface set, only
	// 11.1.61 does.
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
// on CI. Both releases start a site at PRIMARY_AND_FAILOVER with no querier
// named. Network 11 refuses an enabling write that leaves the mode there
// without a primary querier; 10.6.109 does not, and its empty list is a
// measurement, not a gap.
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
// CI on every lane: 0 to 2147483647, the controller's int range, and never
// assigned when a create omits it, so a consumer has to allocate a free index
// itself.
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
// timezone and refuses the write on 10.6.109 and 11.1.61 alike; the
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
		t.Errorf("11.1.61 SettingLocale on unifi-os = %q, want %q", current["unifi-os"], refused)
	}
	if v, ok := current["standalone"]; ok {
		t.Errorf("11.1.61 publishes a standalone SettingLocale answer (%q) no standalone build could measure", v)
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
// branches to each release's own classes: 11.1.61's ClientInfo declares a
// Matter/Thread subtype 10.6.109's does not, and a consumer of the floor
// must not be told such clients exist there.
func TestPublishedDeclaredBranchesArePerRelease(t *testing.T) {
	floor, current := BehaviorFor("10.6.109"), BehaviorFor("11.1.61")
	if got, want := floor.Branches["ClientInfo"], []string{"type=VPN", "type=WIRED", "type=WIRELESS"}; !slices.Equal(got, want) {
		t.Errorf("10.6.109 ClientInfo branches = %v, want %v", got, want)
	}
	if !slices.Contains(current.Branches["ClientInfo"], "type=MATTER_THREAD") {
		t.Errorf("11.1.61 ClientInfo branches = %v, want type=MATTER_THREAD among them", current.Branches["ClientInfo"])
	}
	if got := current.AppliesWhen["FirewallPolicy"]["destination.ips"]; !slices.Equal(got, []string{"destination.matching_target=IP"}) {
		t.Errorf("11.1.61 FirewallPolicy destination.ips applies when %v", got)
	}
}

// TestPublishedV2EnumVocabularies pins enum spellings measured 2026-12-05 on
// both releases, each a field a consumer validates before a write. DNS
// records take all seven record types and NAT all three types as spelled.
// Firewall policy schedule days are lowercase on the wire: "MON" is stored
// but reads back as "mon", so only the lowercase spellings are published as
// the validator. Traffic route ip_version takes only "v4" and "v6".
func TestPublishedV2EnumVocabularies(t *testing.T) {
	for _, r := range []string{FloorVersion, UnifiVersion} {
		enums := BehaviorFor(r).FieldEnums
		for _, tc := range []struct {
			resource, path string
			roundTrip      []string
		}{
			{"DNSRecord", "record_type", []string{"A", "AAAA", "CNAME", "MX", "NS", "SRV", "TXT"}},
			{"Nat", "type", []string{"DNAT", "MASQUERADE", "SNAT"}},
			{"FirewallPolicy", "action", []string{"ALLOW", "BLOCK", "REJECT"}},
			{"TrafficRoute", "ip_addresses[].ip_version", []string{"v4", "v6"}},
		} {
			v := enums[tc.resource][tc.path]
			for _, s := range tc.roundTrip {
				if v.Accepted[s] != s {
					t.Errorf("%s %s.%s: %q reads back as %q, want it to round-trip", r, tc.resource, tc.path, s, v.Accepted[s])
				}
			}
			if len(v.Unmeasured) > 0 {
				t.Errorf("%s %s.%s leaves %v unmeasured", r, tc.resource, tc.path, v.Unmeasured)
			}
		}
		days := enums["FirewallPolicy"]["schedule.repeat_on_days"]
		if days.Accepted["MON"] != "mon" || days.Accepted["mon"] != "mon" {
			t.Errorf("%s schedule.repeat_on_days MON -> %q, mon -> %q, want both read back as mon", r, days.Accepted["MON"], days.Accepted["mon"])
		}
		if !slices.Contains(enums["TrafficRoute"]["ip_addresses[].ip_version"].Refused, "V4") {
			t.Errorf("%s TrafficRoute ip_version does not publish V4 as refused", r)
		}
	}
	if got := FieldValidationPatterns["FirewallPolicySchedule"]["repeat_on_days"]; got != "fri|mon|sat|sun|thu|tue|wed" {
		t.Errorf("FirewallPolicySchedule.repeat_on_days validator = %q", got)
	}
	if got := FieldValidationPatterns["DNSRecord"]["record_type"]; got != "A|AAAA|CNAME|MX|NS|SRV|TXT" {
		t.Errorf("DNSRecord.record_type validator = %q", got)
	}
}

// TestPublishedOSPFAuthenticationIsOpen pins the OSPF interface
// authentication_type as unpublished. Measured 2026-12-05 on both releases,
// off is stored and the uppercase constants are refused, but md5 and
// plain_text need an authentication key the probe does not send, so whether
// they are taken is unknown. A validator of "off" alone would reject them.
func TestPublishedOSPFAuthenticationIsOpen(t *testing.T) {
	for _, r := range []string{FloorVersion, UnifiVersion} {
		v := BehaviorFor(r).FieldEnums["OSPFRouter"]["interfaces[].authentication_type"]
		if v.Accepted["off"] != "off" {
			t.Errorf("%s OSPF authentication_type off reads back as %q", r, v.Accepted["off"])
		}
		if !slices.Equal(v.Unmeasured, []string{"MD5", "PLAIN_TEXT"}) {
			t.Errorf("%s OSPF authentication_type unmeasured = %v, want [MD5 PLAIN_TEXT]", r, v.Unmeasured)
		}
	}
	if got, ok := FieldValidationPatterns["OSPFRouterInterfaces"]["authentication_type"]; ok {
		t.Errorf("OSPFRouterInterfaces.authentication_type has validator %q", got)
	}
}

// TestPublishedNatProtocolIsAnOpenSet pins the NAT protocol verdicts,
// measured 2026-12-05 on both releases. Every protocol name the firewall
// declares is stored, the IPv6-only ones under IPV6, and so is every bare
// number tried, 256 included. A list could not describe that, so the facts
// are value verdicts and no validator is published.
func TestPublishedNatProtocolIsAnOpenSet(t *testing.T) {
	for _, r := range []string{FloorVersion, UnifiVersion} {
		b := BehaviorFor(r)
		got := b.ValueVerdicts["Nat"]["protocol"]
		for _, p := range []string{"all", "tcp", "udp", "tcp_udp", "icmp", "icmpv6", "gre", "0", "6", "17", "255", "256"} {
			if got[p] != "stored" {
				t.Errorf("%s Nat protocol %q = %q, want stored", r, p, got[p])
			}
		}
		if _, ok := b.FieldEnums["Nat"]["protocol"]; ok {
			t.Errorf("%s publishes Nat protocol as a closed vocabulary", r)
		}
	}
	if got, ok := FieldValidationPatterns["Nat"]["protocol"]; ok {
		t.Errorf("Nat.protocol has validator %q", got)
	}
}

// TestPublishedWireGuardPresharedKey pins the WireGuard peer preshared_key
// facts, measured 2026-12-05 on both releases. Every key shape tried is
// stored, the controller does not check it is 32 bytes of base64, and an
// empty key reads back as no key. A read leaves the key out while none is
// set. On 11.1.61 an empty, omitted or null key clears a set one; the
// clearing table is the captured release's, so it is read from the wire
// contract.
func TestPublishedWireGuardPresharedKey(t *testing.T) {
	for _, r := range []string{FloorVersion, UnifiVersion} {
		b := BehaviorFor(r)
		got := b.ValueVerdicts["WireGuardPeer"]["preshared_key"]
		for _, shape := range []string{"32-byte base64", "16-byte base64", "48-byte base64", "32-byte base64url", "44 characters, not base64"} {
			if got[shape] != "stored" {
				t.Errorf("%s preshared_key %s = %q, want stored", r, shape, got[shape])
			}
		}
		if got["empty string"] != "stored, read back as key absent" {
			t.Errorf("%s preshared_key empty string = %q", r, got["empty string"])
		}
		if !slices.Equal(b.AbsentWhenUnset["WireGuardPeer"], []string{"preshared_key"}) {
			t.Errorf("%s WireGuardPeer absent when unset = %v", r, b.AbsentWhenUnset["WireGuardPeer"])
		}
	}

	c, err := wirecontract.Load()
	if err != nil {
		t.Fatal(err)
	}
	var empty map[string]map[string]string
	if err := json.Unmarshal(c.Behavior["unifi.WireGuardPeer"]["empty"], &empty); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"empty": "EMPTY-CLEARS", "omit": "OMIT-CLEARS", "null": "NULL-CLEARS"}
	if got := empty["preshared_key"]; !maps.Equal(got, want) {
		t.Errorf("%s WireGuardPeer preshared_key clearing = %v, want %v", c.Provenance.BehaviorControllerVersion, got, want)
	}
}

// TestPublishedWireGuardClientApplicability pins what the applicability
// sweeps measured 2026-12-05 on the WireGuard client branches, which
// 11.0.104 had no measurement of before. A manual-mode client refuses
// wireguard_client_preshared_key_enabled without a key on both releases.
// The controller fills in the routing table and the WireGuard id on its own,
// a file-mode client also gets an ip_subnet, and Network 11 also assigns a
// firewall zone. A file-mode client validates the peer port.
func TestPublishedWireGuardClientApplicability(t *testing.T) {
	const (
		manual = "purpose=vpn-client,vpn_type=wireguard-client,wireguard_client_mode=manual"
		file   = "purpose=vpn-client,vpn_type=wireguard-client,wireguard_client_mode=file"
	)
	for _, tc := range []struct {
		release              string
		manualFill, fileFill []string
	}{
		{FloorVersion, []string{"routing_table_id", "wireguard_id"}, []string{"ip_subnet", "routing_table_id", "wireguard_id"}},
		{UnifiVersion, []string{"firewall_zone_id", "routing_table_id", "wireguard_id"}, []string{"firewall_zone_id", "ip_subnet", "routing_table_id", "wireguard_id"}},
	} {
		b := BehaviorFor(tc.release)
		for _, k := range []string{manual, file} {
			if !slices.Contains(b.Branches["Network"], k) {
				t.Errorf("%s Network branches lack %s", tc.release, k)
			}
		}
		if got := b.ControllerPopulates["Network"][manual]; !slices.Equal(got, tc.manualFill) {
			t.Errorf("%s %s controller populates %v, want %v", tc.release, manual, got, tc.manualFill)
		}
		if got := b.ControllerPopulates["Network"][file]; !slices.Equal(got, tc.fileFill) {
			t.Errorf("%s %s controller populates %v, want %v", tc.release, file, got, tc.fileFill)
		}
		outcomes := b.FieldOutcomes["Network"]
		if got, want := outcomes[manual]["wireguard_client_preshared_key_enabled"], "refused 400 api.err.WireguardInvalidKey (sent true)"; got != want {
			t.Errorf("%s %s preshared_key_enabled = %q, want %q", tc.release, manual, got, want)
		}
		if got := outcomes[file]["wireguard_client_peer_port invalid"]; got != "refused 400 api.err.InvalidValue (sent -1)" {
			t.Errorf("%s %s peer_port invalid = %q", tc.release, file, got)
		}
		if !slices.Contains(b.ValidatedOn["Network"]["wireguard_client_peer_port"], file) {
			t.Errorf("%s does not publish wireguard_client_peer_port as validated on %s", tc.release, file)
		}
		if !slices.Contains(b.SecretInClear["Network"], "x_wireguard_private_key") {
			t.Errorf("%s does not publish x_wireguard_private_key as returned in the clear", tc.release)
		}
	}
}

// TestPublishedGlobalConfigNetworkSideEffects pins what the mirrors probe
// measured 2026-12-17 on both releases, writing every value of each field.
// No scope field of the global network configuration is one stored value
// with another field, but two change other endpoints one way:
// mdns_enabled_for rewrites the mDNS setting and the LAN network, and
// default_security_posture rewrites the global_network setting. v1 refuses
// even an unchanged rewrite of that one, so the setting cannot write it,
// while the mDNS setting stores its own fields.
func TestPublishedGlobalConfigNetworkSideEffects(t *testing.T) {
	for _, r := range []string{FloorVersion, UnifiVersion} {
		b := BehaviorFor(r)
		for field, mirror := range b.Mirrors["GlobalConfigNetwork"] {
			if mirror != "none" {
				t.Errorf("%s GlobalConfigNetwork.%s mirrors %s", r, field, mirror)
			}
		}
		effects := b.SideEffects["GlobalConfigNetwork"]
		if got, want := effects["mdns_enabled_for"], "Network.mdns_enabled,Network.setting_preference,SettingMdns.enabled_for,SettingMdns.enabled_for_network_ids"; got != want {
			t.Errorf("%s mdns_enabled_for side effects = %q, want %q", r, got, want)
		}
		if got, want := effects["default_security_posture"], "SettingGlobalNetwork.default_security_posture"; got != want {
			t.Errorf("%s default_security_posture side effects = %q, want %q", r, got, want)
		}
		sww := b.StoredWhenWritten
		if got, want := sww["SettingGlobalNetwork"]["default_security_posture"], `refused 400 api.err.Invalid (sent "ALLOW_ALL", the value global_network holds, unchanged)`; got != want {
			t.Errorf("%s v1 default_security_posture rewrite = %q, want %q", r, got, want)
		}
		for _, k := range []string{"enabled_for", "enabled_for_network_ids"} {
			if got := sww["SettingMdns"][k]; !strings.HasPrefix(got, "stored (") {
				t.Errorf("%s v1 mdns %s rewrite = %q, want stored", r, k, got)
			}
		}
	}
}
