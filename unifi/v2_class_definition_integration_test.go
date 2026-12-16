//go:build integration

package unifi

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ubiquiti-community/go-unifi/internal/behavior"
	"github.com/ubiquiti-community/go-unifi/internal/controllertest"
)

// These probes measure what changed when the v2 definitions stopped being
// written by hand and started being read from the controller's compiled
// classes. Against the hand-written files, the classes dropped five
// FirewallPolicy fields and changed the type of eleven fields across Nat,
// DnsRecord and OSPFRouter. A class read is checked by nothing except a
// measurement, and each of those differences is a break for a caller, so
// each is measured here before the definitions ship.
//
// Every probe logs its observations as FACT lines through checkFacts, against
// the answers in v2_facts_integration_test.go.

// wireForm describes how a stored document carries key: absent, null, or the
// JSON type and value it was read back as. The type is the point: a field the
// definition now types as a number must read back as one, and a field it
// types as a string must not come back as a bare number.
func wireForm(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok {
		return "absent"
	}
	switch x := v.(type) {
	case nil:
		return "null"
	case float64:
		return "number " + plainNumber(x)
	case string:
		return fmt.Sprintf("string %q", x)
	case bool:
		return fmt.Sprintf("bool %v", x)
	default:
		return fmt.Sprintf("%T %s", v, jsonText(v))
	}
}

// code alone cannot say whether a refusal is about the field under test (an
// unknown property, a field validator) or about the rest of the body.
func refusalWithMessage(status int, body any) string {
	v := verdict(status, body)
	m, _ := body.(map[string]any)
	if msg, _ := m["message"].(string); msg != "" {
		if fields, ok := springValidationFields(msg); ok {
			return v + ": validation failed on " + fields
		}
		if len(msg) > 240 {
			msg = msg[:240] + "..."
		}
		v += ": " + msg
	}
	return v
}

// v2ClassFirewallZonePairs are the predefined zone pairs a branch is tried
// on, in order, until its control create is accepted. A custom zone refuses
// most matching targets before it reads anything else
// (MatchingTargetNotApplicableForZone, see
// TestIntegrationFirewallPolicyCapabilityMatrix), and NETWORK and WEB are
// measured to build on Internal to External
// (TestIntegrationFirewallPolicyZoneKindSpotCheck). Which zone the other
// targets need is not measured; the later pairs are guesses at where an
// inbound target (EXTERNAL_SOURCE, a source REGION) or a VPN one (VPN_USER)
// would be applicable, and the control is what decides.
var v2ClassFirewallZonePairs = [][2]string{
	{"internal", "external"},
	{"external", "internal"},
	{"vpn", "internal"},
	{"hotspot", "external"},
}

// v2ClassDroppedFirewallFields are the fields the hand-written FirewallPolicy
// definition carried on a side and the classes do not, each with a value the
// controller should accept if it keeps the field at all.
//
// The app and category ids are the ones TestIntegrationDpiAppWriteContract
// seeds. Whether the firewall accepts that app id is measured too: it is
// destination.app_ids on the destination APP branch, which the classes keep,
// so that branch's control says whether the id is one the controller takes.
var v2ClassDroppedFirewallFields = []struct {
	side, field string
	value       any
}{
	{"destination", "client_macs", []string{"00:11:22:33:44:66"}},
	{"destination", "match_mac", true},
	{"source", "app_ids", []int{65536}},
	{"source", "app_category_ids", []int{4}},
	{"source", "web_domains", []string{"example.com"}},
}

