//go:build integration

package unifi

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ubiquiti-community/go-unifi/internal/behavior"
	"github.com/ubiquiti-community/go-unifi/internal/controllertest"
)

// globalConfigNetworkV1Sections are the v1 settings that could hold the same
// values as the global network configuration, by the Go type their facts are
// published under: the security posture, the IGMP snooping scope and the mDNS
// scope each have a v1 setting of their own.
var globalConfigNetworkV1Sections = map[string]string{
	"global_network": "SettingGlobalNetwork",
	"igmp_snooping":  "SettingIgmpSnooping",
	"mdns":           "SettingMdns",
}

// mirrorSide is one document a global network configuration field could
// share a value with: a v1 setting, or the network the field's list names.
type mirrorSide struct {
	goType string
	read   func() map[string]any
	// write sets one field and returns the controller's answer.
	write func(field string, value any) (int, any)
}

// globalConfigNetworkScopeFields are the fields of the global network
// configuration whose meaning a v1 setting could share.
var globalConfigNetworkScopeFields = []string{
	"default_security_posture",
	"flood_unknown_multicast_for_network_ids",
	"igmp_fastleave_for_network_ids",
	"igmp_snooping_for",
	"igmp_snooping_for_network_ids",
	"mdns_enabled_for",
	"mdns_enabled_for_network_ids",
}

