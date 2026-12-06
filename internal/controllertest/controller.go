package controllertest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	// defaultImage is the published multi-arch simulation image of the
	// floor release (built by github.com/jamesbraid/unifi-containers),
	// pinned by digest so two runs of one commit boot the same build: the
	// tag is rebuilt in place when unifi-containers fixes the image. Bump
	// it when schemas/FLOOR_VERSION bumps.
	defaultImage = "ghcr.io/jamesbraid/unifi-network:10.6.109-sim@sha256:d80a24228de03f9d301dfbb845ebec9d641cff7b9a52645b2c6abd4540cd50a6" // renovate: datasource=docker
	// Simulation mode seeds this account.
	demoUsername = "admin"
	demoPassword = "admin"
	demoSite     = "default"

	// informPort is the controller's device inform port. It is a container
	// port only: nothing publishes it to the host, because devices reach it
	// across the controller's own Docker network.
	informPort = 8080
)

type Controller struct {
	BaseURL  string
	Username string
	Password string
	Site     string
	// Network is the user-defined Docker network this controller sits on,
	// and the one device containers must join to reach InformURL. Only the
	// classic Start sets it; it is empty for UNIFI_TEST_URL targets and for
	// UOS harness controllers, which own neither a network nor an inform
	// plane the suite may point devices at.
	Network string
	// InformURL is the controller's device inform endpoint as seen from
	// Network — http://<container IPv4>:8080/inform. It is deliberately not
	// host-reachable: a device is a container beside the controller, not a
	// process on the test host, so the address that matters is the one on
	// the shared network. Empty whenever Network is (see above).
	InformURL string
	// RootURL is the UniFi OS console root, where SSO login lives, when this
	// controller is a UniFi OS target whose Network API sits behind the
	// console's /proxy/network prefix. Empty for a classic controller, which
	// authenticates on the same base as its API.
	RootURL string
	// APIKey is the X-API-KEY a seeded UniFi OS console minted at first boot,
	// read from /unifi/api-key. It authenticates the production UniFi OS
	// dialect (/proxy/network plus the header) with no login. Empty for a
	// classic controller and for an image that minted no key.
	APIKey string

	// UOSVersion is the UniFi OS release of a console harness, read from the
	// image's org.opencontainers.image.version label without its packaging
	// revision ("5.1.42" from "5.1.42-3"). The console can change behaviour
	// independently of the Network app it bundles, so a measurement made
	// inside one names both. Empty for a classic controller.
	UOSVersion string

	// container is the controller's own container when the harness booted
	// one, for tests of the container's lifecycle. Nil for UNIFI_TEST_URL.
	container testcontainers.Container
}

// informURLFor builds the device inform endpoint for a controller reachable
// at ip. The form is exactly http://<canonical-IPv4-literal>:8080/inform,
// and the narrowness is the contract rather than fussiness: device
// containers resolve no names, and the controller rejects an inform_ip that
// is not an IP literal post-adopt ("invalid inform_ip localhost", HTTP 400).
// A hostname, a loopback address or an IPv6 literal all produce a fleet that
// starts cleanly and never adopts, so they fail here instead — while the
// problem is still one line of fixture configuration.
func informURLFor(ip string) (string, error) {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return "", fmt.Errorf("inform host %q is not an IP literal: %w", ip, err)
	}
	if !addr.Is4() {
		return "", fmt.Errorf("inform host %q is not IPv4", ip)
	}
	// A canonical literal round-trips. Anything else — a leading-zero octet,
	// an IPv4-mapped IPv6 spelling — would reach the controller as a
	// different string than the one it compares against.
	if addr.String() != ip {
		return "", fmt.Errorf("inform host %q is not canonical IPv4 text", ip)
	}
	if addr.IsLoopback() || addr.IsUnspecified() {
		return "", fmt.Errorf("inform host %q is not reachable from a device container", ip)
	}
	return fmt.Sprintf("http://%s:%d/inform", ip, informPort), nil
}

func imageFromEnv() string {
	if img := os.Getenv("UNIFI_TEST_IMAGE"); img != "" {
		return img
	}
	return defaultImage
}

// maybeSkipDocker skips the test when the docker daemon is genuinely
// unreachable; any failure past this probe (bad image, crashing boot) fails
// the test rather than skipping green. UNIFI_TEST_REQUIRE (set by CI)
// disables even that skip: a required gate run without docker must go red,
// never green.
func maybeSkipDocker(t testing.TB) {
	t.Helper()
	if os.Getenv("UNIFI_TEST_REQUIRE") != "" {
		return
	}
	switch tt := t.(type) {
	case *testing.T:
		testcontainers.SkipIfProviderIsNotHealthy(tt)
	case detached:
		testcontainers.SkipIfProviderIsNotHealthy(tt.T)
	}
}

