package controllertest

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
	"github.com/testcontainers/testcontainers-go/wait"
)

// StartForHarness boots the controller selected by UNIFI_TEST_HARNESS: "uos"
// boots the UniFi OS Server simulation image (StartUOS), "uos-seeded" boots
// the seeded real-mode console (StartUOSSeeded), and anything else —
// including unset — boots the standalone Network app -sim (Start).
// Network 11 removed simulation mode, so an 11.x controller can only run as
// "uos-seeded". It lets one integration suite run
// against both harnesses by varying the env per CI job, so the encoder and
// drift checks run against the full UOS stack as well as the standalone
// controller. Tests that are inherently one-harness (the gateway feature
// sweep, which needs the standalone sim; the seeded-UOS probes, which need
// the full console) call Start / StartUOSSeeded directly instead.
func StartForHarness(ctx context.Context, t testing.TB) *Controller {
	t.Helper()
	switch harness := os.Getenv("UNIFI_TEST_HARNESS"); {
	case strings.EqualFold(harness, "uos"):
		return StartUOS(ctx, t)
	case strings.EqualFold(harness, "uos-seeded"):
		return StartUOSSeeded(ctx, t)
	}
	return Start(ctx, t)
}

// MutatingHarness is the opening of a probe that writes to the controller: a
// disposable controller chosen by UNIFI_TEST_HARNESS, a logged-in raw session
// on it, and a context that holds the controller's boot and then work, the
// test's own budget. Size work from what the test does once the controller
// is up, and give it at least the herder's startup wait if the test starts devices; the
// boot is added here, so a slow boot never eats into it.
//
// The UNIFI_TEST_URL skip is the part worth having in one place. These probes
// create, overwrite and delete site objects to find out what the controller
// does with them, so they are only safe on a controller the run owns and
// throws away; aimed at a real site they would rewrite it. One container per
// test function by default, too — several probes write site singletons and
// clean nothing up because the container is the cleanup. With
// UNIFI_TEST_SHARED_CONTROLLER set, the container is shared instead and the
// test gets a site of its own, which contains those singletons just as well;
// see sharedEnv for what that does not cover.
//
// Probes that boot a specific harness (Start, StartUOS, StartUOSSeeded) or
// carry a second gate of their own keep their own preamble.
func MutatingHarness(t *testing.T, work time.Duration) (context.Context, *Controller, *Session) {
	t.Helper()
	if os.Getenv(sharedEnv) == "" {
		return PrivateMutatingHarness(t, work)
	}
	if os.Getenv("UNIFI_TEST_URL") != "" {
		t.Skip("mutating probe only runs against the disposable container")
	}
	// The shared boot has a context of its own, so only the work is left.
	c, s := sharedController(t)
	ctx, cancel := context.WithTimeout(context.Background(), work)
	t.Cleanup(cancel)
	site := *c
	site.Site = freshSite(ctx, t, s)
	return ctx, &site, s
}

// PrivateMutatingHarness is MutatingHarness with a controller of the test's
// own, whatever UNIFI_TEST_SHARED_CONTROLLER says. A probe that touches
// controller-wide state -- admins, the super site, site management, device
// adoption -- uses it, because a fresh site does not contain what it writes.
func PrivateMutatingHarness(t *testing.T, work time.Duration) (context.Context, *Controller, *Session) {
	t.Helper()
	if os.Getenv("UNIFI_TEST_URL") != "" {
		t.Skip("mutating probe only runs against the disposable container")
	}
	ctx, cancel := context.WithTimeout(context.Background(), HarnessBoot()+work)
	// t.Cleanup, not the caller's defer: cleanups run LIFO and this one is
	// registered before the boot's, so cancel happens after the container
	// teardown and after any delete a test registered with t.Cleanup. A
	// cancel that lands first turns those deletes into silent no-ops, and a
	// leaked object collides with the next candidate, which then reads as a
	// field verdict.
	t.Cleanup(cancel)
	c := StartForHarness(ctx, t)
	return ctx, c, c.NewSession(ctx, t)
}

