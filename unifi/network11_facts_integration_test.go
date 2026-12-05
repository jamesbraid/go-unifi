//go:build integration

package unifi

import (
	"context"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ubiquiti-community/go-unifi/internal/behavior"
	"github.com/ubiquiti-community/go-unifi/internal/controllertest"
)

// These probes measure the write rules a Terraform provider hit on Network
// 11 and needs per release: what a WAN create needs for its load-balance
// type, how IGMP snooping's querier mode constrains a write, whether the
// locale setting is writable, what a dynamic-routing site-to-site tunnel
// needs as its local address, whether bgp/config is served, and what makes
// two NAT creates collide.
//
// Each probe logs every observation as a FACT line and compares it with the
// answer recorded for the lane it runs on. A lane with no recorded answer
// fails with UNPINNED, listing what it saw, so a new release or harness is
// measured once and then held.

// lane names the harness a run is on, which is what decides the answers:
// the same Network release can behave differently inside UniFi OS.
func lane() string {
	if h := os.Getenv("UNIFI_TEST_HARNESS"); h != "" {
		return h
	}
	return "network"
}

// verdict reduces a write's reply to what the facts below record: stored,
// or rejected with the controller's reason.
func verdict(status int, body any) string {
	if status/100 == 2 {
		return "stored"
	}
	// v2 endpoints carry the reason as a top-level code, which v1ErrCode
	// does not read (it answers "no reason given"), so look there first.
	if m, _ := body.(map[string]any); m != nil {
		if code, _ := m["code"].(string); code != "" {
			return fmt.Sprintf("rejected %d %s", status, code)
		}
	}
	if code := v1ErrCode(body); code != "" {
		return fmt.Sprintf("rejected %d %s", status, code)
	}
	return fmt.Sprintf("rejected %d", status)
}

// checkFacts compares what a probe saw with the answers recorded for this
// lane. A case missing from the recording fails as UNPINNED.
func checkFacts(t *testing.T, probe string, running string, got map[string]string, recorded map[string]map[string]string) {
	t.Helper()
	for _, k := range sortedKeys(got) {
		t.Logf("FACT %s [%s, Network %s] %s: %s", probe, lane(), running, k, got[k])
	}
	want, ok := recorded[lane()]
	if !ok {
		t.Errorf("UNPINNED %s on lane %s (Network %s): record %v", probe, lane(), running, got)
		return
	}
	for _, k := range sortedKeys(got) {
		if w, ok := want[k]; !ok {
			t.Errorf("UNPINNED %s on lane %s: %s = %q", probe, lane(), k, got[k])
		} else if !strings.HasPrefix(got[k], w) {
			t.Errorf("%s on lane %s: %s = %q, recorded %q", probe, lane(), k, got[k], w)
		}
	}
}

func sortedKeys(m map[string]string) []string {
	return slices.Sorted(maps.Keys(m))
}

// TestIntegrationWANLoadBalanceOnCreate measures what a new purpose=wan
// network needs for wan_load_balance_type: the field omitted, empty, and
// each allowed value, with weighted also tried with and without a weight.
// It records what each create stores, so a consumer can fill the field only
// where the running release needs it.
func TestIntegrationWANLoadBalanceOnCreate(t *testing.T) {
	ctx, c, s := controllertest.MutatingHarness(t, 15*time.Minute)
	running := runningControllerVersion(ctx, t, s, c.Site)

	cases := []struct {
		name  string
		extra map[string]any
		omit  bool
	}{
		{name: "omitted", omit: true},
		{name: "empty", extra: map[string]any{"wan_load_balance_type": ""}},
		{name: "failover-only", extra: map[string]any{"wan_load_balance_type": "failover-only"}},
		{name: "weighted", extra: map[string]any{"wan_load_balance_type": "weighted"}},
		{name: "weighted+weight", extra: map[string]any{"wan_load_balance_type": "weighted", "wan_load_balance_weight": 50}},
	}
	got := map[string]string{}
	for i, tc := range cases {
		octet := 140 + i
		doc := map[string]any{
			"name": "lb-probe-" + tc.name, "purpose": PurposeWAN, "enabled": true,
			"wan_networkgroup": wanNetworkGroups[1+i%8], "wan_type": "static", "wan_type_v6": "disabled",
			"wan_ip": fmt.Sprintf("203.0.%d.2", octet), "wan_netmask": "255.255.255.0",
			"wan_gateway": fmt.Sprintf("203.0.%d.1", octet), "wan_dns1": fmt.Sprintf("203.0.%d.53", octet),
			"report_wan_event": false,
		}
		for k, v := range tc.extra {
			doc[k] = v
		}
		body, status, err := s.PostJSON(ctx, "/api/s/"+c.Site+"/rest/networkconf", doc)
		if status == 0 {
			t.Fatalf("transport: %v", err)
		}
		v := verdict(status, body)
		if status/100 == 2 {
			id := objectID(firstData(t, body))
			stored := fetchNetwork(ctx, t, s, c.Site, id)
			v = fmt.Sprintf("stored type=%v weight=%v", stored["wan_load_balance_type"], stored["wan_load_balance_weight"])
			deleteNetwork(ctx, t, s, c.Site, id)
		}
		got[tc.name] = v
	}

	// Measured 2026-11-28 (forge run 2711). Network 11 refuses a WAN create
	// with no load-balance type; 10.6.109 stores one with the type unset.
	// Every release refuses "" and a weighted type with no weight.
	checkFacts(t, "WANLoadBalanceOnCreate", running, got, map[string]map[string]string{
		"network": {
			"omitted":         "stored type=<nil>",
			"empty":           "rejected 400 api.err.InvalidValue",
			"failover-only":   "stored type=failover-only weight=<nil>",
			"weighted":        "rejected 400 api.err.MissingLoadBalancingWeight",
			"weighted+weight": "stored type=weighted weight=50",
		},
		"uos": {
			"omitted":         "stored type=<nil>",
			"empty":           "rejected 400 api.err.InvalidValue",
			"failover-only":   "stored type=failover-only weight=<nil>",
			"weighted":        "rejected 400 api.err.MissingLoadBalancingWeight",
			"weighted+weight": "stored type=weighted weight=50",
		},
		"uos-seeded": {
			"omitted":         "rejected 400 api.err.WanLoadBalanceTypeMissing",
			"empty":           "rejected 400 api.err.InvalidValue",
			"failover-only":   "stored type=failover-only weight=<nil>",
			"weighted":        "rejected 400 api.err.MissingLoadBalancingWeight",
			"weighted+weight": "stored type=weighted weight=50",
		},
	})
}