// newDeviceNetwork creates the controller's own user-defined Docker network
// and registers its removal. It must be created before the controller so
// t.Cleanup tears them down in the right order: cleanups run LIFO, so the
// container is removed first and the network is free to go afterwards.
func newDeviceNetwork(ctx context.Context, t testing.TB, what string) *testcontainers.DockerNetwork {
	t.Helper()
	net, err := retryDocker(ctx, t, what+" network", func() (*testcontainers.DockerNetwork, error) {
		return network.New(ctx)
	})
	if err != nil {
		t.Fatalf("create %s network: %v", what, err)
	}
	t.Cleanup(func() {
		if os.Getenv("UNIFI_TEST_KEEP") != "" {
			t.Logf("UNIFI_TEST_KEEP set; leaving network %s in place", net.Name)
			return
		}
		// A network that will not go away means something is still attached
		// to it, which the next run inherits as an ever-growing pile of
		// networks. Discarding the error would hide exactly that.
		if err := net.Remove(context.Background()); err != nil {
			t.Errorf("remove %s network %s: %v", what, net.Name, err)
		}
	})
	return net
}

// startContainer creates req, retrying a failed create, registers the
// UNIFI_TEST_KEEP-aware teardown and only then starts it. The teardown comes
// before the start, and on purpose: a container that fails its health wait
// still exists (which is why dumpLogs below can read its log). Registering
// after the start would mean t.Fatalf skipped it, stranding the container —
// and with it any network it joined, whose removal then fails on the
// still-attached endpoint.
func startContainer(ctx context.Context, t testing.TB, req testcontainers.ContainerRequest, what string) testcontainers.Container {
	t.Helper()
	c, err := retryDocker(ctx, t, what+" container", func() (testcontainers.Container, error) {
		c, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{ContainerRequest: req})
		if err != nil && c != nil {
			// Docker made the container, but its setup failed (most often
			// the reaper). Remove it before trying again.
			rm, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			if terr := c.Terminate(rm); terr != nil {
				t.Logf("remove the half-created %s container: %v", what, terr)
			}
			c = nil
		}
		return c, err
	})
	if err != nil {
		t.Fatalf("create %s container: %v", what, err)
	}
	t.Cleanup(func() {
		if os.Getenv("UNIFI_TEST_KEEP") != "" {
			t.Logf("UNIFI_TEST_KEEP set; leaving %s running at %s", what, c.GetContainerID())
			return
		}
		if err := c.Terminate(context.Background()); err != nil {
			t.Errorf("terminate %s container: %v", what, err)
		}
	})
	// Starting runs the health wait. A failure here is a boot failure, which
	// a retry would only repeat, so it fails the test.
	if err := c.Start(ctx); err != nil {
		// The wait error alone ("container is not healthy", or a deadline)
		// says nothing about why; the container's own output and Docker's
		// health record do. The start's context is often what ran out, so
		// the post-mortem gets one of its own.
		diag, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		dumpLogs(diag, t, c)
		dumpHealth(diag, t, c)
		t.Fatalf("start %s container: %v", what, err)
	}
	return c
}

// dockerBackoff is how long retryDocker waits before each retry. Docker
// creates fail while the host is overloaded, most often in testcontainers'
// own reaper, whose startup wait gives up after its own deadline: measured
// 2026-12-06, when three legs starting together lost a test each to it.
var dockerBackoff = []time.Duration{5 * time.Second, 15 * time.Second, 30 * time.Second}

// retryDocker runs create until it succeeds, the backoff is spent, or ctx
// ends. Each retry is logged, so a slow host shows in the transcript rather
// than only in the run time.
func retryDocker[T any](ctx context.Context, t testing.TB, what string, create func() (T, error)) (T, error) {
	t.Helper()
	for attempt := 0; ; attempt++ {
		v, err := create()
		if err == nil || attempt == len(dockerBackoff) {
			return v, err
		}
		wait := dockerBackoff[attempt]
		t.Logf("create %s failed (attempt %d of %d), retrying in %v: %v", what, attempt+1, len(dockerBackoff)+1, wait, err)
		select {
		case <-ctx.Done():
			return v, err
		case <-time.After(wait):
		}
	}
}

// mappedHostPort returns the host-side coordinates of one exposed container
// port, for building the base URL the test host drives the controller over.
func mappedHostPort(ctx context.Context, t testing.TB, c testcontainers.Container, port string) (host, mapped string) {
	t.Helper()
	host, err := c.Host(ctx)
	if err != nil {
		t.Fatalf("container host: %v", err)
	}
	p, err := c.MappedPort(ctx, port)
	if err != nil {
		t.Fatalf("mapped port: %v", err)
	}
	return host, p.Port()
}

