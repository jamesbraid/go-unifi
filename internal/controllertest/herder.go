package controllertest

import (
	"context"
	"errors"
	"os"
	"testing"

	"oddparts.dev/unifi-emu/herder"
)

// The herder is a separate process: the fixture runs whichever release the
// runner installed, through unifi-emu's herder client, which owns the stdout
// protocol, the child's timeouts and its SIGTERM teardown. Both coordinates
// come from the environment rather than from go.mod.
//
// A release herder carries a version-matched synthetic image, so the image
// variable is optional; a development build has no default and needs one.
const (
	herderBinEnv   = "UNIFI_TEST_HERDER_BIN"
	herderImageEnv = "UNIFI_TEST_HERDER_SYNTHETIC_IMAGE"
)

// DeviceRequest is one device to start. Only Model is required; anything left
// unset is allocated by the herder. There is deliberately no address field:
// Docker decides it once the container joins the network.
type DeviceRequest = herder.RequestDevice

// EmulatedDevice is one device the herder resolved and started, as its ready
// event published it.
//
// IP is the address Docker assigned, read back by inspection. It is NOT a
// device identity: devices batched into one synthetic container share a
// single IP by design, and the controller keys on MAC. Adopt by MAC.
type EmulatedDevice = herder.ReadyDevice

// herderOptions is the run StartDevices asks for. The startup and stop
// timeouts are left to the client's defaults, which is what lets deviceBoot
// be the client's own budget rather than a copy of it.
func herderOptions(c *Controller, devices []DeviceRequest) herder.Options {
	return herder.Options{
		Binary:    os.Getenv(herderBinEnv),
		Network:   c.Network,
		InformURL: c.InformURL,
		Devices:   devices,
		// A release herder resolves its own version-matched image; only a
		// development build needs one supplied.
		SyntheticImage: os.Getenv(herderImageEnv),
	}
}

// StartDevices runs a herder child process that starts devices as containers
// on the controller's own network, and returns the identities it published.
// It returns nil when the controller has no network to herd on: a
// UNIFI_TEST_URL target is an external controller whose inform plane is never
// the suite's to point devices at, and the UOS harness is unsupported for now
// (its -sim image seeds its own demo devices, and a seeded UOS image — the
// real target there — is not yet available).
//
// The caller keeps owning adoption and the assertions; this only produces
// resolved identities. Adopt by MAC: devices batched into one synthetic
// container share an IP by design.
//
// No runtime mapping is configured here, so the fleet is all-synthetic unless
// the runner itself has one installed — which is the runner's decision to
// make, not the fixture's.
func StartDevices(ctx context.Context, t *testing.T, c *Controller, devices ...DeviceRequest) []EmulatedDevice {
	t.Helper()

	if c.Network == "" || c.InformURL == "" {
		t.Log("controller owns no device network; not starting devices")
		return nil
	}

	// The child is not tied to ctx: a cancelled test context must not kill
	// it before its own SIGTERM cleanup removes the containers. ctx bounds
	// only the wait for ready; teardown answers to t.Cleanup.
	run, err := herder.Start(herderOptions(c, devices))
	if errors.Is(err, herder.ErrNotConfigured) {
		// A required gate must never be satisfiable by a skip, so CI's
		// UNIFI_TEST_REQUIRE turns the missing herder into a failure.
		if os.Getenv("UNIFI_TEST_REQUIRE") != "" {
			t.Fatalf("%s is required but not set", herderBinEnv)
		}
		t.Logf("%s is not set; not starting devices", herderBinEnv)
		return nil
	}
	if err != nil {
		t.Fatalf("start the herder: %v", err)
	}
	t.Cleanup(func() { stopHerder(t, run) })

	// Failures here do not repeat the child's stderr: stopHerder attaches it
	// once, at cleanup, for whatever failed the test.
	ready, err := run.Ready(ctx)
	if err != nil {
		t.Fatalf("herder never became ready: %v", err)
	}
	for _, d := range ready {
		t.Logf("herded device %d: model=%s mac=%s serial=%s name=%s ip=%s", d.Index, d.Model, d.MAC, d.Serial, d.Name, d.IP)
	}
	return ready
}

// stoppable is the part of *herder.Run the teardown drives.
type stoppable interface {
	Stop() error
	Stderr() string
}

// reporter is the slice of *testing.T the teardown reports through. It exists
// so the teardown's failure paths can be exercised by a test without that
// test failing: a subtest's failure propagates to its parent, so a fake
// recorder is the only way to assert on what a bad teardown reports.
type reporter interface {
	Errorf(format string, args ...any)
	Logf(format string, args ...any)
	Failed() bool
	Helper()
}

// stopHerder ends the run and fails the test on anything that went wrong
// over its life: a fleet that died after ready, a stdout that broke the
// protocol, a herder that had to be killed or exited unclean.
//
// It is also where a failed test gets the device-side story attached. The
// control protocol carries stable codes but no detail, and the assertions
// upstream only ever see the controller's view; the herder's stderr — its
// diagnostics and the aggregated device logs — is the only record of what
// the devices themselves were doing. Cleanup is the one place that sees both
// the run and the verdict, so every failure gets it, not just the ones this
// file raises.
func stopHerder(t reporter, run stoppable) {
	t.Helper()

	if err := run.Stop(); err != nil {
		t.Errorf("herder: %v", err)
	}
	// Last, so the evidence sits below whatever failed rather than above it.
	if t.Failed() {
		t.Logf("herder stderr:\n%s", run.Stderr())
	}
}