// TestIntegrationV2ClassFieldsStored measures, for each FirewallPolicy field
// the classes dropped, whether the controller keeps it on any matching_target
// branch of its side.
//
// The classes model source and destination as one subtype per
// matching_target (schemas/floor/fields/v2/FirewallPolicy.branches.json), so
// "the controller has this field" is a per-branch question. Every branch the
// side's enum names is tried: the classes' enum constants, which are the
// same lists the hand-written definition carried. For each branch the probe
// first creates a control policy with the branch's own fields and nothing
// else, on the first zone pair that accepts it, then the same policy plus
// the dropped field, and rereads the collection to see what was stored.
//
// The verdicts are "stored as written", "stored as <value>" (rewritten),
// "stripped" (accepted without it), or "refused" with the controller's code
// and message. A branch whose control no zone pair accepts records
// "unmeasured" with the last zone pair's refusal, never a verdict for the
// field. A field
// stored on any branch is a field the controller keeps, and the definition
// must not drop it. A refusal that names the field (an unknown property, an
// invalid id) also says the controller reads it on that branch, which is
// worth telling apart from a refusal of the rest of the body; the message is
// recorded for that.
//
// Every verdict is read back from the listing, so the listing has to keep
// answering. A release that does not serve it at all records that as the
// probe's one fact. A create that leaves the listing answering HTTP 500 is
// that create's verdict; what it stored is deleted by the id the create
// answered with, and when the listing does not recover (a create that
// answered HTTP 500 gives no id), every case after it is recorded as
// unmeasured. The targets with no subtype class of their own run last on
// that account: they carry nothing but the target, and on 10.6.109 and
// 11.0.104 the listing was seen answering HTTP 500 straight after a source
// EXTERNAL_SOURCE create the controller answered without a JSON body. A
// record run writes that create's outcome into FirewallPolicy value_verdicts
// (see externalSourceVerdict).
func TestIntegrationV2ClassFieldsStored(t *testing.T) {
	// About 500 creates, each read back and deleted: every field the
	// classes declare on a side, on every target whose control stores.
	ctx, c, s := controllertest.MutatingHarness(t, 45*time.Minute)
	root, _, running := behaviorGate(ctx, t, s, c.Site)
	path := "/v2/api/site/" + c.Site + "/firewall-policies"

	zones := migrateToZoneBasedFirewall(ctx, t, s, c.Site)
	if _, broken := v2Listing(ctx, s, path); broken != "" {
		checkFacts(t, "V2ClassFieldsStored", running, map[string]string{"firewall-policies served": broken},
			v2ClassFieldsStoredFacts)
		return
	}
	lan := defaultLANNetworkID(ctx, t, s, c.Site)
	if lan == "" {
		t.Fatal("no corporate network; the NETWORK branches would fail for the wrong reason")
	}

	// VPN_USER names RADIUS users, which are site accounts; the account
	// write-contract probe creates one the same way.
	accountPath := "/api/s/" + c.Site + "/rest/account"
	radiusUser := ""
	if body, status, err := s.PostJSON(ctx, accountPath, map[string]any{
		"name": "v2class-vpn-user", "x_password": "probe-secret",
		"tunnel_config_type": "vpn", "tunnel_medium_type": 6, "tunnel_type": 13,
	}); status/100 == 2 {
		radiusUser = objectID(firstData(t, body))
		t.Cleanup(func() { s.DeleteJSON(context.WithoutCancel(ctx), accountPath+"/"+radiusUser) }) //nolint:errcheck
	} else {
		t.Logf("could not seed a RADIUS account for VPN_USER (HTTP %d, %v): %s", status, err, verdict(status, body))
	}

	// branchFields is what a side needs to be a valid instance of a
	// matching_target subtype, from the field lists in the branches file.
	// Targets the branches file does not list (EXTERNAL_SOURCE and the two
	// one-click identities) carry nothing beyond the target; the control
	// says whether that is enough.
	const mac, iid = "00:11:22:33:44:55", "::1:2:3:4/::ffff:ffff:ffff:ffff"
	branchFields := func(target string) map[string]any {
		f := map[string]any{"matching_target": target}
		if target == "ANY" {
			return f
		}
		f["matching_target_type"] = "SPECIFIC"
		switch target {
		case "CLIENT":
			f["client_macs"] = []string{mac}
		case "MAC":
			f["macs"] = []string{mac}
		case "IID":
			// The one iid format NAT is measured to take
			// (TestIntegrationV2NatIidFormat).
			f["iid"] = iid
		case "IP":
			f["ips"] = []string{"192.0.2.10/32", "2001:db8::10/128"}
		case "NETWORK":
			f["network_ids"] = []string{lan}
		case "REGION":
			f["regions"] = []string{"US"}
		case "WEB":
			f["web_domains"] = []string{"example.com"}
		case "APP":
			f["app_ids"] = []int{65536}
		case "APP_CATEGORY":
			f["app_category_ids"] = []int{4}
		case "VPN_USER":
			if radiusUser != "" {
				f["radius_user_ids"] = []string{radiusUser}
			}
		}
		return f
	}

	n := 0
	// broken is set once the listing stops answering and deleting what
	// broke it did not bring it back; nothing after that can be read back.
	broken := ""
	// lastStatus and lastListing are what the latest create was answered
	// and what the listing answered after it ("" for a JSON 200), for the
	// EXTERNAL_SOURCE verdict.
	lastStatus, lastListing := 0, ""
	// lastRefusal is the body of the latest create's refusal.
	var lastRefusal any
	// create posts one policy whose side carries sideFields, rereads the
	// collection, deletes what landed, and returns the stored side or the
	// refusal.
	// createDoc posts one policy built by edit from a fresh base on pair,
	// rereads the collection, deletes what landed, and returns the stored
	// policy or the refusal.
	createDoc := func(pair [2]string, edit func(doc map[string]any)) (map[string]any, string) {
		if broken != "" {
			return nil, "unmeasured: " + broken
		}
		n++
		name := fmt.Sprintf("v2class-field-%d", n)
		doc := firewallPolicyProbeBase(name, 31000+n, zones[pair[0]], zones[pair[1]])
		// A true create_allow_respond is refused against an External or
		// Gateway destination whatever else the body says
		// (TestIntegrationFirewallPolicyZoneKindSpotCheck).
		doc["create_allow_respond"] = false
		edit(doc)
		body, status, err := s.PostJSON(ctx, path, doc)
		if status == 0 {
			t.Fatalf("transport to %s: %v", path, err)
		}
		lastStatus, lastListing, lastRefusal = status, "", body
		if status/100 != 2 {
			why := refusalWithMessage(status, body)
			// A create the controller crashed on may still have stored
			// something, with no id to delete it by.
			if status/100 == 5 {
				if _, b := v2Listing(ctx, s, path); b != "" {
					lastListing = b
					broken = fmt.Sprintf("the listing answers %s since a create answered HTTP %d", b, status)
					why += "; the listing answers " + b + " from then on"
				}
			}
			return nil, why
		}
		id := objectID(firstData(t, body))
		items, b := v2Listing(ctx, s, path)
		if b != "" {
			lastListing = b
			if id != "" {
				s.DeleteJSON(ctx, path+"/"+id) //nolint:errcheck
			}
			if _, again := v2Listing(ctx, s, path); again != "" {
				broken = fmt.Sprintf("the listing answers %s since a create was accepted", again)
				return nil, fmt.Sprintf("accepted (HTTP %d), then the listing answers %s, still after deleting it", status, b)
			}
			return nil, fmt.Sprintf("accepted (HTTP %d), then the listing answers %s until it is deleted", status, b)
		}
		stored := firewallPolicyNamed(items, name)
		if stored != nil {
			id = objectID(stored)
		}
		if id != "" {
			s.DeleteJSON(ctx, path+"/"+id) //nolint:errcheck
		}
		if stored == nil {
			return nil, fmt.Sprintf("accepted (HTTP %d) but absent on reread", status)
		}
		return stored, ""
	}
	// create posts a policy whose side carries sideFields and returns the
	// stored side or the refusal.
	create := func(side string, sideFields map[string]any, pair [2]string) (map[string]any, string) {
		stored, why := createDoc(pair, func(doc map[string]any) {
			sideDoc := map[string]any{"zone_id": doc[side].(map[string]any)["zone_id"]}
			for k, v := range sideFields {
				sideDoc[k] = v
			}
			doc[side] = sideDoc
		})
		if stored == nil {
			return nil, why
		}
		got, _ := stored[side].(map[string]any)
		return got, ""
	}

	// Every side's targets with a subtype class run before any target
	// without one, for the reason in the doc comment.
	type sideTarget struct{ side, target string }
	var withClass, without []sideTarget
	for _, side := range []string{"source", "destination"} {
		entry := classEnumEntry(t, running, "FirewallPolicy", side+".matching_target")
		for _, target := range entry.Constants {
			if slices.Contains(entry.SubtypeNames, target) {
				withClass = append(withClass, sideTarget{side, target})
			} else {
				without = append(without, sideTarget{side, target})
			}
		}
	}

	// outcomes is the stored-when-written sweep: per branch, every field
	// the classes declare on that side, as FieldOutcomes spells it.
	sideCandidates := map[string][]applicabilityCandidate{
		"source":      firewallPolicySideCandidates(t, root, running, "source"),
		"destination": firewallPolicySideCandidates(t, root, running, "destination"),
	}
	outcomes := map[string]map[string]string{}

	got := map[string]string{}
	for _, st := range append(withClass, without...) {
		side, target := st.side, st.target
		branch := side + ".matching_target=" + target

		var pair [2]string
		built, last, tries := false, "", n
		for _, p := range v2ClassFirewallZonePairs {
			if zones[p[0]] == "" || zones[p[1]] == "" {
				continue
			}
			if broken != "" {
				last = "unmeasured: " + broken
				break
			}
			_, why := create(side, branchFields(target), p)
			if why == "" {
				pair, built = p, true
				break
			}
			last = fmt.Sprintf("%s->%s %s", p[0], p[1], why)
		}
		switch {
		case built:
			got[branch+" control"] = fmt.Sprintf("stored (zones %s->%s)", pair[0], pair[1])
		case strings.HasPrefix(last, "unmeasured: "):
			got[branch+" control"] = last
		default:
			got[branch+" control"] = "refused on every zone pair, last " + last
		}
		if side == "source" && target == "EXTERNAL_SOURCE" && n > tries && behaviorWriteRequested() {
			if v, ok := externalSourceVerdict(lastStatus, lastListing); ok {
				recordExternalSourceVerdict(t, root, running, v)
			}
		}

		outcomes[branch] = map[string]string{}
		for _, c := range sideCandidates[side] {
			own := branchFields(target)
			if _, sent := own[c.wire]; sent {
				continue // part of the branch's own body
			}
			key := side + "." + c.wire
			switch {
			case !built:
				outcomes[branch][key] = behavior.OutcomeUnmeasured("no zone pair accepts the branch without the field, last " + last)
				continue
			case c.unmeasured != "":
				outcomes[branch][key] = behavior.OutcomeUnmeasured(c.unmeasured)
				continue
			}
			own[c.wire] = c.values[0]
			stored, why := create(side, own, pair)
			if why == "" && stored == nil {
				why = "stored, but the reread has no " + side
			}
			outcomes[branch][key] = writeOutcome(stored, c.wire, c.values[0], lastStatus, lastRefusal, why)
		}

		for _, f := range v2ClassDroppedFirewallFields {
			if f.side != side {
				continue
			}
			key := fmt.Sprintf("%s.%s @ %s", side, f.field, branch)
			if !built {
				got[key] = "unmeasured: no zone pair accepts the branch without the field, last " + last
				continue
			}
			fields := branchFields(target)
			fields[f.field] = f.value
			stored, why := create(side, fields, pair)
			switch {
			case strings.HasPrefix(why, "rejected "):
				got[key] = "refused " + strings.TrimPrefix(why, "rejected ")
			case why != "":
				got[key] = why
			case stored == nil:
				got[key] = "stored, but the reread has no " + side
			default:
				if _, ok := stored[f.field]; !ok {
					got[key] = "stripped"
				} else if jsonEqual(stored[f.field], f.value) {
					got[key] = "stored as written"
				} else {
					got[key] = "stored as " + jsonText(stored[f.field])
				}
			}
		}
	}

	// The fields no branch governs, each written onto a base policy that
	// sends neither side anything but its zone and ANY.
	base := firewallPolicyProbeBase("", 0, "", "")
	topLevel := map[string]string{}
	basePair := [2]string{"internal", "external"}
	for _, c := range v2TopLevelCandidates(t, root, running, "FirewallPolicy", reflect.TypeFor[FirewallPolicy]()) {
		if _, sent := base[c.wire]; sent {
			continue
		}
		if c.unmeasured != "" {
			topLevel[c.wire] = behavior.OutcomeUnmeasured(c.unmeasured)
			continue
		}
		stored, why := createDoc(basePair, func(doc map[string]any) { doc[c.wire] = c.values[0] })
		topLevel[c.wire] = writeOutcome(stored, c.wire, c.values[0], lastStatus, lastRefusal, why)
	}

	if behaviorWriteRequested() {
		mergeBehaviorArtifact(t, root, running, func(a *behavior.Artifact) {
			if a.Writes == nil {
				a.Writes = map[string]behavior.WriteContract{}
			}
			w := a.Writes["FirewallPolicy"]
			w.StoredWhenWritten = topLevel
			// The branches stay class-declared: only the outcomes are
			// written, so no measured AppliesWhen competes with them.
			w.FieldOutcomes = outcomes
			a.Writes["FirewallPolicy"] = w
		})
	} else {
		compareFieldOutcomes(t, root, "FirewallPolicy", outcomes)
		compareStoredWhenWritten(t, root, "FirewallPolicy", topLevel)
	}
	checkFacts(t, "V2ClassFieldsStored", running, got, v2ClassFieldsStoredFacts)
}

