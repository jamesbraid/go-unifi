package controllertest

import (
	"os"
	"strings"
	"time"

	"oddparts.dev/unifi-emu/herder"
)

// A test's context has to hold every boot it waits on and then the test's
// own work. A context sized as one literal total silently cuts off a boot
// budget nested inside it: a 10-minute test context around a 15-minute UniFi
// OS startup wait gave up on a slow runner after 9m42s, with the console
// still starting and its health check never asked. So a context is always a
// boot budget plus a work budget, and TestHarnessContextsHoldTheirBoots
// checks every call site.
const (
	// imagePullAllowance covers what happens before the startup wait
	// begins: pulling the image, creating the container and its network.
	// The slowest measured was 89s, a cold pull of the UniFi OS image on a
	// fresh runner; 1.5x that, rounded up.
	imagePullAllowance = 3 * time.Minute

	// standaloneStartup is the health-check wait the standalone controller
	// is started with.
	standaloneStartup = 5 * time.Minute

	// uosStartup is the longest health-check wait of the pinned UniFi OS
	// images, each of which waits its own image's health window (see
	// uosSimHealthWindow in uos.go). Under load a seeded console needs most
	// of the 25 minutes the image gives its seed.
	uosStartup = max(uosSimHealthWindow, uosSeededHealthWindow)

	// StandaloneBoot is what Start can take before it returns.
	StandaloneBoot = imagePullAllowance + standaloneStartup

	// UOSBoot is what StartUOS and StartUOSSeeded can take before they
	// return.
	UOSBoot = imagePullAllowance + uosStartup
)

// deviceBoot is what StartDevices, and AdoptGateway through it, wait for the
// herder's devices to come up: the herder client's own budget for the
// default startup timeout, which StartDevices leaves in place. A test that
// starts devices needs at least this much work budget.
func deviceBoot() time.Duration { return herder.DefaultStartupBudget }

// HarnessBoot is the boot budget of the controller StartForHarness picks
// for this run's UNIFI_TEST_HARNESS.
func HarnessBoot() time.Duration {
	switch harness := os.Getenv("UNIFI_TEST_HARNESS"); {
	case strings.EqualFold(harness, "uos"), strings.EqualFold(harness, "uos-seeded"):
		return UOSBoot
	}
	return StandaloneBoot
}
