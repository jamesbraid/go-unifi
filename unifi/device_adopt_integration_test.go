//go:build integration

package unifi

import (
	"errors"
	"testing"
	"time"

	"github.com/ubiquiti-community/go-unifi/internal/controllertest"
)

// TestIntegrationAdoptDeviceWithRetry drives the client's adopt helpers
// against an emulated switch that really informs its way in: seen while
// pending, adopted by MAC through whatever CannotAdopt window the controller
// opens, then connected. It also pins the two checks that must not trip on
// the wrong side of an adoption: a connected device is still a seen one, and
// is no longer a pending one.
func TestIntegrationAdoptDeviceWithRetry(t *testing.T) {
	ctx, c, _ := controllertest.PrivateMutatingHarness(t, 25*time.Minute)

	emulated := controllertest.StartDevices(ctx, t, c, controllertest.DeviceRequest{Model: "USM8P"})
	if len(emulated) != 1 {
		t.Skip("no emulated switch available for this controller target")
	}
	mac := emulated[0].MAC
	client := harnessClient(ctx, t, c)

	seen, err := client.WaitForDeviceSeen(ctx, c.Site, mac)
	if err != nil {
		t.Fatalf("WaitForDeviceSeen: %v", err)
	}
	t.Logf("seen: state %s, adopted=%t", seen.State, seen.Adopted)

	if _, err := client.WaitForDevicePending(ctx, c.Site, mac); err != nil {
		t.Fatalf("WaitForDevicePending: %v", err)
	}
	if err := client.AdoptDeviceWithRetry(ctx, c.Site, mac); err != nil {
		t.Fatalf("AdoptDeviceWithRetry: %v", err)
	}
	connected, err := client.WaitForDeviceConnected(ctx, c.Site, mac)
	if err != nil {
		t.Fatalf("WaitForDeviceConnected: %v", err)
	}
	if connected.State != DeviceStateConnected || !connected.Adopted {
		t.Fatalf("connected record: state %s, adopted=%t", connected.State, connected.Adopted)
	}

	if _, err := client.WaitForDeviceSeen(ctx, c.Site, mac); err != nil {
		t.Errorf("WaitForDeviceSeen on the connected device: %v", err)
	}
	var adopted *DeviceAlreadyAdoptedError
	if _, err := client.WaitForDevicePending(ctx, c.Site, mac); !errors.As(err, &adopted) {
		t.Errorf("WaitForDevicePending on the connected device = %v, want *DeviceAlreadyAdoptedError", err)
	}
}