// TestIntegrationV2ClassTypesNat measures the three NAT ports the classes
// retyped from integer to string: the rule's translated port and the port of
// each address-and-port filter. Each is sent as a JSON number and as a JSON
// string on an otherwise valid DNAT rule, and the stored rule is read back by
// id for the JSON type it carries. A control rule with the filter set up but
// no port at all says whether a refusal of both forms is about the port.
func TestIntegrationV2ClassTypesNat(t *testing.T) {
	ctx, c, s := controllertest.MutatingHarness(t, 15*time.Minute)
	running := runningControllerVersion(ctx, t, s, c.Site)
	path := "/v2/api/site/" + c.Site + "/nat"
	wanID := ensureWANNetwork(ctx, t, s, c.Site)
	if wanID == "" {
		t.Fatal("no WAN network; every NAT create would fail for the wrong reason")
	}

	filter := func(filterType string) map[string]any {
		f := map[string]any{
			"filter_type": filterType, "firewall_group_ids": []string{},
			"invert_address": false, "invert_port": false,
		}
		if filterType == "ADDRESS_AND_PORT" {
			f["address"] = "198.51.100.7"
		}
		return f
	}
	n := 0
	// rule is a DNAT on tcp, the shape that translates a port: DNAT takes
	// in_interface and ip_address (see TestIntegrationNatUpdateEmptyVsAbsentReread).
	// Two creates without a rule_index collide, so each names its own.
	rule := func(field string, port any) map[string]any {
		n++
		doc := map[string]any{
			"enabled": true, "type": "DNAT", "ip_version": "IPV4", "protocol": "tcp",
			"in_interface": wanID, "ip_address": "192.0.2.66",
			"description": fmt.Sprintf("v2class-nat-%d", n), "rule_index": 30100 + n,
			"source_filter": filter("NONE"), "destination_filter": filter("NONE"),
		}
		switch field {
		case "port":
			// A translated port needs a destination port filter beside it
			// (see natDNATBranch), sent in the string form both releases
			// store, so only the translated port varies.
			f := filter("ADDRESS_AND_PORT")
			f["port"] = "8080"
			doc["destination_filter"] = f
			if port != nil {
				doc["port"] = port
			}
		case "source_filter.port", "destination_filter.port":
			name, _, _ := strings.Cut(field, ".")
			f := filter("ADDRESS_AND_PORT")
			if port != nil {
				f["port"] = port
			}
			doc[name] = f
		}
		return doc
	}
	measure := func(field string, port any) string {
		body, status, err := s.PostJSON(ctx, path, rule(field, port))
		if status == 0 {
			t.Fatalf("transport to %s: %v", path, err)
		}
		if status/100 != 2 {
			return refusalWithMessage(status, body)
		}
		id := objectID(firstData(t, body))
		if id == "" {
			return fmt.Sprintf("accepted (HTTP %d) with no id", status)
		}
		defer s.DeleteJSON(context.WithoutCancel(ctx), path+"/"+id) //nolint:errcheck
		read, getStatus, err := s.GetJSON(ctx, path+"/"+id)
		if getStatus != 200 {
			return fmt.Sprintf("accepted, but reading it back answered HTTP %d (%v)", getStatus, err)
		}
		stored := firstData(t, read)
		if name, sub, nested := strings.Cut(field, "."); nested {
			f, _ := stored[name].(map[string]any)
			return "stored, reads back " + wireForm(f, sub)
		}
		return "stored, reads back " + wireForm(stored, field)
	}

	got := map[string]string{}
	for _, field := range []string{"port", "source_filter.port", "destination_filter.port"} {
		got[field+" omitted"] = measure(field, nil)
		got[field+" as number 8080"] = measure(field, 8080)
		got[field+" as string \"8080\""] = measure(field, "8080")
	}
	checkFacts(t, "V2ClassTypesNat", running, got, v2ClassTypesNatFacts)
}

