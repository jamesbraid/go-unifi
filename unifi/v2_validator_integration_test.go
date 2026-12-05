//go:build integration

package unifi

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/ubiquiti-community/go-unifi/internal/behavior"
	"github.com/ubiquiti-community/go-unifi/internal/controllertest"
)

// The v2 definitions are read from the controller's classes, which declare
// no validators for these fields. The hand-written definitions they replaced
// carried port patterns, a firewall policy index pattern and a NAT protocol
// list that nobody had measured, so those went with them. These probes
// measure what the controller actually refuses, and record it the way
// TestIntegrationNatRuleIndexRange records rule_index: an integer span
// whose ends were each stored with their outside neighbour refused.

// rangeEdges returns the span accepted marks as stored, when both ends are
// edges: stored, with the neighbour outside measured and refused. A span
// with an end that is not bracketed is not recorded.
func rangeEdges(accepted map[int64]bool) (behavior.IntRange, bool) {
	var lo, hi *int64
	for v, ok := range accepted {
		if !ok {
			continue
		}
		if below, measured := accepted[v-1]; measured && !below && (lo == nil || v < *lo) {
			x := v
			lo = &x
		}
		if above, measured := accepted[v+1]; measured && !above && (hi == nil || v > *hi) {
			x := v
			hi = &x
		}
	}
	if lo == nil || hi == nil {
		return behavior.IntRange{}, false
	}
	return behavior.IntRange{Min: *lo, Max: *hi}, true
}

// recordRanges files measured spans into resource's write contract,
// replacing what was recorded for each field and keeping the others.
func recordRanges(t *testing.T, root, running, resource string, ranges map[string]behavior.IntRange) {
	t.Helper()
	if len(ranges) == 0 {
		return
	}
	mergeBehaviorArtifact(t, root, running, func(a *behavior.Artifact) {
		if a.Writes == nil {
			a.Writes = map[string]behavior.WriteContract{}
		}
		w := a.Writes[resource]
		if w.Ranges == nil {
			w.Ranges = map[string]behavior.IntRange{}
		}
		maps.Copy(w.Ranges, ranges)
		a.Writes[resource] = w
	})
	t.Logf("recorded %s ranges %v", resource, ranges)
}

// portEdges are the values a port field is measured at: both ends of the
// TCP/UDP port space and the neighbour outside each, plus -1 so a field that
// takes 0 still has a refused neighbour below it.
var portEdges = []int64{-1, 0, 1, 65535, 65536}

// v2PortField is one port field measured at portEdges.
type v2PortField struct {
	resource string // artifact key
	wire     string // dotted path, as the artifact names it
	asString bool   // the wire carries the port as a decimal string
	// write creates an object carrying value at the field, reads it back,
	// deletes it, and returns the verdict and what was stored there.
	write func(value any) (verdict string, stored any)
}

// measurePorts writes every edge to each field and returns the facts seen
// and, per resource, the spans that are bracketed.
func measurePorts(t *testing.T, fields []v2PortField) (map[string]string, map[string]map[string]behavior.IntRange) {
	t.Helper()
	facts := map[string]string{}
	spans := map[string]map[string]behavior.IntRange{}
	for _, f := range fields {
		accepted := map[int64]bool{}
		for _, edge := range portEdges {
			var value any = edge
			if f.asString {
				value = strconv.FormatInt(edge, 10)
			}
			verdict, stored := f.write(value)
			key := fmt.Sprintf("%s.%s %d", f.resource, f.wire, edge)
			if verdict == "stored" {
				verdict = "stored " + f.wire + "=" + plainNumber(stored)
			}
			facts[key] = verdict
			accepted[edge] = verdict == "stored "+f.wire+"="+strconv.FormatInt(edge, 10)
		}
		if span, ok := rangeEdges(accepted); ok {
			if spans[f.resource] == nil {
				spans[f.resource] = map[string]behavior.IntRange{}
			}
			spans[f.resource][f.wire] = span
		} else {
			t.Logf("%s.%s: no bracketed span in %v; nothing to record", f.resource, f.wire, accepted)
		}
	}
	return facts, spans
}

// v2CreateRead posts doc to create, finds what was stored in list, deletes
// it, and returns the verdict and the value at wire.
func v2CreateRead(ctx context.Context, t *testing.T, s *controllertest.Session, create, list, item string,
	doc map[string]any, wire string,
) (string, any) {
	t.Helper()
	body, status, err := s.PostJSON(ctx, create, doc)
	if status == 0 {
		t.Fatalf("transport to %s: %v", create, err)
	}
	if status/100 != 2 {
		t.Logf("POST %s refused: %s", create, jsonText(body))
		return verdict(status, body), nil
	}
	id := objectID(firstData(t, body))
	listed, _, _ := s.GetJSON(ctx, list)
	var stored map[string]any
	for _, it := range asSlice(listed) {
		if m, _ := it.(map[string]any); m != nil && objectID(m) == id {
			stored = m
		}
	}
	if id != "" {
		s.DeleteJSON(ctx, item+"/"+id) //nolint:errcheck
	}
	if stored == nil {
		return "accepted but absent on reread", nil
	}
	return "stored", v2ReadPath(stored, wire)
}