// TestIntegrationIgmpSnoopingQuerier measures the querier fields' factory
// defaults and which writes the querier mode refuses: the masked write a
// provider sends (enabled and network_ids only), one naming querier_mode
// OFF, and PRIMARY_AND_FAILOVER without a primary querier.
func TestIntegrationIgmpSnoopingQuerier(t *testing.T) {
	ctx, c, s := controllertest.MutatingHarness(t, 15*time.Minute)
	running := runningControllerVersion(ctx, t, s, c.Site)
	getPath := "/api/s/" + c.Site + "/get/setting/igmp_snooping"
	putPath := "/api/s/" + c.Site + "/set/setting/igmp_snooping"

	read := func() map[string]any {
		body, status, err := s.GetJSON(ctx, getPath)
		if err != nil || status != 200 {
			t.Fatalf("GET %s: HTTP %d: %v", getPath, status, err)
		}
		return firstData(t, body)
	}
	original := read()
	t.Cleanup(func() {
		s.PutJSON(context.WithoutCancel(ctx), putPath, original) //nolint:errcheck
	})

	lan := firstCorporateNetworkID(ctx, t, s, c.Site)
	got := map[string]string{
		"default querier_mode":     fmt.Sprint(original["querier_mode"]),
		"default primary_querier":  fmt.Sprint(original["primary_querier"]),
		"default failover_querier": fmt.Sprint(original["failover_querier"]),
	}
	writes := []struct {
		name string
		doc  map[string]any
	}{
		{"masked enabled+network_ids", map[string]any{"key": "igmp_snooping", "enabled": true, "network_ids": []string{lan}}},
		{"querier_mode OFF", map[string]any{"key": "igmp_snooping", "enabled": true, "network_ids": []string{lan}, "querier_mode": "OFF"}},
		{"PRIMARY_AND_FAILOVER without primary", map[string]any{"key": "igmp_snooping", "enabled": true, "network_ids": []string{lan}, "querier_mode": "PRIMARY_AND_FAILOVER"}},
	}
	for _, w := range writes {
		body, status, err := s.PutJSON(ctx, putPath, w.doc)
		if status == 0 {
			t.Fatalf("transport: %v", err)
		}
		v := verdict(status, body)
		if status/100 == 2 {
			v += fmt.Sprintf(" querier_mode=%v", read()["querier_mode"])
		}
		got[w.name] = v
		s.PutJSON(ctx, putPath, original) //nolint:errcheck // reset between writes
	}

	if behaviorWriteRequested() {
		recordIgmpQuerier(t, ctx, s, c.Site, running, original,
			strings.Contains(got["masked enabled+network_ids"], "PrimaryAndFailoverRequiresPrimaryQuerierCandidate"))
	}

	// Measured 2026-11-28 (forge run 2711). Every release defaults to
	// PRIMARY_AND_FAILOVER with no querier named. Network 11 then refuses an
	// enabling write that leaves the mode there without a primary querier,
	// the masked write included; naming querier_mode OFF is accepted.
	checkFacts(t, "IgmpSnoopingQuerier", running, got, map[string]map[string]string{
		"network": {
			"default querier_mode":                 "PRIMARY_AND_FAILOVER",
			"default primary_querier":              "<nil>",
			"default failover_querier":             "<nil>",
			"masked enabled+network_ids":           "stored querier_mode=PRIMARY_AND_FAILOVER",
			"querier_mode OFF":                     "stored querier_mode=OFF",
			"PRIMARY_AND_FAILOVER without primary": "stored querier_mode=PRIMARY_AND_FAILOVER",
		},
		"uos": {
			"default querier_mode":                 "PRIMARY_AND_FAILOVER",
			"default primary_querier":              "<nil>",
			"default failover_querier":             "<nil>",
			"masked enabled+network_ids":           "stored querier_mode=PRIMARY_AND_FAILOVER",
			"querier_mode OFF":                     "stored querier_mode=OFF",
			"PRIMARY_AND_FAILOVER without primary": "stored querier_mode=PRIMARY_AND_FAILOVER",
		},
		"uos-seeded": {
			"default querier_mode":                 "PRIMARY_AND_FAILOVER",
			"default primary_querier":              "<nil>",
			"default failover_querier":             "<nil>",
			"masked enabled+network_ids":           "rejected 400 api.err.PrimaryAndFailoverRequiresPrimaryQuerierCandidate",
			"querier_mode OFF":                     "stored querier_mode=OFF",
			"PRIMARY_AND_FAILOVER without primary": "rejected 400 api.err.PrimaryAndFailoverRequiresPrimaryQuerierCandidate",
		},
	})
}

