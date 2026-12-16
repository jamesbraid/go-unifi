//go:build integration

package unifi

import (
	"fmt"
	"testing"
	"time"

	"github.com/ubiquiti-community/go-unifi/internal/behavior"
	"github.com/ubiquiti-community/go-unifi/internal/controllertest"
)

// On 10.6.109 and 11.0.104 a firewall policy whose source matching_target is
// EXTERNAL_SOURCE is answered with HTTP 500 and no id, and from then on the
// site's firewall-policies listing answers HTTP 500 with a body that is not
// JSON. The class-fields, enum and dedicated probes record that outcome as
// FirewallPolicy value_verdicts["source.matching_target"]["EXTERNAL_SOURCE"],
// so a consumer can refuse the value before the controller wrecks the
// listing, and learn from a later release's artifact when it is fixed.

// externalSourceListingKept is the verdict for a release that stores an
// EXTERNAL_SOURCE policy and goes on listing.
const externalSourceListingKept = behavior.VerdictCollectionKept

// externalSourceVerdict reduces one EXTERNAL_SOURCE create to its value
// verdict: listingAfter is what the listing answered after the create, ""
// for a JSON 200. A listing that stopped answering is the verdict whatever
// the create answered, since the 500 that breaks it carries no id to show
// whether anything was stored. ok is false for any other outcome (a plain
// refusal), which none of the three probes has a verdict for: their pinned
// facts flag it instead.
func externalSourceVerdict(status int, listingAfter string) (verdict string, ok bool) {
	switch {
	case listingAfter != "":
		return behavior.VerdictCollectionBrokenPrefix + listingAfter, true
	case status/100 == 2:
		return externalSourceListingKept, true
	}
	return "", false
}

// recordExternalSourceVerdict writes the verdict into the running release's
// artifact, leaving the field's other value verdicts alone.
func recordExternalSourceVerdict(t *testing.T, root, running, verdict string) {
	t.Helper()
	mergeBehaviorArtifact(t, root, running, func(a *behavior.Artifact) {
		if a.Writes == nil {
			a.Writes = map[string]behavior.WriteContract{}
		}
		w := a.Writes["FirewallPolicy"]
		if w.ValueVerdicts == nil {
			w.ValueVerdicts = map[string]map[string]string{}
		}
		if w.ValueVerdicts["source.matching_target"] == nil {
			w.ValueVerdicts["source.matching_target"] = map[string]string{}
		}
		w.ValueVerdicts["source.matching_target"]["EXTERNAL_SOURCE"] = verdict
		a.Writes["FirewallPolicy"] = w
	})
	t.Logf("recorded FirewallPolicy source.matching_target EXTERNAL_SOURCE: %s", verdict)
}

// TestIntegrationFirewallPolicyExternalSourceBreaksListing isolates the
// EXTERNAL_SOURCE breakage on a fresh site: it lists, creates one policy
// whose source matching_target is EXTERNAL_SOURCE, lists, deletes it, and
// lists again. The class-fields and enum probes reach the same create only
// after dozens of others, so this is the measurement that says the create
// alone breaks the listing, and whether deleting what it made recovers it.
//
// The delete needs the policy's id. A create answered with HTTP 500 gives
// none, and the collection has no single-object GET, so the only way to find
// the policy by name is the listing, which is what broke.
//
// Measured 2026-12-16 on 10.6.109 (network and uos lanes) and 11.1.61
// (uos-seeded), the same on every lane: the create answers HTTP 500 with no
// id, and the listing stays broken after the delete that cannot be tried.
var externalSourceBreaksListingFacts = func() map[string]map[string]string {
	broken := "answers HTTP 500, not JSON"
	facts := map[string]string{
		"listing before the create": "lists",
		"create":                    "rejected 500 no reason given, no id",
		"listing after the create":  broken,
		"delete":                    "not attempted: no id, and the listing that would find it by name is broken",
		"listing after the delete":  broken,
	}
	return map[string]map[string]string{"network": facts, "uos": facts, "uos-seeded": facts}
}()

func TestIntegrationFirewallPolicyExternalSourceBreaksListing(t *testing.T) {
	ctx, c, s := controllertest.MutatingHarness(t, 10*time.Minute)
	root, _, running := behaviorGate(ctx, t, s, c.Site)
	zones := migrateToZoneBasedFirewall(ctx, t, s, c.Site)
	path := "/v2/api/site/" + c.Site + "/firewall-policies"

	got := map[string]string{}
	listing := func(key string) (items []any, broken string) {
		items, broken = v2Listing(ctx, s, path)
		got[key] = "lists"
		if broken != "" {
			got[key] = "answers " + broken
		}
		return items, broken
	}

	if _, broken := listing("listing before the create"); broken != "" {
		checkFacts(t, "FirewallPolicyExternalSourceBreaksListing", running, got, externalSourceBreaksListingFacts)
		return
	}

	// The zones the class-fields and enum probes tried first, where both saw
	// the create answered with HTTP 500.
	const name = "external-source-probe"
	doc := firewallPolicyProbeBase(name, 32000, zones["internal"], zones["external"])
	doc["create_allow_respond"] = false
	doc["source"] = map[string]any{"zone_id": zones["internal"], "matching_target": "EXTERNAL_SOURCE"}
	body, status, err := s.PostJSON(ctx, path, doc)
	if status == 0 {
		t.Fatalf("transport to %s: %v", path, err)
	}
	id := ""
	if status/100 == 2 {
		id = objectID(firstData(t, body))
	}
	switch {
	case status/100 != 2:
		got["create"] = verdict(status, body) + ", no id"
	case id == "":
		got["create"] = fmt.Sprintf("HTTP %d, no id", status)
	default:
		got["create"] = fmt.Sprintf("HTTP %d, an id", status)
	}

	items, after := listing("listing after the create")
	if id == "" && after == "" {
		if stored := firewallPolicyNamed(items, name); stored != nil {
			id = objectID(stored)
		}
	}
	switch {
	case id != "":
		_, delStatus, _ := s.DeleteJSON(ctx, path+"/"+id)
		got["delete"] = fmt.Sprintf("HTTP %d", delStatus)
	case after != "":
		got["delete"] = "not attempted: no id, and the listing that would find it by name is broken"
	default:
		got["delete"] = "not attempted: nothing by that name is listed"
	}
	listing("listing after the delete")

	if v, ok := externalSourceVerdict(status, after); ok && behaviorWriteRequested() {
		recordExternalSourceVerdict(t, root, running, v)
	} else if ok {
		art, _, err := behavior.Load(root)
		if err != nil {
			t.Fatal(err)
		}
		if rec := art.Writes["FirewallPolicy"].ValueVerdicts["source.matching_target"]["EXTERNAL_SOURCE"]; rec != v {
			t.Errorf("FirewallPolicy source.matching_target EXTERNAL_SOURCE: measured %q, recorded %q", v, rec)
		}
	} else {
		t.Logf("no EXTERNAL_SOURCE verdict for a create answered %s with the listing intact", got["create"])
	}
	checkFacts(t, "FirewallPolicyExternalSourceBreaksListing", running, got, externalSourceBreaksListingFacts)
}