// TestIntegrationV2ValidatorPortRanges measures the span of the v2 port
// fields: the NAT rule's translated port and its filters' ports (decimal
// strings), the DNS SRV record's port, the traffic route's port lists, and
// the firewall policy's source and destination ports (decimal strings).
func TestIntegrationV2ValidatorPortRanges(t *testing.T) {
	ctx, c, s := controllertest.MutatingHarness(t, 25*time.Minute)
	root, _, running := behaviorGate(ctx, t, s, c.Site)
	wanID := ensureWANNetwork(ctx, t, s, c.Site)
	if wanID == "" {
		t.Fatal("no WAN network; every NAT create would fail for the wrong reason")
	}
	// The route leaves through the same WAN: a second one in the same
	// group is refused.
	trWAN := wanID
	lanID := firstNetworkIDForPurpose(ctx, t, s, c.Site, PurposeCorporate)
	src, dst := firewallZonePair(ctx, t, s, c.Site)
	if src == "" {
		t.Fatal("no firewall zones to address a policy with")
	}

	natPath := "/v2/api/site/" + c.Site + "/nat"
	dnsPath := "/v2/api/site/" + c.Site + "/static-dns"
	trPath := "/v2/api/site/" + c.Site + "/trafficroutes"
	fwPath := "/v2/api/site/" + c.Site + "/firewall-policies"
	n := 0

	natFilter := func() map[string]any {
		return map[string]any{"filter_type": "NONE", "firewall_group_ids": []string{}, "invert_address": false, "invert_port": false}
	}
	masquerade := ""
	natDoc := func(set map[string]any) map[string]any {
		n++
		doc := map[string]any{
			"enabled": true, "type": masquerade, "ip_version": "IPV4", "protocol": "tcp",
			"out_interface": wanID, "description": fmt.Sprintf("port-range-%d", n), "rule_index": 33000 + n,
			"source_filter": natFilter(), "destination_filter": natFilter(),
		}
		for _, p := range slices.Sorted(maps.Keys(set)) {
			v2SetPath(doc, p, set[p])
		}
		return doc
	}
	masquerade = v2AcceptedSpelling(t, running, "Nat", "type", "MASQUERADE", func(spelling string) bool {
		v, _ := v2CreateRead(ctx, t, s, natPath, natPath, natPath, natDoc(map[string]any{"type": spelling}), "type")
		return v == "stored"
	})
	dnatBranch := map[string]any{"out_interface": nil, "in_interface": wanID, "ip_address": "192.168.1.50", "port": "8080"}
	dnat := v2AcceptedSpelling(t, running, "Nat", "type", "DNAT", func(spelling string) bool {
		set := maps.Clone(dnatBranch)
		set["type"] = spelling
		v, _ := v2CreateRead(ctx, t, s, natPath, natPath, natPath, natDoc(set), "type")
		return v == "stored"
	})
	dnatSet := func(extra map[string]any) map[string]any {
		set := maps.Clone(dnatBranch)
		set["type"] = dnat
		maps.Copy(set, extra)
		return set
	}
	natWrite := func(wire string, set func(value any) map[string]any) func(any) (string, any) {
		return func(value any) (string, any) {
			return v2CreateRead(ctx, t, s, natPath, natPath, natPath, natDoc(set(value)), wire)
		}
	}
	addressAndPort := func(side string, value any) map[string]any {
		return map[string]any{side + ".filter_type": "ADDRESS_AND_PORT", side + ".address": "192.0.2.0/24", side + ".port": value}
	}

	dnsWrite := func(value any) (string, any) {
		n++
		doc := map[string]any{
			"enabled": true, "record_type": "SRV", "ttl": 3600,
			"key": fmt.Sprintf("_sip._tcp.p%d.port-range.example.com", n), "value": "srv.example.com",
			"port": value, "priority": 10, "weight": 20,
		}
		return v2CreateRead(ctx, t, s, dnsPath, dnsPath, dnsPath, doc, "port")
	}

	trWrite := func(wire string) func(any) (string, any) {
		return func(value any) (string, any) {
			n++
			doc := map[string]any{
				"description": fmt.Sprintf("port-range-%d", n), "enabled": true, "network_id": trWAN,
				"kill_switch_enabled": true, "matching_target": "IP", "next_hop": "192.0.2.1",
				"domains":        []any{map[string]any{"domain": "example.com", "ports": []any{8080}}},
				"ip_addresses":   []any{map[string]any{"ip_or_subnet": "192.0.2.0/24", "ip_version": "v4", "ports": []any{443}}},
				"target_devices": []any{map[string]any{"type": "NETWORK", "network_id": lanID}},
			}
			v2SetPath(doc, wire, []any{value})
			return v2CreateRead(ctx, t, s, trPath, trPath, trPath, doc, wire)
		}
	}

	action := v2PolicyAction(ctx, t, s, running, fwPath, src, dst)
	fwWrite := func(side string) func(any) (string, any) {
		return func(value any) (string, any) {
			n++
			doc := firewallPolicyProbeBase(fmt.Sprintf("port-range-%d", n), 27000+n, src, dst)
			doc["action"] = action
			doc["protocol"] = "tcp"
			doc["ip_version"] = "IPV4"
			v2SetPath(doc, side+".port_matching_type", "SPECIFIC")
			v2SetPath(doc, side+".port", value)
			return v2CreateRead(ctx, t, s, fwPath, fwPath, fwPath, doc, side+".port")
		}
	}

	facts, spans := measurePorts(t, []v2PortField{
		{resource: "Nat", wire: "port", asString: true, write: natWrite("port", func(v any) map[string]any {
			return dnatSet(map[string]any{"port": v})
		})},
		{resource: "Nat", wire: "destination_filter.port", asString: true, write: natWrite("destination_filter.port", func(v any) map[string]any {
			return dnatSet(addressAndPort("destination_filter", v))
		})},
		{resource: "Nat", wire: "source_filter.port", asString: true, write: natWrite("source_filter.port", func(v any) map[string]any {
			return addressAndPort("source_filter", v)
		})},
		{resource: "DNSRecord", wire: "port", write: dnsWrite},
		{resource: "TrafficRoute", wire: "domains[].ports", write: trWrite("domains[].ports")},
		{resource: "TrafficRoute", wire: "ip_addresses[].ports", write: trWrite("ip_addresses[].ports")},
		{resource: "FirewallPolicy", wire: "source.port", asString: true, write: fwWrite("source")},
		{resource: "FirewallPolicy", wire: "destination.port", asString: true, write: fwWrite("destination")},
	})
	if behaviorWriteRequested() {
		for _, resource := range slices.Sorted(maps.Keys(spans)) {
			recordRanges(t, root, running, resource, spans[resource])
		}
	}
	checkFacts(t, "V2ValidatorPortRanges", running, facts, map[string]map[string]string{})
}