// TestIntegrationLocaleWrite measures whether the locale setting accepts a
// timezone write, and whether its read carries attr_no_edit.
func TestIntegrationLocaleWrite(t *testing.T) {
	ctx, c, s := controllertest.MutatingHarness(t, 10*time.Minute)
	running := runningControllerVersion(ctx, t, s, c.Site)
	getPath := "/api/s/" + c.Site + "/get/setting/locale"
	putPath := "/api/s/" + c.Site + "/set/setting/locale"

	body, status, err := s.GetJSON(ctx, getPath)
	if err != nil || status != 200 {
		t.Fatalf("GET %s: HTTP %d: %v", getPath, status, err)
	}
	original := firstData(t, body)
	t.Cleanup(func() {
		s.PutJSON(context.WithoutCancel(ctx), putPath, original) //nolint:errcheck
	})

	zone := "Europe/Berlin"
	if original["timezone"] == zone {
		zone = "America/Denver"
	}
	reply, st, err := s.PutJSON(ctx, putPath, map[string]any{"key": "locale", "timezone": zone})
	if st == 0 {
		t.Fatalf("transport: %v", err)
	}
	got := map[string]string{
		"attr_no_edit":   fmt.Sprint(original["attr_no_edit"]),
		"timezone write": verdict(st, reply),
	}
	if behaviorWriteRequested() {
		platform, outcome := "standalone", "accepted"
		if onUOSHarness() || onSeededHarness() {
			platform = "unifi-os"
		}
		if st/100 != 2 {
			outcome = strings.TrimPrefix(verdict(st, reply), "rejected ")
		}
		root, _, _ := behaviorGate(ctx, t, s, c.Site)
		mergeBehaviorArtifact(t, root, running, func(a *behavior.Artifact) {
			if a.Writes == nil {
				a.Writes = map[string]behavior.WriteContract{}
			}
			w := a.Writes["SettingLocale"]
			if w.RefusedOnPlatform == nil {
				w.RefusedOnPlatform = map[string]string{}
			}
			w.RefusedOnPlatform[platform] = outcome
			a.Writes["SettingLocale"] = w
		})
		t.Logf("recorded SettingLocale on %s: %s", platform, outcome)
	}

	// Measured 2026-11-28 (forge run 2711): a platform rule, not a release
	// one. Inside UniFi OS the console owns the timezone and the write is
	// refused even on Network 10.6.109, though the read carries no
	// attr_no_edit; the standalone controller stores it.
	checkFacts(t, "LocaleWrite", running, got, map[string]map[string]string{
		"network":    {"attr_no_edit": "<nil>", "timezone write": "stored"},
		"uos":        {"attr_no_edit": "<nil>", "timezone write": "rejected 400 api.err.NoEdit"},
		"uos-seeded": {"attr_no_edit": "<nil>", "timezone write": "rejected 400 api.err.NoEdit"},
	})
}

