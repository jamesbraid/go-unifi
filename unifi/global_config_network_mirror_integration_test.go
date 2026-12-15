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
// written to a value it does not hold and every candidate v1 setting is read
// before and after. A v1 field that moved is then written back through v1,
// and the v2 field read again. Only a pair that moves both ways is a mirror;
// a field whose write moved nothing is recorded "none". Everything is
// written back at the end.
//
// It runs only in record runs until its facts are recorded by one.
func TestIntegrationGlobalConfigNetworkMirrors(t *testing.T) {
	ctx, c, s := controllertest.PrivateMutatingHarness(t, 15*time.Minute)
	root, _, running := behaviorGate(ctx, t, s, c.Site)
	if !behaviorWriteRequested() {
		art, _, err := behavior.Load(root)
		if err != nil {
			t.Fatal(err)
		}
		if len(art.Writes["GlobalConfigNetwork"].Mirrors) == 0 {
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
		recordGlobalConfigNetwork(t, root, running, facts["served"], nil, facts)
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
	originalV1 := map[string]map[string]any{}
	for section := range globalConfigNetworkV1Sections {
		originalV1[section] = readV1(section)
	}
	t.Cleanup(func() {
		restore, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if body, status, err := s.PutJSON(restore, v2Path, original); err != nil || status/100 != 2 {
			t.Errorf("restore %s: HTTP %d %v %s", v2Path, status, err, jsonText(body))
		}
		for section, doc := range originalV1 {
			if doc == nil {
				continue
			}
			if body, status, err := s.PutJSON(restore, v1Set(section), doc); err != nil || status/100 != 2 {
				t.Errorf("restore setting %s: HTTP %d %v %s", section, status, err, jsonText(body))
			}
		}
	})

	lanID := defaultLANNetworkID(ctx, t, s, c.Site)
	if lanID == "" {
		t.Fatal("no corporate network on the site; a network list would name nothing")
	}
	// another picks a value for field that differs from what it holds.
	another := func(field string, current any) (any, bool) {
		if strings.HasSuffix(field, "_network_ids") {
			if len(asSlice(current)) == 0 {
				return []any{lanID}, true
			}
			return []any{}, true
		}
		constants, jsonValues, ok := v2EnumCandidates(t, running, "GlobalConfigNetwork", field)
		if !ok {
			return nil, false
		}
		for _, c := range constants {
			v := c
			if j := jsonValues[c]; j != "" {
				v = j
			}
			if fmt.Sprint(current) != v && !strings.EqualFold(c, "SOME") {
				return v, true
			}
		}
		return nil, false
	}
	putV2 := func(field string, value any) (int, any) {
		doc := maps.Clone(original)
		doc[field] = value
		body, status, err := s.PutJSON(ctx, v2Path, doc)
		mustTransport(t, err)
		return status, body
	}

	mirrors := map[string]string{}
	for _, field := range globalConfigNetworkScopeFields {
		if _, declared := original[field]; !declared {
			if _, ok := another(field, nil); !ok {
				continue
			}
		}
		value, ok := another(field, original[field])
		if !ok {
			facts[field] = "unmeasured: no other value to write"
			continue
		}
		before := map[string]map[string]any{}
		for section := range globalConfigNetworkV1Sections {
			before[section] = readV1(section)
		}
		status, body := putV2(field, value)
		if status/100 != 2 {
			facts[field] = "unmeasured: v2 write " + verdict(status, body)
			continue
		}
		var moved []string
		after := map[string]map[string]any{}
		for _, section := range slices.Sorted(maps.Keys(globalConfigNetworkV1Sections)) {
			after[section] = readV1(section)
			for k, v := range after[section] {
				if !jsonEqual(v, before[section][k]) {
					moved = append(moved, section+"."+k)
				}
			}
		}
		// Back to the original before the reverse direction.
		putV2(field, original[field])
		var both []string
		for _, sk := range moved {
			section, k, _ := strings.Cut(sk, ".")
			if b, st, _ := s.PutJSON(ctx, v1Set(section), map[string]any{k: after[section][k]}); st/100 != 2 {
				t.Logf("%s: writing %s back through v1 answered HTTP %d: %s", field, sk, st, jsonText(b))
				continue
			}
			got, _ := readV2()
			if jsonEqual(got[field], value) {
				both = append(both, globalConfigNetworkV1Sections[section]+"."+k)
			}
			s.PutJSON(ctx, v1Set(section), map[string]any{k: before[section][k]}) //nolint:errcheck
			putV2(field, original[field])
		}
		switch {
		case len(both) > 0:
			mirrors[field] = strings.Join(both, ",")
		case len(moved) > 0:
			mirrors[field] = "none"
			facts[field] = "moved " + strings.Join(moved, ",") + " one way only"
		default:
			mirrors[field] = "none"
		}
	}
	for _, k := range slices.Sorted(maps.Keys(mirrors)) {
		facts[k+" mirror"] = mirrors[k]
	}
	recordGlobalConfigNetwork(t, root, running, "", mirrors, facts)
}

// recordGlobalConfigNetwork logs the facts and, in a record run, writes
// whether the release serves the object and its mirrors; otherwise it
// compares with the artifact.
func recordGlobalConfigNetwork(t *testing.T, root, running, notServed string, mirrors map[string]string, facts map[string]string) {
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
			w.Mirrors = mirrors
			a.Writes["GlobalConfigNetwork"] = w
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
	for _, k := range slices.Sorted(maps.Keys(recorded.Mirrors)) {
		if g, ok := mirrors[k]; ok && g != recorded.Mirrors[k] {
			t.Errorf("GlobalConfigNetwork %s mirror: measured %q, recorded %q", k, g, recorded.Mirrors[k])
		}
	}
}
