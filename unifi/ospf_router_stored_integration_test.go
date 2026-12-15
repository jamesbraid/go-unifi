//go:build integration

package unifi

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ubiquiti-community/go-unifi/internal/behavior"
	"github.com/ubiquiti-community/go-unifi/internal/controllertest"
)

// TestIntegrationOSPFRouterStoredWhenWritten measures which OSPF router
// fields a client can set: every field the classes declare that the base
// router does not already send, each written onto an otherwise valid
// router and read back. The interface's two authentication keys are
// written with the authentication type that takes them, and their verdict
// says whether a read returns the key as written, in clear. A router has
// no branches, so the verdicts are recorded as stored_when_written.
//
// It runs only in record runs until its facts are recorded by one; after
// that, every sweep compares against the artifact.
func TestIntegrationOSPFRouterStoredWhenWritten(t *testing.T) {
	ctx, c, s := controllertest.PrivateMutatingHarness(t, 15*time.Minute)
	root, _, running := behaviorGate(ctx, t, s, c.Site)
	if !behaviorWriteRequested() {
		art, _, err := behavior.Load(root)
		if err != nil {
			t.Fatal(err)
		}
		if len(art.Writes["OSPFRouter"].StoredWhenWritten) == 0 {
			t.Skip("not measured yet: the next record run (BEHAVIOR_WRITE=1) records it")
		}
	}

	lanID := defaultLANNetworkID(ctx, t, s, c.Site)
	if lanID == "" {
		t.Fatal("no corporate network on the site; an OSPF area naming nothing would fail for the wrong reason")
	}
	path := "/v2/api/site/" + c.Site + "/ospf/router"

	// The four timers are part of a valid interface: without them the
	// router is refused (TestIntegrationV2ClassTypesOSPFRouter).
	iface := func() map[string]any {
		return map[string]any{
			"network_id": lanID, "authentication_type": "off", "passive_interface": false,
			"cost": 10, "dead_interval": 40, "hello_interval": 10, "priority": 1,
		}
	}
	router := func() map[string]any {
		return map[string]any{
			"enabled": true, "router_id": "0.0.0.1", "announce_default_route": false,
			"redistribute_bgp_routes": false, "redistribute_connected_routes": false,
			"redistribute_static_routes": false,
			"interfaces":                 []any{iface()},
			"areas": []any{map[string]any{
				"area_id": "0.0.0.0", "area_type": "normal", "name": "probe-area", "network_ids": []string{lanID},
			}},
		}
	}

	var lastStatus int
	var lastRefusal any
	// write creates the router edit builds, rereads it, deletes it, and
	// returns the stored router or why nothing could be read back.
	write := func(edit func(r map[string]any)) (map[string]any, string) {
		body := router()
		edit(body)
		reply, status, err := s.PostJSON(ctx, path, body)
		if status == 0 {
			t.Fatalf("transport to %s: %v", path, err)
		}
		lastStatus, lastRefusal = status, reply
		if status/100 != 2 {
			return nil, refusalWithMessage(status, reply)
		}
		id := objectID(firstData(t, reply))
		if id == "" {
			t.Fatalf("created OSPF router carries no id; it cannot be deleted and would poison every later case: %v", reply)
		}
		defer func() {
			if body, status, err := s.DeleteJSON(ctx, path+"/"+id); status/100 != 2 {
				t.Fatalf("delete ospf/router/%s (HTTP %d): %v %v", id, status, body, err)
			}
		}()
		list, listStatus, err := s.GetJSON(ctx, path)
		if listStatus != 200 {
			return nil, fmt.Sprintf("accepted, but listing %s answered HTTP %d (%v)", path, listStatus, err)
		}
		for _, item := range asSlice(list) {
			if m, _ := item.(map[string]any); m != nil && objectID(m) == id {
				return m, ""
			}
		}
		return nil, "accepted but absent on reread"
	}
	firstIface := func(r map[string]any) map[string]any {
		if r == nil {
			return nil
		}
		ifaces := asSlice(r["interfaces"])
		if len(ifaces) == 0 {
			return nil
		}
		m, _ := ifaces[0].(map[string]any)
		return m
	}

	got := map[string]string{}
	base := router()
	for _, c := range v2TopLevelCandidates(t, root, running, "OSPFRouter", reflect.TypeFor[OSPFRouter]()) {
		if _, sent := base[c.wire]; sent {
			continue
		}
		if c.unmeasured != "" {
			got[c.wire] = behavior.OutcomeUnmeasured(c.unmeasured)
			continue
		}
		stored, why := write(func(r map[string]any) { r[c.wire] = c.values[0] })
		got[c.wire] = writeOutcome(stored, c.wire, c.values[0], lastStatus, lastRefusal, why)
	}

	baseIface := iface()
	for _, c := range ospfInterfaceCandidates(t, root, running) {
		key := "interfaces[]." + c.wire
		if _, sent := baseIface[c.wire]; sent || c.wire == "md5_authentication_keys" || c.wire == "plain_text_authentication_key" {
			continue
		}
		if c.unmeasured != "" {
			got[key] = behavior.OutcomeUnmeasured(c.unmeasured)
			continue
		}
		stored, why := write(func(r map[string]any) { r["interfaces"].([]any)[0].(map[string]any)[c.wire] = c.values[0] })
		got[key] = writeOutcome(firstIface(stored), c.wire, c.values[0], lastStatus, lastRefusal, why)
	}

	// The keys, each with the authentication type that takes it. A refusal
	// quotes only the key's length.
	const plainKey, md5Key = "probe-key", "probe-md5-key"
	stored, why := write(func(r map[string]any) {
		i := r["interfaces"].([]any)[0].(map[string]any)
		i["authentication_type"] = "plain_text"
		i["plain_text_authentication_key"] = plainKey
	})
	got["interfaces[].plain_text_authentication_key"] = secretOutcome(firstIface(stored), "plain_text_authentication_key", plainKey, lastStatus, lastRefusal, why)

	keys := []any{map[string]any{"id": 1, "key": md5Key}}
	stored, why = write(func(r map[string]any) {
		i := r["interfaces"].([]any)[0].(map[string]any)
		i["authentication_type"] = "md5"
		i["md5_authentication_keys"] = keys
	})
	md5 := ""
	if i := firstIface(stored); i != nil {
		if list := asSlice(i["md5_authentication_keys"]); len(list) > 0 {
			md5k, _ := list[0].(map[string]any)
			md5 = secretOutcome(md5k, "key", md5Key, lastStatus, lastRefusal, why)
		} else if why == "" {
			md5 = behavior.OutcomeStripped
		}
	}
	if md5 == "" {
		md5 = secretOutcome(nil, "key", md5Key, lastStatus, lastRefusal, why)
	}
	got["interfaces[].md5_authentication_keys[].key"] = md5

	for _, k := range slices.Sorted(maps.Keys(got)) {
		t.Logf("FACT OSPFRouterStoredWhenWritten [%s, Network %s] %s: %s", lane(), running, k, got[k])
	}
	if behaviorWriteRequested() {
		mergeBehaviorArtifact(t, root, running, func(a *behavior.Artifact) {
			if a.Writes == nil {
				a.Writes = map[string]behavior.WriteContract{}
			}
			w := a.Writes["OSPFRouter"]
			w.StoredWhenWritten = got
			a.Writes["OSPFRouter"] = w
		})
		return
	}
	compareStoredWhenWritten(t, root, "OSPFRouter", got)
}