// TestIntegrationSiteVPNDynamicRoutingLocalIP measures what a dynamic-routing
// IPsec site-to-site create needs as its local address: none, "any", an
// address the site does not own, and the site's own static WAN address.
func TestIntegrationSiteVPNDynamicRoutingLocalIP(t *testing.T) {
	ctx, c, s := controllertest.MutatingHarness(t, 15*time.Minute)
	running := runningControllerVersion(ctx, t, s, c.Site)

	wan, err := ensureStaticWAN(ctx, t, s, c.Site)
	if err != nil {
		t.Fatalf("seed a static WAN for the tunnel's local address: %v", err)
	}

	base := func(name, peer string) map[string]any {
		return map[string]any{
			"name": name, "purpose": PurposeSiteVPN, "enabled": true,
			"vpn_type": "ipsec-vpn", "ipsec_interface": wan.Interface, "ipsec_peer_ip": peer,
			"ipsec_key_exchange": "ikev2", "x_ipsec_pre_shared_key": "s3cret-psk", "ipsec_profile": "customized",
			"ipsec_encryption": "aes256", "ipsec_hash": "sha256", "ipsec_dh_group": 14,
			"ipsec_esp_encryption": "aes256", "ipsec_esp_hash": "sha256", "ipsec_esp_dh_group": 14,
			"ipsec_dynamic_routing": true, "remote_vpn_subnets": []string{},
		}
	}
	// Which addresses count as the site's own: a second static WAN's,
	// named with and without its own interface, and a LAN gateway address.
	// ensureStaticWAN always uses the same /24, which a second WAN may not
	// share (api.err.DuplicateWanIpInOtherConfiguration), so the second one
	// gets its own.
	wan2 := secondStaticWAN(ctx, t, s, c.Site)
	lanGateway := strings.SplitN(corporateSubnet(ctx, t, s, c.Site), "/", 2)[0]

	cases := []struct {
		name    string
		source  string // the SourceVerdictsWhen key this case records
		localIP any
		iface   string
	}{
		{"local ip omitted", "omitted", nil, ""},
		{"local ip any", "any", "any", ""},
		{"local ip not owned", "unowned address", "198.51.100.7", ""},
		{"local ip is the static WAN", "static WAN address", wan.IP, ""},
		{"local ip is a second static WAN, interface the first", "another WAN's address", wan2.IP, ""},
		{"local ip and interface are the second static WAN", "static WAN address on its own interface", wan2.IP, wan2.Interface},
		{"local ip is a LAN gateway", "LAN gateway address", lanGateway, ""},
	}
	got := map[string]string{}
	sources := map[string]string{}
	for i, tc := range cases {
		doc := base("dynroute-"+fmt.Sprint(i), fmt.Sprintf("203.0.113.%d", 70+i))
		if tc.localIP != nil {
			doc["ipsec_local_ip"] = tc.localIP
		}
		if tc.iface != "" {
			doc["ipsec_interface"] = tc.iface
		}
		body, status, err := s.PostJSON(ctx, "/api/s/"+c.Site+"/rest/networkconf", doc)
		if status == 0 {
			t.Fatalf("transport: %v", err)
		}
		got[tc.name] = verdict(status, body)
		sources[tc.source] = strings.TrimPrefix(got[tc.name], "rejected ")
		if status/100 == 2 {
			deleteNetwork(ctx, t, s, c.Site, objectID(firstData(t, body)))
		}
	}

	if behaviorWriteRequested() {
		const branch = "ipsec_dynamic_routing=true,purpose=site-vpn,vpn_type=ipsec-vpn"
		root, _, _ := behaviorGate(ctx, t, s, c.Site)
		mergeBehaviorArtifact(t, root, running, func(a *behavior.Artifact) {
			if a.Writes == nil {
				a.Writes = map[string]behavior.WriteContract{}
			}
			w := a.Writes["Network"]
			if w.SourceVerdictsWhen == nil {
				w.SourceVerdictsWhen = map[string]map[string]map[string]string{}
			}
			w.SourceVerdictsWhen[branch] = map[string]map[string]string{"ipsec_local_ip": sources}
			a.Writes["Network"] = w
		})
		t.Logf("recorded Network %s ipsec_local_ip verdicts: %v", branch, sources)
	}
	// Measured 2026-11-28 (forge runs 2711, 2725): every release refuses
	// "any" and an address the site does not own, and stores the site's own
	// static WAN address. Network 11 also refuses a create that names no
	// local address; 10.6.109 stores it. Measured 2026-12-05 on
	// every lane: any address the site owns is accepted, whichever
	// interface the tunnel names. That includes a second WAN's address, with
	// the first WAN's interface or its own, and a LAN gateway address.
	checkFacts(t, "SiteVPNDynamicRoutingLocalIP", running, got, map[string]map[string]string{
		"uos-seeded": {
			"local ip omitted":           "rejected 400 api.err.IpsecDynamicRoutingRequiresLocalIPAddress",
			"local ip any":               "rejected 400 api.err.IpsecDynamicRoutingRequiresLocalIPAddress",
			"local ip not owned":         "rejected 400 api.err.UnrecognizedLocalIp",
			"local ip is the static WAN": "stored",
			"local ip is a second static WAN, interface the first": "stored",
			"local ip and interface are the second static WAN":     "stored",
			"local ip is a LAN gateway":                            "stored",
		},
		"network": {
			"local ip omitted":           "stored",
			"local ip any":               "rejected 400 api.err.IpsecDynamicRoutingRequiresLocalIPAddress",
			"local ip not owned":         "rejected 400 api.err.UnrecognizedLocalIp",
			"local ip is the static WAN": "stored",
			"local ip is a second static WAN, interface the first": "stored",
			"local ip and interface are the second static WAN":     "stored",
			"local ip is a LAN gateway":                            "stored",
		},
		"uos": {
			"local ip omitted":           "stored",
			"local ip any":               "rejected 400 api.err.IpsecDynamicRoutingRequiresLocalIPAddress",
			"local ip not owned":         "rejected 400 api.err.UnrecognizedLocalIp",
			"local ip is the static WAN": "stored",
			"local ip is a second static WAN, interface the first": "stored",
			"local ip and interface are the second static WAN":     "stored",
			"local ip is a LAN gateway":                            "stored",
		},
	})
}

// TestIntegrationBGPConfigServed measures whether bgp/config answers at all
// on a site with no gateway, which decides whether a consumer can expect an
// error or a document.
func TestIntegrationBGPConfigServed(t *testing.T) {
	ctx, c, s := controllertest.MutatingHarness(t, 10*time.Minute)
	running := runningControllerVersion(ctx, t, s, c.Site)
	path := "/v2/api/site/" + c.Site + "/bgp/config"

	body, status, _ := s.GetJSON(ctx, path)
	got := map[string]string{"GET with no gateway": fmt.Sprintf("HTTP %d %s", status, v1ErrCode(body))}
	reply, st, _ := s.PostJSON(ctx, path, map[string]any{
		"frr_bgpd_config": "router bgp 65001\n", "uploaded_file_name": "probe.conf",
	})
	got["POST with no gateway"] = verdict(st, reply)
	// Measured 2026-11-28 (forge run 2725): on every lane the collection
	// reads (HTTP 200) and a write without a BGP-capable gateway is refused
	// as not found (HTTP 404). Served for reading, refused for writing.
	checkFacts(t, "BGPConfigServed", running, got, map[string]map[string]string{
		"network":    {"GET with no gateway": "HTTP 200", "POST with no gateway": "rejected 404"},
		"uos":        {"GET with no gateway": "HTTP 200", "POST with no gateway": "rejected 404"},
		"uos-seeded": {"GET with no gateway": "HTTP 200", "POST with no gateway": "rejected 404"},
	})
}