// TestIntegrationGlobalConfigNetworkMirrors measures, per release, whether
// the global network configuration is served, and whether any of its scope
// fields is one stored value with a field of a v1 setting. Each field is
// written to every value it does not hold, SOME with its network list naming
// the LAN, and every candidate v1 setting is read before and after each. A v1 field that moved is then written back through v1,
// and the v2 field read again. Only a pair that moves both ways is a mirror.
// A field that moved one way only is a side effect, still two writers of one
// stored value for a consumer that manages both. What the v1 write-back did
// is recorded as the v1 setting's stored_when_written, since a refusal there
// means the v1 setting cannot set that field at all. Everything is written
// back at the end.
//
// It runs only in record runs until its side effects are recorded by one.
func TestIntegrationGlobalConfigNetworkMirrors(t *testing.T) {
	ctx, c, s := controllertest.PrivateMutatingHarness(t, 15*time.Minute)
	root, _, running := behaviorGate(ctx, t, s, c.Site)
	if !behaviorWriteRequested() {
		art, _, err := behavior.Load(root)
		if err != nil {
			t.Fatal(err)
		}
		if len(art.Writes["GlobalConfigNetwork"].SideEffects) == 0 {
			t.Skip("not measured yet: the next record run (BEHAVIOR_WRITE=1) records it")
		}
	}
	v2Path := "/v2/api/site/" + c.Site + "/global/config/network"
	v1Get := func(section string) string { return "/api/s/" + c.Site + "/get/setting/" + section }
	v1Set := func(section string) string { return "/api/s/" + c.Site + "/set/setting/" + section }

	readV2 := func() (map[string]any, int) {
		body, status, err := s.GetJSON(ctx, v2Path)
		mustTransport(t, err)
		m, _ := body.(map[string]any)
		return m, status
	}
	original, status := readV2()
	served := status == 200 && original != nil
	facts := map[string]string{"served": fmt.Sprintf("GET answered HTTP %d", status)}
	if !served {
		recordGlobalConfigNetwork(t, root, running, facts["served"], globalConfigNetworkMeasured{}, facts)
		return
	}
	readV1 := func(section string) map[string]any {
		body, status, err := s.GetJSON(ctx, v1Get(section))
		mustTransport(t, err)
		if status != 200 {
			return nil
		}
		return firstData(t, body)
	}
	lanID := defaultLANNetworkID(ctx, t, s, c.Site)
	if lanID == "" {
		t.Fatal("no corporate network on the site; a network list would name nothing")
	}
	netPath := "/api/s/" + c.Site + "/rest/networkconf/" + lanID
	sides := map[string]mirrorSide{}
	for section, goType := range globalConfigNetworkV1Sections {
		sides[section] = mirrorSide{
			goType: goType,
			read:   func() map[string]any { return readV1(section) },
			write: func(field string, value any) (int, any) {
				body, st, err := s.PutJSON(ctx, v1Set(section), map[string]any{"key": section, field: value})
				mustTransport(t, err)
				return st, body
			},
		}
	}
	// The network every *_network_ids write names: its own igmp_snooping
	// and mdns_enabled could be what the lists stand for.
	sides["networkconf"] = mirrorSide{
		goType: "Network",
		read:   func() map[string]any { return fetchNetwork(ctx, t, s, c.Site, lanID) },
		write: func(field string, value any) (int, any) {
			doc := fetchNetwork(ctx, t, s, c.Site, lanID)
			if doc == nil {
				t.Fatalf("network %s is gone", lanID)
			}
			doc[field] = value
			body, st, err := s.PutJSON(ctx, netPath, doc)
			mustTransport(t, err)
			return st, body
		},
	}
	originalV1 := map[string]map[string]any{}
	for section := range globalConfigNetworkV1Sections {
		originalV1[section] = readV1(section)
	}
	originalNet := fetchNetwork(ctx, t, s, c.Site, lanID)
	t.Cleanup(func() {
		restore, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if body, status, err := s.PutJSON(restore, v2Path, original); err != nil || status/100 != 2 {
			t.Errorf("restore %s: HTTP %d %v %s", v2Path, status, err, jsonText(body))
		}
		// The v2 restore already puts back the v1 keys it moved, and v1
		// refuses some of them outright (global_network's
		// default_security_posture on 10.6.109 and 11.1.61), so a whole
		// document is refused. Only keys that still differ are written.
		for section, doc := range originalV1 {
			if doc == nil {
				continue
			}
			now, status, err := s.GetJSON(restore, v1Get(section))
			if err != nil || status != 200 {
				t.Errorf("restore setting %s: read HTTP %d %v", section, status, err)
				continue
			}
			changed := map[string]any{"key": section}
			current := firstData(t, now)
			for k, v := range doc {
				if !jsonEqual(v, current[k]) {
					changed[k] = v
				}
			}
			if len(changed) == 1 {
				continue
			}
			if body, status, err := s.PutJSON(restore, v1Set(section), changed); err != nil || status/100 != 2 {
				t.Errorf("restore setting %s: HTTP %d %v %s", section, status, err, jsonText(body))
			}
		}
		if originalNet != nil {
			if body, status, err := s.PutJSON(restore, netPath, originalNet); err != nil || status/100 != 2 {
				t.Errorf("restore network %s: HTTP %d %v %s", lanID, status, err, jsonText(body))
			}
		}
	})
	// writes lists every write that changes field from current: each enum
	// value it does not hold, or a network list that does or does not name
	// the LAN. SOME names its networks through the companion list, so it is
	// written with that list naming the LAN. A side effect that only one
	// value triggers is still found.
	writes := func(field string, current any) []map[string]any {
		if strings.HasSuffix(field, "_network_ids") {
			var out []map[string]any
			for _, v := range []any{[]any{lanID}, []any{}} {
				if !jsonEqual(v, current) && !(len(asSlice(current)) == 0 && len(asSlice(v)) == 0) {
					out = append(out, map[string]any{field: v})
				}
			}
			return out
		}
		constants, jsonValues, ok := v2EnumCandidates(t, running, "GlobalConfigNetwork", field)
		if !ok {
			return nil
		}
		var out []map[string]any
		for _, c := range constants {
			v := c
			if j := jsonValues[c]; j != "" {
				v = j
			}
			if fmt.Sprint(current) == v {
				continue
			}
			w := map[string]any{field: v}
			if strings.EqualFold(c, "SOME") {
				companion := field + "_network_ids"
				if !slices.Contains(globalConfigNetworkScopeFields, companion) {
					continue
				}
				w[companion] = []any{lanID}
			}
			out = append(out, w)
		}
		return out
	}
	putV2 := func(change map[string]any) (int, any) {
		doc := maps.Clone(original)
		maps.Copy(doc, change)
		body, status, err := s.PutJSON(ctx, v2Path, doc)
		mustTransport(t, err)
		return status, body
	}
	restoreV2 := func() { putV2(nil) }

	mirrors := map[string]string{}
	sideEffects := map[string]string{}
	// writeBacks[goType][field] is what rewriting a moved v1 setting field
	// unchanged through v1 did, in StoredWhenWritten's terms.
	writeBacks := map[string]map[string]string{}
	for _, field := range globalConfigNetworkScopeFields {
		changes := writes(field, original[field])
		if len(changes) == 0 {
			facts[field] = "unmeasured: no other value to write"
			continue
		}
		both, oneWay := map[string]bool{}, map[string]bool{}
		measured := 0
		for _, change := range changes {
			label := field + "=" + jsonText(change[field])
			before := map[string]map[string]any{}
			for name, side := range sides {
				before[name] = side.read()
			}
			status, body := putV2(change)
			if status/100 != 2 {
				facts[label] = "unmeasured: v2 write " + verdict(status, body)
				continue
			}
			measured++
			var moved []string
			after := map[string]map[string]any{}
			for _, name := range slices.Sorted(maps.Keys(sides)) {
				after[name] = sides[name].read()
				for k, v := range after[name] {
					if !jsonEqual(v, before[name][k]) {
						moved = append(moved, name+"."+k)
					}
				}
			}
			facts[label+" moved"] = strings.Join(moved, ",")
			// Back to the original before the reverse direction.
			restoreV2()
			for _, sk := range moved {
				name, k, _ := strings.Cut(sk, ".")
				side := sides[name]
				qualified := side.goType + "." + k
				// The side holds its original value again. First the value
				// it read back after the v2 write, a real change.
				outcome := sideWriteOutcome(side, k, after[name][k], "as "+name+" read it after the v2 write")
				facts[label+" "+qualified+" write back"] = outcome
				// Then, once per field, the value it holds, unchanged, in
				// its own spelling: a setting that refuses even that cannot
				// write the field at all, whatever its vocabulary.
				if strings.HasPrefix(side.goType, "Setting") && writeBacks[side.goType][k] == "" {
					unchanged := sideWriteOutcome(side, k, side.read()[k], "the value "+name+" holds, unchanged")
					facts[qualified+" rewrite unchanged"] = unchanged
					if writeBacks[side.goType] == nil {
						writeBacks[side.goType] = map[string]string{}
					}
					writeBacks[side.goType][k] = unchanged
				}
				if strings.HasPrefix(outcome, behavior.OutcomeStored) {
					if got, _ := readV2(); jsonEqual(got[field], change[field]) {
						both[qualified] = true
					} else {
						oneWay[qualified] = true
					}
					side.write(k, before[name][k])
					restoreV2()
				} else {
					oneWay[qualified] = true
				}
			}
		}
		if measured == 0 {
			continue
		}
		for k := range both {
			delete(oneWay, k)
		}
		mirrors[field], sideEffects[field] = "none", "none"
		if len(both) > 0 {
			mirrors[field] = strings.Join(slices.Sorted(maps.Keys(both)), ",")
		}
		if len(oneWay) > 0 {
			sideEffects[field] = strings.Join(slices.Sorted(maps.Keys(oneWay)), ",")
		}
	}
	for _, k := range slices.Sorted(maps.Keys(mirrors)) {
		facts[k+" mirror"] = mirrors[k]
		facts[k+" side effects"] = sideEffects[k]
	}
	recordGlobalConfigNetwork(t, root, running, "", globalConfigNetworkMeasured{mirrors, sideEffects, writeBacks}, facts)
}