const (
	// uosDefaultImage is the UniFi OS Server simulation image. Unlike the
	// standalone -sim network image it runs the full UOS stack (systemd,
	// ucore), so it is a higher-fidelity test target. It does NOT, on its
	// own, make the gateway-dependent features (BGP, firewall zones, NAT,
	// route-based IPsec) available: those need an adopted gateway device, and
	// UOS reports them unsupported exactly like the standalone controller
	// (verified 2026-07-22). Its tag names both releases: the Network app it
	// bundles, then the UniFi OS Server it runs on. It boots the floor
	// (schemas/FLOOR_VERSION), as the standalone image does, because the uos
	// lane records into the floor's artifact. TestIntegrationControllerBoots
	// fails when the image and the floor part company.
	//
	// The trailing marker is what makes the pin visible to Renovate; see
	// renovate.json for the manager that reads it. A bump that lands here
	// with a different bundled Network app turns that boot assertion red,
	// which is the point: a stale pin nobody watches fails silently, a
	// wrong one fails loudly.
	uosDefaultImage = "ghcr.io/oddparts/unifi-os-server:10.6.109-uos6.0.24-sim@sha256:aea618f67fdf27aa16be13d7b1c2b420d40ad54ead7c8e8336101aed7004cf55" // renovate: datasource=docker

	// uosNetworkPort is where UOS_NETWORK_DIRECT (default in the -sim tags)
	// proxies the bundled Network Application API, bypassing UOS SSO. Plain
	// HTTP, unlike the standalone controller's self-signed HTTPS on 8443.
	uosNetworkPort = "7443/tcp"

	// uosSeededImage is UniFi OS Server with the setup wizard already
	// completed and an owner account seeded (admin/admin) — real mode, not
	// simulation. It has NO UOS_NETWORK_DIRECT, so its Network API is reached
	// only through the console proxy on 443: SSO login at /api/auth/login, a
	// CSRF header on writes, and every Network path under /proxy/network.
	//
	// Pinned to a release rather than the floating :seeded tag it used to
	// carry. A floating tag cannot freeze, but it cannot reproduce either:
	// the verdicts this image produces are recorded as facts about a named
	// build, and two runs of the same commit have to measure the same one.
	// Renovate keeps it moving instead.
	uosSeededImage = "ghcr.io/oddparts/unifi-os-server:11.1.61-uos6.0.24-seeded@sha256:56199c44b76d9f2139602271b013cfd17fdb5cc1b7698e3632a53dc942f0fa50" // renovate: datasource=docker

	// The pinned images' own HEALTHCHECK settings. Docker counts no failed
	// probe during the start period, and calls the container unhealthy only
	// after that many consecutive failures once it ends, so an image's health
	// window is its start period plus retries x (interval + timeout). Each
	// start waits its own image's window, and UOSBoot covers the longer one.
	// They are copied from the image, not chosen:
	// TestIntegrationControllerBoots inspects the pulled image and fails when
	// a pin bump changes them.
	uosSimStartPeriod   = 10 * time.Minute
	uosSimProbeInterval = 10 * time.Second
	uosSimProbeTimeout  = 20 * time.Second
	uosSimProbeRetries  = 6
	uosSimHealthWindow  = uosSimStartPeriod + uosSimProbeRetries*(uosSimProbeInterval+uosSimProbeTimeout)

	uosSeededStartPeriod   = 30 * time.Minute
	uosSeededProbeInterval = 10 * time.Second
	uosSeededProbeTimeout  = 20 * time.Second
	uosSeededProbeRetries  = 6
	uosSeededHealthWindow  = uosSeededStartPeriod + uosSeededProbeRetries*(uosSeededProbeInterval+uosSeededProbeTimeout)

	// uosConsolePort is the console's HTTPS port, which fronts both SSO and
	// the proxied Network API on the seeded image.
	uosConsolePort = "443/tcp"

	// uosNetworkPrefix is the console's path prefix for the bundled Network
	// application.
	uosNetworkPrefix = "/proxy/network"

	// The owner account the seeded image provisions (UOS_SEED_OWNER).
	uosSeededUsername = "admin"
	uosSeededPassword = "admin"
)

func uosSeededImageFromEnv() string {
	if img := os.Getenv("UNIFI_UOS_SEEDED_IMAGE"); img != "" {
		return img
	}
	return uosSeededImage
}

func uosImageFromEnv() string {
	if img := os.Getenv("UNIFI_UOS_IMAGE"); img != "" {
		return img
	}
	return uosDefaultImage
}