// TestIntegrationNatCreateCollision measures what makes two NAT creates
// collide: the same MASQUERADE rule twice with no rule_index, then twice with
// distinct explicit indexes, and the site's rules before any of them, to see
// whether the site starts with some.
func TestIntegrationNatCreateCollision(t *testing.T) {
	ctx, c, s := controllertest.MutatingHarness(t, 10*time.Minute)
	running := runningControllerVersion(ctx, t, s, c.Site)
	path := "/v2/api/site/" + c.Site + "/nat"
	wanID := ensureWANNetwork(ctx, t, s, c.Site)

	existing, _, _ := s.GetJSON(ctx, path)
	t.Logf("NAT rules on the site before the probe: %s", jsonText(existing))

	filter := func() map[string]any {
		return map[string]any{"filter_type": "NONE", "firewall_group_ids": []string{}, "invert_address": false, "invert_port": false}
	}
	rule := func(desc string, index any) map[string]any {
		doc := map[string]any{
			"enabled": true, "type": "MASQUERADE", "ip_version": "IPV4", "protocol": "all",
			"out_interface": wanID, "description": desc,
			"source_filter": filter(), "destination_filter": filter(),
		}
		if index != nil {
			doc["rule_index"] = index
		}
		return doc
	}
	got := map[string]string{"rules before": fmt.Sprint(len(asSlice(existing)))}
	for _, c := range []struct {
		name  string
		index any
	}{
		{"first", nil}, {"second", nil}, {"indexed 30001", 30001}, {"indexed 30002", 30002},
	} {
		name := c.name
		body, status, err := s.PostJSON(ctx, path, rule("nat-collide-"+name, c.index))
		if status == 0 {
			t.Fatalf("transport: %v", err)
		}
		v := verdict(status, body)
		if status/100 == 2 {
			created := firstData(t, body)
			v = fmt.Sprintf("stored rule_index=%v", created["rule_index"])
			id := objectID(created)
			t.Cleanup(func() { s.DeleteJSON(context.WithoutCancel(ctx), path+"/"+id) }) //nolint:errcheck
		} else {
			t.Logf("%s create refused: %s", name, jsonText(body))
		}
		got[name+" create"] = v
	}
	// Measured 2026-11-28 (forge run 2725), the same on every lane: a create
	// with no rule_index is stored with none, and a second one is refused as
	// "duplicate rule_index", on a site that started with no rules. Creates
	// that each name a distinct rule_index are all stored. A caller must
	// send a unique rule_index for every rule after the first.
	checkFacts(t, "NatCreateCollision", running, got, map[string]map[string]string{
		"network": {
			"rules before":         "0",
			"first create":         "stored rule_index=<nil>",
			"second create":        "rejected 400 api.err.NatRuleInvalidParameters",
			"indexed 30001 create": "stored rule_index=30001",
			"indexed 30002 create": "stored rule_index=30002",
		},
		"uos": {
			"rules before":         "0",
			"first create":         "stored rule_index=<nil>",
			"second create":        "rejected 400 api.err.NatRuleInvalidParameters",
			"indexed 30001 create": "stored rule_index=30001",
			"indexed 30002 create": "stored rule_index=30002",
		},
		"uos-seeded": {
			"rules before":         "0",
			"first create":         "stored rule_index=<nil>",
			"second create":        "rejected 400 api.err.NatRuleInvalidParameters",
			"indexed 30001 create": "stored rule_index=30001",
			"indexed 30002 create": "stored rule_index=30002",
		},
	})
}

// firstCorporateNetworkID returns the site's first corporate network.
func firstCorporateNetworkID(ctx context.Context, t *testing.T, s *controllertest.Session, site string) string {
	t.Helper()
	nets, err := listNetworks(ctx, s, site)
	if err != nil {
		t.Fatalf("list networkconf: %v", err)
	}
	for _, n := range nets {
		if p, _ := n["purpose"].(string); p == PurposeCorporate {
			if id := objectID(n); id != "" {
				return id
			}
		}
	}
	t.Fatalf("site %s has no corporate network", site)
	return ""
}

