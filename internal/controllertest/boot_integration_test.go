//go:build integration

package controllertest

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
)

// TestIntegrationControllerBoots proves the harness end to end: container
// up, simulation admin seeded, classic API answering. Set
// UNIFI_TEST_EXPECT_VERSION to also prove a specific controller build was
// actually installed — without an explicit expectation, a stale or
// mistagged UNIFI_TEST_IMAGE can boot silently without anyone noticing the
// version drifted.
func TestIntegrationControllerBoots(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), HarnessBoot()+10*time.Minute)
	defer cancel()

	c := StartForHarness(ctx, t)
	s := c.NewSession(ctx, t)
	checkImageHealthWindow(ctx, t)

	// On the seeded lane every request below must ride on the API key alone.
	// A session cookie in the jar would mean an SSO login happened and the
	// key path went unexercised.
	if strings.EqualFold(os.Getenv("UNIFI_TEST_HARNESS"), "uos-seeded") {
		if s.apiKey == "" {
			t.Fatal("seeded lane session carries no X-API-KEY")
		}
		root, err := url.Parse(c.RootURL)
		if err != nil {
			t.Fatalf("console root %q: %v", c.RootURL, err)
		}
		defer func() {
			if cookies := s.client.Jar.Cookies(root); len(cookies) != 0 {
				t.Errorf("seeded lane session holds %d cookie(s) after its requests; it should authenticate "+
					"with X-API-KEY alone", len(cookies))
			}
		}()
	}

	body, status, err := s.GetJSON(ctx, "/api/s/"+c.Site+"/stat/sysinfo")
	if err != nil || status != 200 {
		t.Fatalf("sysinfo: status=%d err=%v", status, err)
	}
	t.Logf("sysinfo: %#v", body)

	wrapped, ok := body.(map[string]any)
	if !ok || wrapped["data"] == nil {
		t.Fatalf("unexpected sysinfo shape: %#v", body)
	}

	runningVersion := sysinfoVersion(wrapped)
	if runningVersion == "" {
		// The Integration API names the version without a site, the fallback
		// the SDK takes too (measured on Network 11.0.104, where status
		// carries no server_version).
		if info, status, err := s.GetJSON(ctx, "/integration/v1/info"); err == nil && status == 200 {
			if m, ok := info.(map[string]any); ok {
				runningVersion, _ = m["applicationVersion"].(string)
			}
		}
	}
	t.Logf("controller version: %q", runningVersion)

	// A seeded console is the only way to run Network 11, which has no
	// simulation mode, so nothing else stands between this arm and a silent
	// "" compared against a pin. An empty version there is a failure in its
	// own right, not a mismatch to report later.
	if strings.EqualFold(os.Getenv("UNIFI_TEST_HARNESS"), "uos-seeded") && runningVersion == "" {
		t.Fatalf("seeded UniFi OS reported no Network version from sysinfo or integration/v1/info: %#v", body)
	}

	// The UOS arm carries its expectation in code rather than from the
	// environment, because CI sets UNIFI_TEST_EXPECT_VERSION on the standalone
	// leg only, and an expectation nobody sets is what let this arm run two
	// Network releases behind while reporting green. The expectation is the
	// captured version: the UOS image installs the pinned Network app with the
	// product's own updater, so both harnesses boot what schemas/VERSION names.
	if strings.EqualFold(os.Getenv("UNIFI_TEST_HARNESS"), "uos") && os.Getenv("UNIFI_UOS_IMAGE") == "" {
		if want := classicVersion(t); runningVersion != want {
			t.Errorf("UOS image %s should bundle Network %s (the floor, or schemas/VERSION without one) "+
				"but the controller reports %q; bump uosDefaultImage to match",
				uosDefaultImage, want, runningVersion)
		}
	}
	// The seeded console is the lane that runs the captured release itself.
	if strings.EqualFold(os.Getenv("UNIFI_TEST_HARNESS"), "uos-seeded") && os.Getenv("UNIFI_UOS_SEEDED_IMAGE") == "" {
		if want := capturedVersion(t); runningVersion != want {
			t.Errorf("seeded UOS image %s should bundle Network %s (schemas/VERSION) but the controller "+
				"reports %q; bump uosSeededImage to match", uosSeededImage, want, runningVersion)
		}
	}

	if wantVersion := os.Getenv("UNIFI_TEST_EXPECT_VERSION"); wantVersion != "" {
		if runningVersion == "" {
			t.Errorf("cannot verify controller pin: UNIFI_TEST_EXPECT_VERSION=%q but sysinfo shape yielded no version", wantVersion)
		} else if runningVersion != wantVersion {
			t.Errorf("expected controller version %q (from UNIFI_TEST_EXPECT_VERSION) was not booted; controller reports %q", wantVersion, runningVersion)
		}
	}
}

// sysinfoVersion walks a decoded {"meta":...,"data":[{...,"version":"x"}]}
// sysinfo response and returns the version field of the first data entry,
// or "" if the shape doesn't match.
func sysinfoVersion(body map[string]any) string {
	data, ok := body["data"].([]any)
	if !ok || len(data) == 0 {
		return ""
	}
	entry, ok := data[0].(map[string]any)
	if !ok {
		return ""
	}
	version, _ := entry["version"].(string)
	return version
}

// checkImageHealthWindow compares the booted UniFi OS image's own HEALTHCHECK
// with the settings uos.go copies from it. Every boot budget derives from
// those settings, so an image whose health window grew would otherwise have
// its slow boots cut off before Docker's own verdict, by budgets that look
// generous in the code.
func checkImageHealthWindow(ctx context.Context, t *testing.T) {
	t.Helper()
	var (
		image                               string
		startPeriod, interval, probeTimeout time.Duration
		retries                             int
	)
	switch harness := os.Getenv("UNIFI_TEST_HARNESS"); {
	case strings.EqualFold(harness, "uos"):
		image = uosImageFromEnv()
		startPeriod, interval, probeTimeout, retries = uosSimStartPeriod, uosSimProbeInterval, uosSimProbeTimeout, uosSimProbeRetries
	case strings.EqualFold(harness, "uos-seeded"):
		image = uosSeededImageFromEnv()
		startPeriod, interval, probeTimeout, retries = uosSeededStartPeriod, uosSeededProbeInterval, uosSeededProbeTimeout, uosSeededProbeRetries
	default:
		return
	}
	cli, err := testcontainers.NewDockerClientWithOpts(ctx)
	if err != nil {
		t.Fatalf("docker client: %v", err)
	}
	defer cli.Close()
	res, err := cli.ImageInspect(ctx, image)
	if err != nil {
		t.Fatalf("inspect %s: %v", image, err)
	}
	if res.Config == nil || res.Config.Healthcheck == nil {
		t.Fatalf("%s declares no HEALTHCHECK, but the boot budget is derived from one", image)
	}
	hc := res.Config.Healthcheck
	if hc.StartPeriod != startPeriod || hc.Interval != interval || hc.Timeout != probeTimeout || hc.Retries != retries {
		t.Errorf("%s declares HEALTHCHECK start-period=%v interval=%v timeout=%v retries=%d; uos.go copies start-period=%v interval=%v timeout=%v retries=%d. Update the constants beside the pin.",
			image, hc.StartPeriod, hc.Interval, hc.Timeout, hc.Retries, startPeriod, interval, probeTimeout, retries)
	}
}
