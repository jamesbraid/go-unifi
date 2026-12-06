//go:build integration

package unifi

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/ubiquiti-community/go-unifi/internal/behavior"
	"github.com/ubiquiti-community/go-unifi/internal/controllertest"
)

// TestIntegrationWireGuardPeerPresharedKey measures the peer's pre-shared
// key: what a read shows for a peer with none, whether a read returns a set
// key verbatim, which values a create accepts, and whether a key survives
// UpdateWireGuardPeerFields, which writes back the peer as read with only
// the named fields replaced. That last one is the path the Terraform
// provider takes, so a key survives a provider update exactly when the read
// returns it verbatim.
//
// The key is secret material. Nothing here prints one: every outcome is
// reduced to its shape (absent, null, empty, verbatim, or a different value
// of some length) or to the controller's error code.
func TestIntegrationWireGuardPeerPresharedKey(t *testing.T) {
	ctx, c, s := controllertest.MutatingHarness(t, 10*time.Minute)
	root, _, running := behaviorGate(ctx, t, s, c.Site)

	body, status, err := s.PostJSON(ctx, "/api/s/"+c.Site+"/rest/networkconf", map[string]any{
		"name": "psk-probe", "purpose": PurposeUserVPN, "enabled": true,
		"vpn_type": "wireguard-server", "ip_subnet": "10.197.0.1/24", "local_port": 51823,
		"x_wireguard_private_key": randomWireGuardKey(t),
	})
	if err != nil || status/100 != 2 {
		t.Fatalf("wireguard-server network rejected (HTTP %d): %v", status, err)
	}
	networkID := objectID(firstData(t, body))
	if networkID == "" {
		t.Fatal("the wireguard-server network carries no id")
	}
	defer s.DeleteJSON(ctx, "/api/s/"+c.Site+"/rest/networkconf/"+networkID) //nolint:errcheck

	users := "/v2/api/site/" + c.Site + "/wireguard/" + networkID + "/users"
	host := 1
	peer := func(key any, withKey bool) map[string]any {
		host++
		ip := fmt.Sprintf("10.197.0.%d", host)
		doc := map[string]any{
			"name": fmt.Sprintf("psk-peer-%d", host), "interface_ip": ip,
			"public_key": randomWireGuardKey(t), "allowed_ips": []any{ip + "/32"},
		}
		if withKey {
			doc["preshared_key"] = key
		}
		return doc
	}
	// create answers the status, the reply and the new peer's id. The reply
	// is never printed: on a create it can carry the key.
	create := func(doc map[string]any) (int, any, string) {
		body, status, err := s.PostJSON(ctx, users+"/batch", []any{doc})
		if status == 0 {
			t.Fatalf("transport to %s/batch: %v", users, err)
		}
		id := ""
		if status/100 == 2 {
			if peers := asSlice(body); len(peers) == 1 {
				m, _ := peers[0].(map[string]any)
				id = objectID(m)
			}
		}
		if id != "" {
			t.Cleanup(func() {
				s.PostJSON(context.Background(), users+"/batch_delete", []any{id}) //nolint:errcheck
			})
		}
		return status, body, id
	}
	read := func(id string) map[string]any {
		got, status, err := s.GetJSON(ctx, users)
		if err != nil || status != 200 {
			t.Fatalf("GET %s answered HTTP %d (%v)", users, status, err)
		}
		for _, item := range asSlice(got) {
			if m, _ := item.(map[string]any); objectID(m) == id {
				return m
			}
		}
		t.Fatalf("peer %s does not appear in GET %s", id, users)
		return nil
	}

	got := map[string]string{}

	// A peer created without a key.
	st, reply, id := create(peer(nil, false))
	if id == "" {
		t.Fatalf("a peer without a key was not created: %s", verdict(st, reply))
	}
	unset := read(id)
	got["read of a peer created without a key"] = keyShape(unset, "")

	// A valid key: 32 random bytes, base64.
	key := randomWireGuardKey(t)
	st, reply, id = create(peer(key, true))
	if id == "" {
		t.Fatalf("a peer with a 32-byte base64 key was not created: %s", verdict(st, reply))
	}
	if peers := asSlice(reply); len(peers) == 1 {
		m, _ := peers[0].(map[string]any)
		got["create reply for a valid key"] = keyShape(m, key)
	}
	got["read of a valid key"] = keyShape(read(id), key)

	// Which values a create takes. Each kind gets a fresh peer, so a stored
	// value is read back on its own.
	ones := bytes.Repeat([]byte{0xff}, 32)
	kinds := []struct{ kind, value string }{
		{"32-byte base64", randomWireGuardKey(t)},
		{"empty string", ""},
		{"16-byte base64", randomBase64(t, 16)},
		{"48-byte base64", randomBase64(t, 48)},
		{"32-byte base64 without padding", base64.RawStdEncoding.EncodeToString(randomBytes(t, 32))},
		{"32-byte base64url", base64.URLEncoding.EncodeToString(ones)},
		{"44 characters, not base64", "********************************************"},
	}
	values := map[string]string{}
	echoed := "no"
	for _, k := range kinds {
		st, reply, id := create(peer(k.value, true))
		var v string
		switch {
		case st/100 != 2:
			v = refusal(st, reply)
			if k.value != "" && bytes.Contains(mustJSON(t, reply), []byte(k.value)) {
				echoed = "yes"
			}
		case id == "":
			v = fmt.Sprintf("HTTP %d with no peer in the reply", st)
		default:
			if shape := keyShape(read(id), k.value); shape == "verbatim" {
				v = "stored"
			} else {
				v = "stored, read back as " + shape
			}
		}
		values[k.kind] = v
		got["create with "+k.kind] = v
	}
	got["a refusal echoes the submitted value"] = echoed

	// The provider's path: change allowed_ips through the masked update and
	// see whether the key survives.
	key = randomWireGuardKey(t)
	doc := peer(key, true)
	st, reply, id = create(doc)
	if id == "" {
		t.Fatalf("a peer for the masked update was not created: %s", verdict(st, reply))
	}
	client := harnessClient(ctx, t, c)
	moved := []string{fmt.Sprintf("10.197.0.%d/32", host), "10.197.1.0/24"}
	_, err = client.UpdateWireGuardPeerFields(ctx, c.Site, networkID, &WireGuardPeer{ID: id, AllowedIPs: moved}, "allowed_ips")
	if err != nil {
		var ae *APIError
		code := "no code"
		if errors.As(err, &ae) && ae.RC != "" {
			code = ae.RC
		}
		got["masked update of allowed_ips"] = "refused: " + code
	} else {
		after := read(id)
		if !jsonEqual(after["allowed_ips"], []any{moved[0], moved[1]}) {
			t.Errorf("the masked update did not store allowed_ips: %v", after["allowed_ips"])
		}
		got["masked update of allowed_ips"] = "key read back as " + keyShape(after, key)
	}

	if behaviorWriteRequested() {
		mergeBehaviorArtifact(t, root, running, func(a *behavior.Artifact) {
			if a.Writes == nil {
				a.Writes = map[string]behavior.WriteContract{}
			}
			w := a.Writes["WireGuardPeer"]
			if w.ValueVerdicts == nil {
				w.ValueVerdicts = map[string]map[string]string{}
			}
			w.ValueVerdicts["preshared_key"] = values
			w.AbsentWhenUnset = nil
			if got["read of a peer created without a key"] == "key absent" {
				w.AbsentWhenUnset = []string{"preshared_key"}
			}
			a.Writes["WireGuardPeer"] = w
		})
		t.Logf("recorded WireGuardPeer preshared_key verdicts: %v", values)
	}
	checkFacts(t, "WireGuardPeerPresharedKey", running, got, wireGuardPeerPresharedKeyFacts)
}

// keyShape says what a peer document holds for preshared_key against the
// value written, without printing the value.
func keyShape(peer map[string]any, wrote string) string {
	v, present := peer["preshared_key"]
	switch {
	case !present:
		return "key absent"
	case v == nil:
		return "null"
	}
	s, ok := v.(string)
	switch {
	case !ok:
		return fmt.Sprintf("a %T", v)
	case s == "":
		return "empty string"
	case wrote != "" && s == wrote:
		return "verbatim"
	}
	return fmt.Sprintf("a different %d-character value", len(s))
}

// refusal is verdict without its "rejected " prefix, in the form the value
// verdicts record ("400 api.err.Invalid").
func refusal(status int, body any) string {
	v := verdict(status, body)
	if len(v) > len("rejected ") && v[:len("rejected ")] == "rejected " {
		return v[len("rejected "):]
	}
	return v
}

func randomBytes(t *testing.T, n int) []byte {
	t.Helper()
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("crypto/rand: %v", err)
	}
	return buf
}

func randomBase64(t *testing.T, n int) string {
	t.Helper()
	return base64.StdEncoding.EncodeToString(randomBytes(t, n))
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("re-encode a reply: %v", err)
	}
	return b
}