// StartUOS boots a UniFi OS Server simulation container and returns a
// controller pointed at its bundled Network Application API. UOS runs
// systemd as PID 1, so it needs the exact runtime contract from
// jamesbraid/unifi-containers' unifi-os/examples/docker-compose.yml: a
// capability list (no privileged mode), the host cgroup namespace with
// /sys/fs/cgroup mounted rw, and a tmpfs set. The image's healthcheck
// reports healthy once the direct Network API answers a JSON login, so
// wait.ForHealthCheck is the readiness gate — but budget minutes: UOS is a
// heavy boot next to the standalone sim's ~30s (~42s on native arm64, but
// jamesbraid/unifi-containers' own GitHub Actions health gate budgets 900s
// on a hosted ubuntu-24.04 amd64 runner, so match that ceiling).
//
// Skip is reserved for a genuinely unreachable docker daemon;
// UNIFI_TEST_REQUIRE (set by CI) disables even that so a required gate goes
// red rather than green when docker is missing.
func StartUOS(ctx context.Context, t testing.TB) *Controller {
	t.Helper()

	maybeSkipDocker(t)

	// Resolved once and announced before the start, as the standalone path
	// does: a controller that fails to boot is when knowing which image was
	// attempted matters most.
	image := uosImageFromEnv()
	t.Logf("controller: %s", image)

	req := testcontainers.ContainerRequest{
		Image:              image,
		Env:                uosEnv,
		ExposedPorts:       []string{uosNetworkPort},
		WaitingFor:         wait.ForHealthCheck().WithStartupTimeout(uosSimHealthWindow),
		HostConfigModifier: uosHostConfig,
	}

	c := startContainer(ctx, t, req, "UOS")

	host, port := mappedHostPort(ctx, t, c, "7443/tcp")

	return &Controller{
		UOSVersion: uosImageVersion(ctx, t, c),
		BaseURL:    fmt.Sprintf("http://%s:%s", host, port),
		Username:   demoUsername,
		Password:   demoPassword,
		Site:       demoSite,
	}
}

// uosEnv tells systemd inside the console that it runs in a container.
// Docker sets no container= variable, so systemd detects no virtualisation
// and its shutdown remounts / read-only. With AppArmor unconfined that
// remount succeeds, the read-only root survives a restart, and the next boot
// fails with EROFS. Newer images set this themselves; the 5.1.42 and early
// 6.0.21 images do not.
var uosEnv = map[string]string{"container": "docker"}

// uosHostConfig applies the runtime contract systemd-as-PID-1 needs, from
// jamesbraid/unifi-containers' unifi-os compose: a capability list (no
// privileged mode), the host cgroup namespace with /sys/fs/cgroup mounted
// rw, and a tmpfs set. Dropping to this is what lets ucore/systemd come up.
//
// UniFi OS Server 6 also needs SETPCAP and an unconfined AppArmor profile.
// Measured on a 6.0.21 seeded image: with neither, or with SETPCAP alone,
// the container exits 255 two seconds into boot; with only the AppArmor
// change, dbus, logind and networkd-dispatcher fail and it never turns
// healthy. 5.1.42 boots healthy with both, so they apply to every image.
func uosHostConfig(hc *container.HostConfig) {
	hc.CapDrop = []string{"ALL"}
	hc.CapAdd = []string{
		"SYS_ADMIN", "NET_ADMIN", "NET_RAW", "NET_BIND_SERVICE",
		"DAC_OVERRIDE", "DAC_READ_SEARCH", "FOWNER", "CHOWN",
		"SETUID", "SETGID", "KILL", "SYS_CHROOT", "SYS_PTRACE",
		"SYS_RESOURCE", "AUDIT_WRITE", "MKNOD", "SETPCAP",
	}
	hc.SecurityOpt = append(hc.SecurityOpt, "apparmor=unconfined")
	hc.CgroupnsMode = "host"
	hc.Tmpfs = map[string]string{
		"/run":               "exec",
		"/run/lock":          "",
		"/tmp":               "exec",
		"/var/lib/journal":   "",
		"/var/opt/unifi/tmp": "size=64m",
	}
	hc.Binds = append(hc.Binds, "/sys/fs/cgroup:/sys/fs/cgroup:rw")
}

// StartUOSSeeded boots the seeded UniFi OS Server image — real mode with the
// setup wizard completed, as opposed to the simulation-mode images — and
// returns a controller pointed at its proxied Network API.
//
// Unlike StartUOS it owns a Docker network and an InformURL on it, which is
// what lets an emulated device adopt into a console: device containers join
// Network and inform the address InformURL carries, exactly as they do for the
// classic Start. Nothing is published to the host for the inform plane.
//
// The seeded image has no UOS_NETWORK_DIRECT, so everything goes through the
// console: SSO login, a CSRF header on writes, and Network paths under
// /proxy/network. Controller.RootURL carries the console root for the login,
// and NewSession picks the UniFi OS dialect off it.
func StartUOSSeeded(ctx context.Context, t testing.TB) *Controller {
	t.Helper()

	maybeSkipDocker(t)

	net := newDeviceNetwork(ctx, t, "UOS")

	req := testcontainers.ContainerRequest{
		Image: uosSeededImageFromEnv(),
		Env:   uosEnv,
		// Only the console is published, on an ephemeral port. The inform
		// port stays a container port reached across the network, and exactly
		// one network keeps ContainerIP unambiguous.
		ExposedPorts:       []string{uosConsolePort},
		Networks:           []string{net.Name},
		WaitingFor:         wait.ForHealthCheck().WithStartupTimeout(uosSeededHealthWindow),
		HostConfigModifier: uosHostConfig,
	}

	c := startContainer(ctx, t, req, "seeded UOS")

	host, port := mappedHostPort(ctx, t, c, uosConsolePort)
	ip, err := c.ContainerIP(ctx)
	if err != nil {
		t.Fatalf("UOS container IP: %v", err)
	}
	informURL, err := informURLFor(ip)
	if err != nil {
		t.Fatalf("seeded UOS on network %s: %v", net.Name, err)
	}

	logCoreStartup(t, c)

	root := fmt.Sprintf("https://%s:%s", host, port)
	return &Controller{
		UOSVersion: uosImageVersion(ctx, t, c),
		container:  c,
		APIKey:     readAPIKey(ctx, t, c),
		BaseURL:    root + uosNetworkPrefix,
		RootURL:    root,
		Username:   uosSeededUsername,
		Password:   uosSeededPassword,
		Site:       demoSite,
		Network:    net.Name,
		InformURL:  informURL,
	}
}