// Start boots a disposable simulation-mode controller on a user-defined
// Docker network of its own and returns its coordinates. It skips the test
// when docker is unavailable, honours UNIFI_TEST_URL to target an existing
// controller instead, and cleans the container and the network up via
// t.Cleanup. The image must be a simulation-mode controller image
// (admin/admin seeded, no setup wizard, healthcheck that signals API
// readiness) — the published `-sim` tags, or anything honoring the same
// contract.
//
// The network is the fixture's half of the device contract: device
// containers join it and inform the controller at its address on it, so
// nothing about the inform plane touches the host. That is why 8080 is no
// longer published and SYSTEM_IP is no longer set — the controller
// auto-detects its own address on its single interface, which is exactly
// the address InformURL carries, so the inform target it advertises
// post-adopt keeps working. Both host-global constraints the old fixed
// 127.0.0.1:8080 binding imposed are gone with it: controllers no longer
// collide on a host port, and no local-docker-daemon assumption remains.
func Start(ctx context.Context, t testing.TB) *Controller {
	t.Helper()

	if target := os.Getenv("UNIFI_TEST_URL"); target != "" {
		c := &Controller{BaseURL: strings.TrimRight(target, "/"), Username: demoUsername, Password: demoPassword, Site: demoSite}
		// A URL target may still be booting (CI service containers start
		// alongside the test step with nothing gating on their health), and
		// there is no image healthcheck to lean on here, so readiness is a
		// bounded login poll.
		waitReady(ctx, t, c)
		// Name the target. A probe verdict is a claim about one controller
		// generation, and this path is the one where nothing in the tree says
		// which: the controller was started by somebody else, so its version
		// is not ours to know. A transcript that does not record the endpoint
		// reads as though the default image produced the result.
		t.Logf("controller: UNIFI_TEST_URL=%s (already running; generation not known from here)", c.BaseURL)
		return c
	}

	maybeSkipDocker(t)

	net := newDeviceNetwork(ctx, t, "controller")

	// Resolved once and used for both the announcement and the request. A
	// second imageFromEnv() call here would be a second copy of the
	// resolution, and a log line able to name an image the run did not use is
	// the failure this line exists to prevent.
	image := imageFromEnv()

	// Announced before the start, not after: a controller that fails to boot
	// is when knowing which image was attempted matters most, and the start
	// below fails the test outright.
	t.Logf("controller: %s", image)

	req := testcontainers.ContainerRequest{
		Image: image,
		// Only the API is published, and only on an ephemeral port: the
		// test host drives the controller over BaseURL, while 8080 (inform)
		// is reached across the network below and needs no host binding at
		// all. Exactly one network keeps ContainerIP unambiguous.
		ExposedPorts: []string{"8443/tcp"},
		Networks:     []string{net.Name},
		Env: map[string]string{
			// Routes the controller's own log to the container log, which
			// is the only evidence dumpLogs can surface on a failed boot.
			"UNIFI_STDOUT": "true",
			"TZ":           "Etc/UTC",
			// Simulation mode is what seeds admin/admin and skips the setup
			// wizard, but it also fabricates a demo fleet in the controller's
			// own database. Those devices never inform -- they are documents,
			// not devices -- and the suite now gets real ones from the herder,
			// so the fabricated fleet is only a hazard: its gateway would take
			// the site's single gateway slot before any test could adopt one,
			// and its MACs are noise every stat/device lookup has to exclude.
			// Zero is honoured (measured: stat/device is empty and the image
			// still boots healthy, which is itself a real JSON login).
			"DEMO_NUM_UAP": "0",
			"DEMO_NUM_UGW": "0",
			"DEMO_NUM_USW": "0",
		},
		// The -sim images' healthcheck reports healthy only once the API
		// answers a real JSON login (the controller serves an HTML
		// placeholder with HTTP 200 on every path early in boot, so port
		// or status probes lie); waiting on it IS the readiness gate.
		WaitingFor: wait.ForHealthCheck().WithStartupTimeout(standaloneStartup),
	}

	container := startContainer(ctx, t, req, "controller")

	host, port := mappedHostPort(ctx, t, container, "8443/tcp")

	// ContainerIP reports an address only while the container sits on
	// exactly one network, which is the shape the request asks for — so an
	// empty answer here means the topology drifted, not that the address is
	// unknown, and informURLFor turns it into a named failure.
	ip, err := container.ContainerIP(ctx)
	if err != nil {
		t.Fatalf("controller container IP: %v", err)
	}
	informURL, err := informURLFor(ip)
	if err != nil {
		t.Fatalf("controller on network %s: %v", net.Name, err)
	}

	return &Controller{
		BaseURL:   fmt.Sprintf("https://%s:%s", host, port),
		Username:  demoUsername,
		Password:  demoPassword,
		Site:      demoSite,
		Network:   net.Name,
		InformURL: informURL,
	}
}

