package controllertest

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Device is the subset of a stat/device document tests assert on.
type Device struct {
	MAC     string `json:"mac"`
	Model   string `json:"model"`
	Type    string `json:"type"`
	IP      string `json:"ip"`
	Name    string `json:"name"`
	State   int    `json:"state"`
	Adopted bool   `json:"adopted"`
}

// AdoptDevice adopts mac and blocks until the controller reports it
// connected (state=1, adopted=true).
//
// This controller build answers devmgr adopt with api.err.CannotAdopt /
// api.err.CanNotAdoptUnknownDevice when the pending doc is seconds old, and
// a failed attempt can reap the doc entirely (the device's next inform
// re-creates it). A human re-clicks Adopt; AdoptDevice does the same for up
// to two minutes, treating the device doc as the source of truth — a
// CannotAdopt after the adopt already landed controller-side is not a
// failure. Any other rejection is fatal immediately.
func (c *Controller) AdoptDevice(ctx context.Context, t *testing.T, s *Session, mac string) Device {
	t.Helper()

	adoptDeadline := time.Now().Add(2 * time.Minute)
	for {
		body, status, err := s.PostJSON(ctx, "/api/s/"+c.Site+"/cmd/devmgr", map[string]string{
			"cmd": "adopt",
			"mac": mac,
		})
		if err != nil {
			t.Fatalf("adopt %s: HTTP %d: %v", mac, status, err)
		}
		rc, msg := metaOf(body)
		if rc == "ok" {
			break
		}
		if !strings.Contains(strings.ToLower(msg), "cannotadopt") {
			t.Fatalf("adopt %s rejected: HTTP %d: %v", mac, status, body)
		}
		d, ok, derr := deviceByMAC(ctx, s, c.Site, mac)
		if derr != nil {
			// Without the doc we cannot tell a slow adopt from a landed
			// one; log it so a persistently failing stat/device is
			// visible when the deadline fires below.
			t.Logf("adopt %s: stat/device poll failed: %v", mac, derr)
		} else if ok && d.Adopted {
			t.Logf("adopt %s answered %s but the doc already shows adopted; continuing", mac, msg)
			break
		}
		if time.Now().After(adoptDeadline) {
			t.Fatalf("adopt %s still rejected (%s) after 2m; last response: %v", mac, msg, body)
		}
		t.Logf("adopt %s: %s; retrying", mac, msg)
		select {
		case <-ctx.Done():
			t.Fatalf("adopt %s: %v", mac, ctx.Err())
		case <-time.After(3 * time.Second):
		}
	}

	// The adopt landed; wait for the device to finish its inform handshake.
	connectDeadline := time.Now().Add(2 * time.Minute)
	var last Device
	for {
		d, ok, err := deviceByMAC(ctx, s, c.Site, mac)
		if err != nil {
			t.Fatalf("poll stat/device for %s: %v", mac, err)
		}
		if ok {
			last = d
			if d.State == 1 && d.Adopted {
				return d
			}
		}
		if time.Now().After(connectDeadline) {
			t.Fatalf("device %s never connected; last doc: %+v", mac, last)
		}
		select {
		case <-ctx.Done():
			t.Fatalf("waiting for %s to connect: %v (last doc %+v)", mac, ctx.Err(), last)
		case <-time.After(2 * time.Second):
		}
	}
}

// awaitPendingDevice waits for mac's stat/device doc to appear and returns
// it. A couple of inform cycles land the doc; 2m is the ceiling for an
// inform going nowhere. The doc must NOT already be adopted — nobody has
// adopted it yet, and a spontaneously adopted doc would mean the MAC
// collided with something else.
func awaitPendingDevice(ctx context.Context, t *testing.T, c *Controller, s *Session, mac string) Device {
	t.Helper()

	deadline := time.Now().Add(2 * time.Minute)
	for {
		d, ok, err := deviceByMAC(ctx, s, c.Site, mac)
		if err != nil {
			t.Fatalf("poll stat/device for %s: %v", mac, err)
		}
		if ok {
			if d.Adopted {
				t.Fatalf("device %s appeared already adopted: %+v", mac, d)
			}
			return d
		}
		if time.Now().After(deadline) {
			t.Fatalf("device %s never appeared in stat/device", mac)
		}
		select {
		case <-ctx.Done():
			t.Fatalf("waiting for %s to appear: %v", mac, ctx.Err())
		case <-time.After(2 * time.Second):
		}
	}
}

// deviceByMAC returns the stat/device doc for mac in site; ok=false when
// the controller does not list it (a reaped pending doc is absent, not an
// error — the device's next inform re-creates it).
func deviceByMAC(ctx context.Context, s *Session, site, mac string) (Device, bool, error) {
	body, status, err := s.GetJSON(ctx, "/api/s/"+site+"/stat/device")
	if err != nil {
		return Device{}, false, err
	}
	if status != 200 {
		return Device{}, false, fmt.Errorf("stat/device: HTTP %d: %v", status, body)
	}
	devices, err := decodeDevices(body)
	if err != nil {
		return Device{}, false, err
	}
	for _, d := range devices {
		if strings.EqualFold(d.MAC, mac) {
			return d, true, nil
		}
	}
	return Device{}, false, nil
}

// decodeDevices re-marshals the session's generic JSON into typed docs;
// the raw session deliberately returns undecoded JSON, so typed consumers
// pay the re-encode at their boundary.
func decodeDevices(body any) ([]Device, error) {
	m, ok := body.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("unexpected stat/device shape: %T", body)
	}
	raw, err := json.Marshal(m["data"])
	if err != nil {
		return nil, err
	}
	var devices []Device
	if err := json.Unmarshal(raw, &devices); err != nil {
		return nil, err
	}
	return devices, nil
}

// metaOf unwraps a classic {"meta":{"rc":...,"msg":...}} envelope.
func metaOf(body any) (rc, msg string) {
	m, ok := body.(map[string]any)
	if !ok {
		return "", ""
	}
	meta, ok := m["meta"].(map[string]any)
	if !ok {
		return "", ""
	}
	rc, _ = meta["rc"].(string)
	msg, _ = meta["msg"].(string)
	return rc, msg
}
