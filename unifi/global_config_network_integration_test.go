//go:build integration

package unifi

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/ubiquiti-community/go-unifi/internal/behavior"
	"github.com/ubiquiti-community/go-unifi/internal/controllertest"
)

// TestIntegrationGlobalConfigNetworkMdns measures the gateway's mDNS proxy
// scope on the site's global network configuration: which spellings of
// mdns_enabled_for the controller stores, whether a network list under
// "some" round-trips, and whether a network's own mdns_enabled moves with
// the site-wide choice. The configuration is one object per site, read with
// GET and replaced with PUT, so every write starts from the object as read
// and the original is written back at the end.
//
// It runs only in record runs until its facts are pinned from one.
func TestIntegrationGlobalConfigNetworkMdns(t *testing.T) {
	if !behaviorWriteRequested() {
		t.Skip("not measured yet: the next record run (BEHAVIOR_WRITE=1) measures it, and its facts are pinned from that run")
	}
	ctx, c, s := controllertest.PrivateMutatingHarness(t, 10*time.Minute)
	root, _, running := behaviorGate(ctx, t, s, c.Site)
	path := "/v2/api/site/" + c.Site + "/global/config/network"

	read := func() map[string]any {
		body, status, err := s.GetJSON(ctx, path)
		mustTransport(t, err)
		m, _ := body.(map[string]any)
		if status != 200 || m == nil {
			t.Fatalf("GET %s: HTTP %d %s", path, status, jsonText(body))
		}
		return m
	}
	original := read()
	t.Cleanup(func() {
		restore, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if body, status, err := s.PutJSON(restore, path, original); err != nil || status/100 != 2 {
			t.Errorf("restore %s: HTTP %d %v %s", path, status, err, jsonText(body))
		}
	})
	lanID := defaultLANNetworkID(ctx, t, s, c.Site)
	if lanID == "" {
		t.Fatal("no corporate network on the site; the network list under some would name nothing")
	}
	lanMdns := func() string {
		return fmt.Sprint(fetchNetwork(ctx, t, s, c.Site, lanID)["mdns_enabled"])
	}

	// The hand-written settings.GlobalNetwork reads the v1 setting of the same
	// name. Whether it mirrors this object decides whether it can be retired.
	v1Setting := func() string {
		body, status, err := s.GetJSON(ctx, "/api/s/"+c.Site+"/get/setting/global_network")
		mustTransport(t, err)
		if status != 200 {
			return fmt.Sprintf("HTTP %d", status)
		}
		data, _ := firstData(t, body)["mdns_enabled_for"]
		return fmt.Sprint(data)
	}

	facts := map[string]string{
		"networkconf mdns_enabled before":                   lanMdns(),
		"v1 setting global_network mdns_enabled_for before": v1Setting(),
	}
	constants, jsonValues, ok := v2EnumCandidates(t, running, "GlobalConfigNetwork", "mdns_enabled_for")
	if !ok {
		t.Fatal("the classes name no constants for GlobalConfigNetwork.mdns_enabled_for")
	}
	vocab := behavior.EnumVocabulary{Accepted: map[string]string{}}
	for _, constant := range constants {
		measured := false
		for _, spelling := range v2Spellings(constant, jsonValues) {
			key := fmt.Sprintf("mdns_enabled_for %s as %q", constant, spelling)
			body := maps.Clone(original)
			body["mdns_enabled_for"] = spelling
			if constant == "SOME" {
				body["mdns_enabled_for_network_ids"] = []any{lanID}
			}
			reply, status, err := s.PutJSON(ctx, path, body)
			mustTransport(t, err)
			refusal, _ := reply.(map[string]any)
			switch {
			case status/100 == 2:
				stored := read()
				vocab.Accepted[spelling] = fmt.Sprint(stored["mdns_enabled_for"])
				facts[key] = "stored as " + fmt.Sprint(stored["mdns_enabled_for"])
				facts[key+": networkconf mdns_enabled"] = lanMdns()
				facts[key+": v1 setting global_network mdns_enabled_for"] = v1Setting()
				if constant == "SOME" {
					facts[key+": network ids"] = jsonText(stored["mdns_enabled_for_network_ids"])
				}
				measured = true
			case unreadableValue(refusal):
				vocab.Refused = append(vocab.Refused, spelling)
				facts[key] = fmt.Sprintf("refused %d unreadable", status)
				measured = true
			default:
				facts[key] = fmt.Sprintf("unmeasured %d %s", status, v2ErrMessage(refusal))
			}
		}
		if !measured {
			vocab.Unmeasured = append(vocab.Unmeasured, constant)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(facts)) {
		t.Logf("FACT GlobalConfigNetworkMdns [%s, Network %s] %s: %s", lane(), running, k, facts[k])
	}
	if len(vocab.Accepted) == 0 {
		vocab.Accepted = nil
	}
	mergeBehaviorArtifact(t, root, running, func(a *behavior.Artifact) {
		if a.Writes == nil {
			a.Writes = map[string]behavior.WriteContract{}
		}
		w := a.Writes["GlobalConfigNetwork"]
		if w.Enums == nil {
			w.Enums = map[string]behavior.EnumVocabulary{}
		}
		w.Enums["mdns_enabled_for"] = vocab
		a.Writes["GlobalConfigNetwork"] = w
	})
}