// v2PolicyAction returns the action spelling a firewall policy base body is
// stored with, trying the class candidates in turn.
func v2PolicyAction(ctx context.Context, t *testing.T, s *controllertest.Session, running, path, src, dst string) string {
	t.Helper()
	n := 0
	return v2AcceptedSpelling(t, running, "FirewallPolicy", "action", "", func(spelling string) bool {
		n++
		doc := firewallPolicyProbeBase(fmt.Sprintf("action-probe-%d", n), 27900+n, src, dst)
		doc["action"] = spelling
		v, _ := v2CreateRead(ctx, t, s, path, path, path, doc, "action")
		return v == "stored"
	})
}

// TestIntegrationV2ValidatorFirewallPolicyIndex measures which index values
// a user firewall policy is stored with, across the decades where a reserved
// block would show, up to the int boundary.
func TestIntegrationV2ValidatorFirewallPolicyIndex(t *testing.T) {
	ctx, c, s := controllertest.MutatingHarness(t, 15*time.Minute)
	root, _, running := behaviorGate(ctx, t, s, c.Site)
	src, dst := firewallZonePair(ctx, t, s, c.Site)
	if src == "" {
		t.Fatal("no firewall zones to address a policy with")
	}
	path := "/v2/api/site/" + c.Site + "/firewall-policies"
	action := v2PolicyAction(ctx, t, s, running, path, src, dst)

	facts := map[string]string{}
	accepted := map[int64]bool{}
	for i, index := range []int64{
		-1, 0, 1, 2, 9, 10, 99, 100, 999, 1000, 9999, 10000, 19999, 20000, 29999, 30000,
		99999, 1_000_000, 1<<31 - 1, 1 << 31,
	} {
		doc := firewallPolicyProbeBase(fmt.Sprintf("index-range-%d", i), 0, src, dst)
		doc["action"] = action
		doc["index"] = index
		v, stored := v2CreateRead(ctx, t, s, path, path, path, doc, "index")
		if v == "stored" {
			v = "stored index=" + plainNumber(stored)
		}
		facts[fmt.Sprintf("index %d", index)] = v
		accepted[index] = v == fmt.Sprintf("stored index=%d", index)
	}
	if behaviorWriteRequested() {
		if span, ok := rangeEdges(accepted); ok {
			recordRanges(t, root, running, "FirewallPolicy", map[string]behavior.IntRange{"index": span})
		} else {
			t.Logf("index: no bracketed span in %v; nothing to record", accepted)
		}
	}
	checkFacts(t, "V2ValidatorFirewallPolicyIndex", running, facts, map[string]map[string]string{})
}