// sideWriteOutcome writes value to one field of side and reports what the
// controller did, in StoredWhenWritten's terms, naming the value sent and
// where it came from: "refused 400 api.err.Invalid (sent "BLOCK_ALL", as
// global_network read it after the v2 write)". A consumer can then tell a
// refusal of the side's own spelling from a refusal of a foreign one.
func sideWriteOutcome(side mirrorSide, field string, value any, provenance string) string {
	status, body := side.write(field, value)
	switch {
	case status/100 != 2:
		refused := behavior.OutcomeRefused(status, v1ErrCode(body), value, false)
		return strings.TrimSuffix(refused, ")") + ", " + provenance + ")"
	case !jsonEqual(side.read()[field], value):
		return fmt.Sprintf("%s (sent %s, %s)", behavior.OutcomeNotAsSent, jsonText(value), provenance)
	}
	return fmt.Sprintf("%s (sent %s, %s)", behavior.OutcomeStored, jsonText(value), provenance)
}

// globalConfigNetworkMeasured is what the mirrors probe records: per scope
// field its mirrors and its one-way side effects, and per v1 setting type
// what writing a moved field back through v1 did.
type globalConfigNetworkMeasured struct {
	mirrors, sideEffects map[string]string
	writeBacks           map[string]map[string]string
}

// recordGlobalConfigNetwork logs the facts and, in a record run, writes
// whether the release serves the object, its mirrors and side effects, and
// the write-back outcomes; otherwise it compares with the artifact.
func recordGlobalConfigNetwork(t *testing.T, root, running, notServed string, m globalConfigNetworkMeasured, facts map[string]string) {
	t.Helper()
	for _, k := range slices.Sorted(maps.Keys(facts)) {
		t.Logf("FACT GlobalConfigNetworkMirrors [%s, Network %s] %s: %s", lane(), running, k, facts[k])
	}
	if behaviorWriteRequested() {
		mergeBehaviorArtifact(t, root, running, func(a *behavior.Artifact) {
			if a.Writes == nil {
				a.Writes = map[string]behavior.WriteContract{}
			}
			w := a.Writes["GlobalConfigNetwork"]
			w.NotServed = notServed
			w.Mirrors = m.mirrors
			w.SideEffects = m.sideEffects
			a.Writes["GlobalConfigNetwork"] = w
			for goType, outcomes := range m.writeBacks {
				w := a.Writes[goType]
				if w.StoredWhenWritten == nil {
					w.StoredWhenWritten = map[string]string{}
				}
				maps.Copy(w.StoredWhenWritten, outcomes)
				a.Writes[goType] = w
			}
		})
		return
	}
	art, _, err := behavior.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	recorded := art.Writes["GlobalConfigNetwork"]
	if recorded.NotServed != notServed {
		t.Errorf("GlobalConfigNetwork served: measured not_served=%q, recorded %q", notServed, recorded.NotServed)
	}
	compare := func(what string, measured, recorded map[string]string) {
		for _, k := range slices.Sorted(maps.Keys(recorded)) {
			if g, ok := measured[k]; ok && g != recorded[k] {
				t.Errorf("%s %s: measured %q, recorded %q", what, k, g, recorded[k])
			}
		}
	}
	compare("GlobalConfigNetwork mirror", m.mirrors, recorded.Mirrors)
	compare("GlobalConfigNetwork side effects", m.sideEffects, recorded.SideEffects)
	for _, goType := range slices.Sorted(maps.Keys(m.writeBacks)) {
		compare(goType+" stored when written", m.writeBacks[goType], art.Writes[goType].StoredWhenWritten)
	}
}