// TestIntegrationNatRuleIndexRange measures which rule_index values a user
// NAT rule accepts, and what happens to one outside the range: refused,
// stored as written, or stored as something else. The SDK's validator,
// [0-9]+, was written by hand, so a consumer that allocates indexes needs
// the measured range instead.
func TestIntegrationNatRuleIndexRange(t *testing.T) {
	ctx, c, s := controllertest.MutatingHarness(t, 15*time.Minute)
	running := runningControllerVersion(ctx, t, s, c.Site)
	path := "/v2/api/site/" + c.Site + "/nat"
	wanID := ensureWANNetwork(ctx, t, s, c.Site)

	filter := func() map[string]any {
		return map[string]any{"filter_type": "NONE", "firewall_group_ids": []string{}, "invert_address": false, "invert_port": false}
	}
	got := map[string]string{}
	accepted := map[int64]bool{} // measured index -> stored as written
	for _, index := range []int64{
		-1, 0, 1, 999, 1000, 9999, 10000, 19999, 20000, 29999, 30000, 39999, 40000, 99999,
		1_000_000, 1_000_000_000, 1<<31 - 1, 1 << 31,
	} {
		doc := map[string]any{
			"enabled": true, "type": "MASQUERADE", "ip_version": "IPV4", "protocol": "all",
			"out_interface": wanID, "description": fmt.Sprintf("nat-range-%d", index), "rule_index": index,
			"source_filter": filter(), "destination_filter": filter(),
		}
		body, status, err := s.PostJSON(ctx, path, doc)
		if status == 0 {
			t.Fatalf("transport: %v", err)
		}
		v := verdict(status, body)
		if status/100 != 2 {
			t.Logf("rule_index %d refused: %s", index, jsonText(body))
		}
		if status/100 == 2 {
			created := firstData(t, body)
			id := objectID(created)
			stored, _, _ := s.GetJSON(ctx, path)
			for _, item := range asSlice(stored) {
				if m, _ := item.(map[string]any); m != nil && objectID(m) == id {
					v = "stored rule_index=" + plainNumber(m["rule_index"])
				}
			}
			s.DeleteJSON(ctx, path+"/"+id) //nolint:errcheck
		}
		got[fmt.Sprintf("rule_index %d", index)] = v
		accepted[index] = v == fmt.Sprintf("stored rule_index=%d", index)
	}

	// A rule created with no index: does a later read ever fill one in?
	create := func(desc string, index any) string {
		t.Helper()
		doc := map[string]any{
			"enabled": true, "type": "MASQUERADE", "ip_version": "IPV4", "protocol": "all",
			"out_interface": wanID, "description": desc,
			"source_filter": filter(), "destination_filter": filter(),
		}
		if index != nil {
			doc["rule_index"] = index
		}
		body, status, err := s.PostJSON(ctx, path, doc)
		if err != nil && status == 0 {
			t.Fatalf("transport: %v", err)
		}
		if status/100 != 2 {
			t.Fatalf("create %s: %s", desc, verdict(status, body))
		}
		id := objectID(firstData(t, body))
		t.Cleanup(func() { s.DeleteJSON(context.WithoutCancel(ctx), path+"/"+id) }) //nolint:errcheck
		return id
	}
	indexOf := func(id string) string {
		stored, _, _ := s.GetJSON(ctx, path)
		for _, item := range asSlice(stored) {
			if m, _ := item.(map[string]any); m != nil && objectID(m) == id {
				return fmt.Sprint(m["rule_index"])
			}
		}
		return "absent"
	}
	unindexed := create("nat-unindexed", nil)
	got["unindexed, read at once"] = indexOf(unindexed)
	time.Sleep(30 * time.Second)
	got["unindexed, read after 30s"] = indexOf(unindexed)

	// Does an index-less rule hold index 0? An allocator starting from 0
	// collides on a site that already has one if it does.
	zero := map[string]any{
		"enabled": true, "type": "MASQUERADE", "ip_version": "IPV4", "protocol": "all",
		"out_interface": wanID, "description": "nat-zero-beside-unindexed", "rule_index": 0,
		"source_filter": filter(), "destination_filter": filter(),
	}
	zbody, zstatus, _ := s.PostJSON(ctx, path, zero)
	got["rule_index 0 beside an unindexed rule"] = verdict(zstatus, zbody)
	if zstatus/100 == 2 {
		s.DeleteJSON(ctx, path+"/"+objectID(firstData(t, zbody))) //nolint:errcheck
	} else {
		t.Logf("rule_index 0 beside an unindexed rule refused: %s", jsonText(zbody))
	}
	s.DeleteJSON(ctx, path+"/"+unindexed) //nolint:errcheck

	// Deleting the middle of three: are the others renumbered?
	first, middle, last := create("nat-seq-1", 31001), create("nat-seq-2", 31002), create("nat-seq-3", 31003)
	s.DeleteJSON(ctx, path+"/"+middle) //nolint:errcheck
	time.Sleep(5 * time.Second)
	got["after deleting the middle of 31001-31003"] = fmt.Sprintf("first=%s last=%s", indexOf(first), indexOf(last))

	// Measured 2026-11-28 (forge runs 2750, 2800), the same on every lane:
	// 0 to 2147483647 is stored as written, the controller's int range; -1
	// fails validation and 2^31 fails to parse ("out of range of int"). A
	// rule created without an index never gets one, an unset index is not
	// index 0 (a rule at 0 is stored beside one), and deleting a rule leaves
	// the others' indexes alone.
	if behaviorWriteRequested() {
		recordNatRuleIndex(t, ctx, s, c.Site, running, accepted, got["unindexed, read after 30s"] == "<nil>")
	}

	checkFacts(t, "NatRuleIndexRange", running, got, map[string]map[string]string{
		"network": {
			"rule_index -1":         "rejected 400",
			"rule_index 0":          "stored rule_index=0",
			"rule_index 1":          "stored rule_index=1",
			"rule_index 999":        "stored rule_index=999",
			"rule_index 1000":       "stored rule_index=1000",
			"rule_index 9999":       "stored rule_index=9999",
			"rule_index 10000":      "stored rule_index=10000",
			"rule_index 19999":      "stored rule_index=19999",
			"rule_index 20000":      "stored rule_index=20000",
			"rule_index 29999":      "stored rule_index=29999",
			"rule_index 30000":      "stored rule_index=30000",
			"rule_index 39999":      "stored rule_index=39999",
			"rule_index 40000":      "stored rule_index=40000",
			"rule_index 99999":      "stored rule_index=99999",
			"rule_index 1000000":    "stored rule_index=1000000",
			"rule_index 1000000000": "stored rule_index=1000000000",
			"rule_index 2147483647": "stored rule_index=2147483647",
			"rule_index 2147483648": "rejected 400",

			"rule_index 0 beside an unindexed rule": "stored",

			"unindexed, read at once":                  "<nil>",
			"unindexed, read after 30s":                "<nil>",
			"after deleting the middle of 31001-31003": "first=31001 last=31003",
		},
		"uos": {
			"rule_index -1":         "rejected 400",
			"rule_index 0":          "stored rule_index=0",
			"rule_index 1":          "stored rule_index=1",
			"rule_index 999":        "stored rule_index=999",
			"rule_index 1000":       "stored rule_index=1000",
			"rule_index 9999":       "stored rule_index=9999",
			"rule_index 10000":      "stored rule_index=10000",
			"rule_index 19999":      "stored rule_index=19999",
			"rule_index 20000":      "stored rule_index=20000",
			"rule_index 29999":      "stored rule_index=29999",
			"rule_index 30000":      "stored rule_index=30000",
			"rule_index 39999":      "stored rule_index=39999",
			"rule_index 40000":      "stored rule_index=40000",
			"rule_index 99999":      "stored rule_index=99999",
			"rule_index 1000000":    "stored rule_index=1000000",
			"rule_index 1000000000": "stored rule_index=1000000000",
			"rule_index 2147483647": "stored rule_index=2147483647",
			"rule_index 2147483648": "rejected 400",

			"rule_index 0 beside an unindexed rule": "stored",

			"unindexed, read at once":                  "<nil>",
			"unindexed, read after 30s":                "<nil>",
			"after deleting the middle of 31001-31003": "first=31001 last=31003",
		},
		"uos-seeded": {
			"rule_index -1":         "rejected 400",
			"rule_index 0":          "stored rule_index=0",
			"rule_index 1":          "stored rule_index=1",
			"rule_index 999":        "stored rule_index=999",
			"rule_index 1000":       "stored rule_index=1000",
			"rule_index 9999":       "stored rule_index=9999",
			"rule_index 10000":      "stored rule_index=10000",
			"rule_index 19999":      "stored rule_index=19999",
			"rule_index 20000":      "stored rule_index=20000",
			"rule_index 29999":      "stored rule_index=29999",
			"rule_index 30000":      "stored rule_index=30000",
			"rule_index 39999":      "stored rule_index=39999",
			"rule_index 40000":      "stored rule_index=40000",
			"rule_index 99999":      "stored rule_index=99999",
			"rule_index 1000000":    "stored rule_index=1000000",
			"rule_index 1000000000": "stored rule_index=1000000000",
			"rule_index 2147483647": "stored rule_index=2147483647",
			"rule_index 2147483648": "rejected 400",

			"rule_index 0 beside an unindexed rule": "stored",

			"unindexed, read at once":                  "<nil>",
			"unindexed, read after 30s":                "<nil>",
			"after deleting the middle of 31001-31003": "first=31001 last=31003",
		},
	})
}