// TestIntegrationV2ValidatorNatProtocol measures which protocols a NAT rule
// stores. The class declares protocol a plain string, so the domain is the
// protocol names the firewall policy capability matrix already records --
// the controller's own declared vocabulary -- plus bare numbers at both ends
// of the IP protocol space and beyond it. A name refused under IPV4 is
// retried under IPV6, for the IPv6-only protocols.
//
// A NAT rule that stores a bare number takes an open set, which no list can
// describe: the verdicts are then recorded as ValueVerdicts. One that stores
// no number takes a closed vocabulary, recorded as an enum for the generator
// to publish.
func TestIntegrationV2ValidatorNatProtocol(t *testing.T) {
	ctx, c, s := controllertest.MutatingHarness(t, 20*time.Minute)
	root, _, running := behaviorGate(ctx, t, s, c.Site)
	wanID := ensureWANNetwork(ctx, t, s, c.Site)
	if wanID == "" {
		t.Fatal("no WAN network; every NAT create would fail for the wrong reason")
	}
	path := "/v2/api/site/" + c.Site + "/nat"
	filter := func() map[string]any {
		return map[string]any{"filter_type": "NONE", "firewall_group_ids": []string{}, "invert_address": false, "invert_port": false}
	}
	n := 0
	masquerade := ""
	create := func(natType, protocol, ipVersion string) (string, any) {
		n++
		doc := map[string]any{
			"enabled": true, "type": natType, "ip_version": ipVersion, "protocol": protocol,
			"out_interface": wanID, "description": fmt.Sprintf("protocol-%d", n), "rule_index": 34000 + n,
			"source_filter": filter(), "destination_filter": filter(),
		}
		return v2CreateRead(ctx, t, s, path, path, path, doc, "protocol")
	}
	masquerade = v2AcceptedSpelling(t, running, "Nat", "type", "MASQUERADE", func(spelling string) bool {
		v, _ := create(spelling, "all", "IPV4")
		return v == "stored"
	})
	write := func(protocol, ipVersion string) (string, any) { return create(masquerade, protocol, ipVersion) }

	names := firewallPolicyProtocolDomain(t, root)
	numbers := []string{"0", "6", "17", "255", "256"}
	facts := map[string]string{}
	verdicts := map[string]string{}
	vocab := behavior.EnumVocabulary{Accepted: map[string]string{}}
	openSet := false
	for _, protocol := range slices.Concat(names, numbers) {
		v, stored := write(protocol, "IPV4")
		facts[protocol+" on IPV4"] = v
		if v != "stored" {
			v, stored = write(protocol, "IPV6")
			facts[protocol+" on IPV6"] = v
		}
		if v != "stored" {
			verdicts[protocol] = v
			vocab.Refused = append(vocab.Refused, protocol)
			continue
		}
		returned := fmt.Sprint(stored)
		facts[protocol+" read back"] = returned
		verdicts[protocol] = "stored"
		if returned != protocol {
			verdicts[protocol] = "stored as " + returned
		}
		vocab.Accepted[protocol] = returned
		if slices.Contains(numbers, protocol) {
			openSet = true
		}
	}
	facts["takes bare numbers"] = strconv.FormatBool(openSet)

	if behaviorWriteRequested() {
		mergeBehaviorArtifact(t, root, running, func(a *behavior.Artifact) {
			if a.Writes == nil {
				a.Writes = map[string]behavior.WriteContract{}
			}
			w := a.Writes["Nat"]
			if openSet {
				if w.ValueVerdicts == nil {
					w.ValueVerdicts = map[string]map[string]string{}
				}
				w.ValueVerdicts["protocol"] = verdicts
				delete(w.Enums, "protocol")
			} else {
				if w.Enums == nil {
					w.Enums = map[string]behavior.EnumVocabulary{}
				}
				w.Enums["protocol"] = vocab
				delete(w.ValueVerdicts, "protocol")
			}
			a.Writes["Nat"] = w
		})
	}
	checkFacts(t, "V2ValidatorNatProtocol", running, facts, map[string]map[string]string{})
}
