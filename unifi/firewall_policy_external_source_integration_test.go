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
const externalSourceListingKept = "stored; collection still lists"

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
		return "stored; afterwards the collection lists " + listingAfter, true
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
// It has no pinned facts yet, so outside a record run it would fail every
// sweep as UNPINNED. It runs only under BEHAVIOR_WRITE until a record run has
// measured it and its facts are pinned.
func TestIntegrationFirewallPolicyExternalSourceBreaksListing(t *testing.T) {
	if !behaviorWriteRequested() {
		t.Skip("not measured yet: the next record run (BEHAVIOR_WRITE=1) measures it, and its facts are pinned from that run")
	}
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
		checkFacts(t, "FirewallPolicyExternalSourceBreaksListing", running, got, map[string]map[string]string{})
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

	if v, ok := externalSourceVerdict(status, after); ok {
		recordExternalSourceVerdict(t, root, running, v)
	} else {
		t.Logf("no EXTERNAL_SOURCE verdict for a create answered %s with the listing intact", got["create"])
	}
	checkFacts(t, "FirewallPolicyExternalSourceBreaksListing", running, got, map[string]map[string]string{})
}