// recordNatRuleIndex files the measured rule_index span and the fact that an
// omitted index is never assigned into the running release's artifact. An
// edge is recorded only when it was stored as written and its neighbour
// outside was measured and refused; anything less is not an edge.
func recordNatRuleIndex(t *testing.T, ctx context.Context, s *controllertest.Session, site, running string,
	accepted map[int64]bool, neverAssigned bool,
) {
	t.Helper()
	var lo, hi *int64
	for idx, ok := range accepted {
		if !ok {
			continue
		}
		if below, measured := accepted[idx-1]; measured && !below && (lo == nil || idx < *lo) {
			v := idx
			lo = &v
		}
		if above, measured := accepted[idx+1]; measured && !above && (hi == nil || idx > *hi) {
			v := idx
			hi = &v
		}
	}
	if lo == nil || hi == nil {
		t.Errorf("cannot record the rule_index range: an edge is not bracketed by a refused neighbour (%v)", accepted)
		return
	}
	root, _, _ := behaviorGate(ctx, t, s, site)
	mergeBehaviorArtifact(t, root, running, func(a *behavior.Artifact) {
		if a.Writes == nil {
			a.Writes = map[string]behavior.WriteContract{}
		}
		w := a.Writes["Nat"]
		w.Ranges = map[string]behavior.IntRange{"rule_index": {Min: *lo, Max: *hi}}
		w.NeverAssigned = nil
		if neverAssigned {
			w.NeverAssigned = []string{"rule_index"}
		}
		a.Writes["Nat"] = w
	})
	t.Logf("recorded Nat.rule_index range %d..%d, never assigned: %v", *lo, *hi, neverAssigned)
}

// recordIgmpQuerier files the querier fields' factory defaults and the
// querier rule into the running release's artifact. The rule is keyed on
// the branch every measured write was on: snooping enabled, with the mode
// left at or set to PRIMARY_AND_FAILOVER. A release that stored those
// writes records the branch with nothing required, so "not required" reads
// as measured rather than missing. An unset default is recorded as "".
func recordIgmpQuerier(t *testing.T, ctx context.Context, s *controllertest.Session, site, running string,
	original map[string]any, requiresPrimary bool,
) {
	t.Helper()
	defaults := map[string]string{}
	for _, f := range []string{"querier_mode", "primary_querier", "failover_querier"} {
		if v, ok := original[f]; ok && v != nil {
			defaults[f] = fmt.Sprint(v)
		} else {
			defaults[f] = ""
		}
	}
	required := []string{}
	if requiresPrimary {
		required = []string{"primary_querier"}
	}
	root, _, _ := behaviorGate(ctx, t, s, site)
	mergeBehaviorArtifact(t, root, running, func(a *behavior.Artifact) {
		if a.Writes == nil {
			a.Writes = map[string]behavior.WriteContract{}
		}
		w := a.Writes["SettingIgmpSnooping"]
		w.FactoryDefaults = defaults
		w.RequiredOnUpdateWhen = map[string][]string{"enabled=true,querier_mode=PRIMARY_AND_FAILOVER": required}
		a.Writes["SettingIgmpSnooping"] = w
	})
	t.Logf("recorded SettingIgmpSnooping defaults %v, PRIMARY_AND_FAILOVER requires %v", defaults, required)
}

// plainNumber formats a decoded JSON number as an integer when it is one:
// encoding/json reads it as a float64, which %v prints as 2.147483647e+09.
func plainNumber(v any) string {
	if f, ok := v.(float64); ok && f == float64(int64(f)) {
		return strconv.FormatInt(int64(f), 10)
	}
	return fmt.Sprint(v)
}