// uosAPIKeyPath is where the seeded image publishes the X-API-KEY it mints
// on first boot. The path is the image's contract; the value is random per
// volume, which is why it is read back rather than configured.
const uosAPIKeyPath = "/unifi/api-key"

// readAPIKey returns the console's minted API key, or "" when the image
// published none, in which case the session falls back to SSO login. The
// healthcheck probes the key before the container reports healthy, so a
// healthy seeded console that has the file has a working key.
//
// The uos-seeded harness gets no fallback. It is the only lane that can run
// Network 11, and X-API-KEY is how the provider and ubitofu authenticate in
// production, so a key bootstrap that broke silently would leave that path
// untested behind a green run.
func readAPIKey(ctx context.Context, t testing.TB, c testcontainers.Container) string {
	t.Helper()
	rc, err := c.CopyFileFromContainer(ctx, uosAPIKeyPath)
	if err != nil {
		if strings.EqualFold(os.Getenv("UNIFI_TEST_HARNESS"), "uos-seeded") {
			t.Fatalf("seeded console published no API key at %s: %v", uosAPIKeyPath, err)
		}
		t.Logf("no API key at %s (%v); using SSO login", uosAPIKeyPath, err)
		return ""
	}
	defer rc.Close()
	raw, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read %s: %v", uosAPIKeyPath, err)
	}
	key := strings.TrimSpace(string(raw))
	if key == "" && strings.EqualFold(os.Getenv("UNIFI_TEST_HARNESS"), "uos-seeded") {
		t.Fatalf("seeded console's %s is empty", uosAPIKeyPath)
	}
	return key
}

// uosVersionLabel is where unifi-containers images name their UniFi OS
// release.
const uosVersionLabel = "org.opencontainers.image.version"

// uosImageVersion reads the console's UniFi OS release from its image label,
// dropping the packaging revision. An image without the label yields "",
// which a measurement then records as an unknown console.
func uosImageVersion(ctx context.Context, t testing.TB, c testcontainers.Container) string {
	t.Helper()
	info, err := c.Inspect(ctx)
	if err != nil || info.Config == nil {
		t.Logf("cannot inspect the console image for its UniFi OS version: %v", err)
		return ""
	}
	v := info.Config.Labels[uosVersionLabel]
	if i := strings.IndexByte(v, '-'); i >= 0 {
		v = v[:i]
	}
	return v
}

// uosCorePreStartLog is where unifi-containers images record each attempt of
// unifi-core's pre-start: its total time, its slowest steps, and the command
// still running when systemd's start timeout killed it.
const uosCorePreStartLog = "/var/log/unifi-core-pre-start.log"

// logCoreStartup logs how unifi-core came up on a console that did come up:
// the pre-start record and how often systemd restarted the unit. A slow boot
// that passed otherwise leaves no trace, and these say whether a restart
// rescued it and which step was slow. Missing data is logged, never fatal,
// since an image older than the record has none.
func logCoreStartup(t testing.TB, c testcontainers.Container) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if rc, err := c.CopyFileFromContainer(ctx, uosCorePreStartLog); err != nil {
		t.Logf("unifi-core pre-start record: none (%v)", err)
	} else {
		raw, err := io.ReadAll(io.LimitReader(rc, 16<<10))
		rc.Close()
		if err != nil {
			t.Logf("unifi-core pre-start record: unreadable: %v", err)
		} else {
			t.Logf("unifi-core pre-start record:\n%s", strings.TrimSpace(string(raw)))
		}
	}
	code, out, err := c.Exec(ctx, []string{"systemctl", "show", "unifi-core", "-p", "NRestarts", "--value"}, tcexec.Multiplexed())
	if err != nil || code != 0 {
		t.Logf("unifi-core restarts: unknown (exit %d, %v)", code, err)
		return
	}
	raw, _ := io.ReadAll(io.LimitReader(out, 256))
	t.Logf("unifi-core restarts: %s", strings.TrimSpace(string(raw)))
}