// TestIntegrationV2ClassTypesDnsRecord measures priority, ttl and weight,
// which the classes made omittable (a pointer) where the hand-written
// definition had a plain integer. The question is what omitting one does:
// refused, stored absent, stored as 0, or stored as a default. SRV takes all
// three and MX takes priority, so those are the types each field is omitted
// from, one at a time, against a control carrying what the write-contract
// probe's body for that type carries (its MX body has no ttl, and SRV is the
// one type it found to admit all of port, priority, weight and ttl). Every stored
// record is read back from the list (there is no by-id read) for the JSON
// type of each field.
func TestIntegrationV2ClassTypesDnsRecord(t *testing.T) {
	ctx, c, s := controllertest.PrivateMutatingHarness(t, 15*time.Minute)
	running := runningControllerVersion(ctx, t, s, c.Site)
	path := "/v2/api/site/" + c.Site + "/static-dns"

	// The bodies TestIntegrationDNSRecordWriteContract creates; an SRV key
	// has to name a service and a protocol.
	srv := func(suffix string) map[string]any {
		return map[string]any{
			"enabled": true, "record_type": "SRV", "ttl": 3600,
			"key": "_sip._tcp.s" + suffix + ".v2class.example.com", "value": "srv.example.com",
			"port": 5060, "priority": 10, "weight": 20,
		}
	}
	mx := func(suffix string) map[string]any {
		return map[string]any{
			"enabled": true, "record_type": "MX",
			"key": "mx" + suffix + ".v2class.example.com", "value": "mail.example.com",
			"priority": 10,
		}
	}
	measure := func(doc map[string]any) string {
		body, status, err := s.PostJSON(ctx, path, doc)
		if status == 0 {
			t.Fatalf("transport to %s: %v", path, err)
		}
		if status/100 != 2 {
			return refusalWithMessage(status, body)
		}
		id := objectID(firstData(t, body))
		if id == "" {
			return fmt.Sprintf("accepted (HTTP %d) with no id", status)
		}
		defer s.DeleteJSON(context.WithoutCancel(ctx), path+"/"+id) //nolint:errcheck
		list, listStatus, err := s.GetJSON(ctx, path)
		if listStatus != 200 {
			return fmt.Sprintf("accepted, but listing %s answered HTTP %d (%v)", path, listStatus, err)
		}
		for _, item := range asSlice(list) {
			if m, _ := item.(map[string]any); m != nil && objectID(m) == id {
				return fmt.Sprintf("stored, priority=%s ttl=%s weight=%s",
					wireForm(m, "priority"), wireForm(m, "ttl"), wireForm(m, "weight"))
			}
		}
		return "accepted but absent on reread"
	}

	got := map[string]string{
		"SRV control": measure(srv("-control")),
		"MX control":  measure(mx("-control")),
	}
	for _, field := range []string{"priority", "ttl", "weight"} {
		doc := srv("-no-" + field)
		delete(doc, field)
		got["SRV without "+field] = measure(doc)
	}
	doc := mx("-no-priority")
	delete(doc, "priority")
	got["MX without priority"] = measure(doc)
	checkFacts(t, "V2ClassTypesDnsRecord", running, got, v2ClassTypesDnsRecordFacts)
}