// corporateSubnet returns the site's first corporate network's ip_subnet,
// the LAN gateway address with its prefix length.
func corporateSubnet(ctx context.Context, t *testing.T, s *controllertest.Session, site string) string {
	t.Helper()
	nets, err := listNetworks(ctx, s, site)
	if err != nil {
		t.Fatalf("list networkconf: %v", err)
	}
	for _, n := range nets {
		if p, _ := n["purpose"].(string); p == PurposeCorporate {
			if subnet, _ := n["ip_subnet"].(string); subnet != "" {
				return subnet
			}
		}
	}
	t.Fatalf("site %s has no corporate network with an ip_subnet", site)
	return ""
}

// TestIntegrationBGPConfigGate measures what opens bgp/config to writes: a
// write with no gateway adopted, the adopted gateway's stored udapi_caps,
// and the same write once it is adopted. The emulated UXG-Enterprise
// reports udapi_version and the UNIFI_UDAPI_CAP_ROUTES_BGP bit (1<<22), as
// the real one does on firmware 4.1.8 and later.
func TestIntegrationBGPConfigGate(t *testing.T) {
	ctx, c, s := controllertest.PrivateMutatingHarness(t, 20*time.Minute)
	running := runningControllerVersion(ctx, t, s, c.Site)
	path := "/v2/api/site/" + c.Site + "/bgp/config"
	write := func() string {
		body, status, err := s.PostJSON(ctx, path, map[string]any{
			"enabled": true, "description": "gate-probe",
			"frr_bgpd_config": "router bgp 65000\n", "uploaded_file_name": "bgp.conf",
		})
		if status == 0 {
			t.Fatalf("transport: %v", err)
		}
		return verdict(status, body)
	}

	got := map[string]string{"POST with no gateway": write()}

	device := controllertest.AdoptGateway(ctx, t, c, s)
	caps := storedUdapiCaps(ctx, t, s, c.Site, device.MAC)
	got["gateway udapi_caps routing bit"] = fmt.Sprint(caps&(1<<22) != 0)
	got["POST with the gateway adopted"] = write()

	if behaviorWriteRequested() {
		gated := strings.HasPrefix(got["POST with no gateway"], "rejected") &&
			got["gateway udapi_caps routing bit"] == "true" &&
			got["POST with the gateway adopted"] == "stored"
		if !gated {
			t.Errorf("not recording a capability gate: the measurements do not show one (%v)", got)
		} else {
			root, _, _ := behaviorGate(ctx, t, s, c.Site)
			mergeBehaviorArtifact(t, root, running, func(a *behavior.Artifact) {
				if a.Writes == nil {
					a.Writes = map[string]behavior.WriteContract{}
				}
				w := a.Writes["BGPConfig"]
				w.RequiresDeviceCapability = "udapi_caps bit 22 (UNIFI_UDAPI_CAP_ROUTES_BGP) stored for an adopted device"
				a.Writes["BGPConfig"] = w
			})
			t.Logf("recorded the BGPConfig capability gate")
		}
	}
	// Measured 2026-12-05 on 10.6.109 and 11.0.104 alike:
	// bgp/config refuses a create with 404 api.err.BgpUnsupportedDevice
	// until a gateway is adopted, the UXGENT stores udapi_caps 4194304
	// (only bit 22 set), and the same create is then stored. The UniFi OS
	// simulation lane has no device network, so it skips before measuring.
	checkFacts(t, "BGPConfigGate", running, got, map[string]map[string]string{
		"network": {
			"POST with no gateway":           "rejected 404 api.err.BgpUnsupportedDevice",
			"gateway udapi_caps routing bit": "true",
			"POST with the gateway adopted":  "stored",
		},
		"uos-seeded": {
			"POST with no gateway":           "rejected 404 api.err.BgpUnsupportedDevice",
			"gateway udapi_caps routing bit": "true",
			"POST with the gateway adopted":  "stored",
		},
	})
}

// storedUdapiCaps waits for the controller to store an adopted device's
// udapi_caps and returns it. The capability set lands with an inform after
// adoption, so an immediate read can show none.
func storedUdapiCaps(ctx context.Context, t *testing.T, s *controllertest.Session, site, mac string) int64 {
	t.Helper()
	deadline := time.Now().Add(3 * time.Minute)
	for {
		body, status, _ := s.GetJSON(ctx, "/api/s/"+site+"/stat/device/"+mac)
		if status == 200 {
			if v, ok := firstData(t, body)["udapi_caps"].(float64); ok {
				t.Logf("%s stored udapi_caps %d", mac, int64(v))
				return int64(v)
			}
		}
		if time.Now().After(deadline) {
			t.Logf("%s stored no udapi_caps within 3m", mac)
			return 0
		}
		select {
		case <-ctx.Done():
			t.Fatalf("waiting for udapi_caps: %v", ctx.Err())
		case <-time.After(5 * time.Second):
		}
	}
}

// secondStaticWAN seeds a static WAN in slot WAN2 on its own /24 and returns
// its stored address and interface spelling.
func secondStaticWAN(ctx context.Context, t *testing.T, s *controllertest.Session, site string) staticWANInfo {
	t.Helper()
	status, body := attemptStaticWANGroup(ctx, s, site, "dynroute-wan2", 150, "WAN2")
	if status/100 != 2 {
		t.Fatalf("seed a second static WAN: HTTP %d %s", status, jsonText(body))
	}
	id := objectID(firstData(t, body))
	t.Cleanup(func() { deleteNetwork(context.WithoutCancel(ctx), t, s, site, id) })
	stored := fetchNetwork(ctx, t, s, site, id)
	ip, _ := stored["wan_ip"].(string)
	if ip == "" {
		t.Fatalf("the second static WAN stored no wan_ip: %v", stored)
	}
	return staticWANInfo{ID: id, IP: ip, Interface: "wan2"}
}