// readyPollInterval is a variable so unit tests can poll fast.
var readyPollInterval = 3 * time.Second

// waitReady login-polls an existing controller until it answers a real
// JSON login. Connection errors and non-JSON bodies (the boot placeholder
// answers HTTP 200 HTML on every path) mean "still booting" and retry;
// anything else — an HTTP error status or a JSON rc != "ok" — is a real
// rejection and fails immediately.
func waitReady(ctx context.Context, t testing.TB, c *Controller) {
	t.Helper()

	deadline := time.Now().Add(2 * time.Minute)
	s := NewSession(c.BaseURL)
	for {
		err := s.Login(ctx, c.Username, c.Password)
		if err == nil {
			return
		}
		var uerr *url.Error
		if !errors.Is(err, ErrNotJSON) && !errors.As(err, &uerr) {
			t.Fatalf("login to %s: %v", c.BaseURL, err)
		}
		if time.Now().After(deadline) {
			t.Fatalf("controller at %s never became ready: %v", c.BaseURL, err)
		}
		select {
		case <-ctx.Done():
			t.Fatalf("controller at %s never became ready: %v", c.BaseURL, ctx.Err())
		case <-time.After(readyPollInterval):
		}
	}
}

// dumpHealth logs Docker's own verdict on a container that failed to start:
// its state, the health status and failing streak, and the probe results
// Docker keeps (the last five). It tells a probe that kept failing apart
// from one that never got an answer, and both from a wait that gave up
// before Docker decided anything.
func dumpHealth(ctx context.Context, t testing.TB, c testcontainers.Container) {
	t.Helper()
	if c == nil {
		return
	}
	st, err := c.State(ctx)
	if err != nil {
		t.Logf("container state: %v", err)
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "container state: %s, exit code %d, OOM-killed %t, started %s",
		st.Status, st.ExitCode, st.OOMKilled, st.StartedAt)
	if st.Health == nil {
		b.WriteString("\nno health check")
	} else {
		fmt.Fprintf(&b, "\nhealth: %s, failing streak %d", st.Health.Status, st.Health.FailingStreak)
		for _, r := range st.Health.Log {
			const most = 2 << 10
			out := strings.TrimSpace(r.Output)
			if len(out) > most {
				out = out[len(out)-most:]
			}
			fmt.Fprintf(&b, "\nprobe %s (%s): exit %d: %s",
				r.Start.UTC().Format(time.RFC3339), r.End.Sub(r.Start).Round(time.Millisecond), r.ExitCode, out)
		}
	}
	t.Log(b.String())
}

// dumpLogs surfaces the tail of the controller's own output on startup
// failure.
func dumpLogs(ctx context.Context, t testing.TB, container testcontainers.Container) {
	t.Helper()

	if container == nil {
		return
	}
	rc, err := container.Logs(ctx)
	if err != nil {
		return
	}
	defer rc.Close()

	raw, err := io.ReadAll(rc)
	if err != nil || len(raw) == 0 {
		return
	}
	const tail = 16 << 10
	if len(raw) > tail {
		raw = raw[len(raw)-tail:]
	}
	t.Logf("controller log tail:\n%s", raw)
}

// NewSession returns an authenticated raw session against the controller,
// using whichever dialect the target speaks: the console's API key when
// APIKey is set, UniFi OS SSO when only RootURL is, the classic /api/login
// otherwise.
//
// Call it once per controller and share the session. UniFi OS rate-limits
// logins hard (see LoginUOS), so a per-request login locks the suite out.
func (c *Controller) NewSession(ctx context.Context, t testing.TB) *Session {
	t.Helper()
	if c.APIKey != "" {
		s := NewSession(c.BaseURL)
		s.rootURL = c.RootURL
		s.apiKey = c.APIKey
		return s
	}
	if c.RootURL != "" {
		s := NewSession(c.BaseURL)
		s.rootURL = c.RootURL
		if err := s.LoginUOS(ctx, c.Username, c.Password); err != nil {
			t.Fatalf("UniFi OS login to %s: %v", c.RootURL, err)
		}
		return s
	}
	s := NewSession(c.BaseURL)
	if err := s.Login(ctx, c.Username, c.Password); err != nil {
		t.Fatalf("login to %s: %v", c.BaseURL, err)
	}
	return s
}