// TestIntegrationV2ClassTypesOSPFRouter measures the four OSPF interface
// timers and weights the classes retyped from string to integer: cost,
// dead_interval, hello_interval and priority. Each is sent as a JSON number
// and as a JSON string beside the other three as numbers, and the router is
// read back from the list (there is no by-id read) for the JSON type it
// stored. The four cannot be sent one at a time: each has a minimum of 1,
// and 10.6.109 and 11.0.104 read an omitted one as 0 and refuse the router.
// Two controls frame them: the interface with none of the four, and with all
// four as numbers.
//
// The router body and its gating are TestIntegrationOSPFRouterWriteContract's.
// A site holds one router, so every create is deleted before the next, and a
// failed delete stops the test rather than let every later case measure "one
// already exists".
func TestIntegrationV2ClassTypesOSPFRouter(t *testing.T) {
	ctx, c, s := controllertest.PrivateMutatingHarness(t, 15*time.Minute)
	running := runningControllerVersion(ctx, t, s, c.Site)

	lanID := defaultLANNetworkID(ctx, t, s, c.Site)
	if lanID == "" {
		t.Fatal("no corporate network on the site; an OSPF area naming nothing would fail for the wrong reason")
	}
	path := "/v2/api/site/" + c.Site + "/ospf/router"

	router := func(iface map[string]any) map[string]any {
		return map[string]any{
			"enabled":                       true,
			"router_id":                     "0.0.0.1",
			"announce_default_route":        false,
			"redistribute_bgp_routes":       false,
			"redistribute_connected_routes": false,
			"redistribute_static_routes":    false,
			"interfaces":                    []any{iface},
			"areas": []any{map[string]any{
				"area_id":     "0.0.0.0",
				"area_type":   "normal",
				"name":        "probe-area",
				"network_ids": []string{lanID},
			}},
		}
	}
	iface := func() map[string]any {
		return map[string]any{
			"network_id": lanID, "authentication_type": "off", "passive_interface": false,
		}
	}
	numbers := map[string]int{"cost": 10, "dead_interval": 40, "hello_interval": 10, "priority": 1}
	timers := []string{"cost", "dead_interval", "hello_interval", "priority"}

	measure := func(i map[string]any) string {
		body, status, err := s.PostJSON(ctx, path, router(i))
		if status == 0 {
			t.Fatalf("transport to %s: %v", path, err)
		}
		if status/100 != 2 {
			return refusalWithMessage(status, body)
		}
		id := objectID(firstData(t, body))
		if id == "" {
			t.Fatalf("created OSPF router carries no id; it cannot be deleted and would poison every later case: %v", body)
		}
		defer func() {
			// The delete answers 204 with no body; only the status counts.
			if body, status, err := s.DeleteJSON(ctx, path+"/"+id); status/100 != 2 {
				t.Fatalf("delete ospf/router/%s (HTTP %d): %v %v", id, status, body, err)
			}
		}()
		list, listStatus, err := s.GetJSON(ctx, path)
		if listStatus != 200 {
			return fmt.Sprintf("accepted, but listing %s answered HTTP %d (%v)", path, listStatus, err)
		}
		for _, item := range asSlice(list) {
			m, _ := item.(map[string]any)
			if m == nil || objectID(m) != id {
				continue
			}
			ifaces := asSlice(m["interfaces"])
			if len(ifaces) == 0 {
				return "stored, but with no interfaces"
			}
			stored, _ := ifaces[0].(map[string]any)
			parts := make([]string, 0, len(timers))
			for _, f := range timers {
				parts = append(parts, f+"="+wireForm(stored, f))
			}
			return "stored, " + strings.Join(parts, " ")
		}
		return "accepted but absent on reread"
	}

	got := map[string]string{}
	got["interface without timers"] = measure(iface())
	all := iface()
	for f, v := range numbers {
		all[f] = v
	}
	got["interface with all four as numbers"] = measure(all)
	for _, f := range timers {
		asNumber := maps.Clone(all)
		got[fmt.Sprintf("%s as number %d", f, numbers[f])] = measure(asNumber)
		asString := maps.Clone(all)
		asString[f] = fmt.Sprint(numbers[f])
		got[fmt.Sprintf("%s as string \"%d\"", f, numbers[f])] = measure(asString)
	}
	checkFacts(t, "V2ClassTypesOSPFRouter", running, got, v2ClassTypesOSPFRouterFacts)
}