// ospfInterfaceCandidates derives a value for every field the classes
// declare on an OSPF interface.
func ospfInterfaceCandidates(t *testing.T, root, running string) []applicabilityCandidate {
	t.Helper()
	path := v2DefinitionPath(root, running, "OSPFRouter")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the OSPFRouter definitions: %v", err)
	}
	var def map[string]any
	if err := json.Unmarshal(raw, &def); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	list, _ := def["interfaces"].([]any)
	if len(list) != 1 {
		t.Fatalf("%s defines interfaces as %T, not a list of one object", path, def["interfaces"])
	}
	ifaceDef, _ := list[0].(map[string]any)
	kinds := jsonFieldTypes(reflect.TypeFor[OSPFRouterInterfaces]())
	var out []applicabilityCandidate
	for _, wire := range slices.Sorted(maps.Keys(ifaceDef)) {
		values, why := applicabilityValues(ifaceDef[wire], kinds[wire])
		out = append(out, applicabilityCandidate{wire: wire, values: values, unmeasured: why})
	}
	return out
}

// secretOutcome is writeOutcome for a credential: a refusal gives only the
// key's length, and "stored" means a read returns the key as written, in
// clear.
func secretOutcome(stored map[string]any, field string, sent any, status int, refusal any, why string) string {
	if strings.HasPrefix(why, "rejected ") {
		code := ""
		if fields := strings.Fields(verdict(status, refusal)); len(fields) > 2 {
			code = fields[2]
		}
		return behavior.OutcomeRefused(status, code, sent, true)
	}
	return writeOutcome(stored, field, sent, status, refusal, why)
}
