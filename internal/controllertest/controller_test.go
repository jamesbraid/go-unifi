package controllertest

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/testcontainers/testcontainers-go"
)

// TestInformURLForAcceptsANetworkAddress pins the shape device containers
// need: an http URL whose host is a canonical IPv4 literal and whose path is
// exactly /inform.
func TestInformURLForAcceptsANetworkAddress(t *testing.T) {
	got, err := informURLFor("172.28.0.2")
	if err != nil {
		t.Fatalf("informURLFor: %v", err)
	}
	if want := "http://172.28.0.2:8080/inform"; got != want {
		t.Errorf("informURLFor = %q, want %q", got, want)
	}
}

// TestInformURLForRejectsUnreachableHosts pins the rejections that would
// otherwise produce a fleet that starts cleanly and never adopts. A hostname
// is rejected by the controller itself post-adopt ("invalid inform_ip
// localhost", HTTP 400); a loopback or unspecified address means nothing
// inside a device container; an IPv6 literal is outside the contract.
func TestInformURLForRejectsUnreachableHosts(t *testing.T) {
	for _, host := range []string{"", "localhost", "127.0.0.1", "0.0.0.0", "::1", "fd00::2", "172.028.0.2"} {
		if got, err := informURLFor(host); err == nil {
			t.Errorf("informURLFor(%q) = %q, want an error", host, got)
		}
	}
}

func TestControllerImageFromEnv(t *testing.T) {
	t.Setenv("UNIFI_TEST_IMAGE", "example.invalid/unifi:v99")

	if got := imageFromEnv(); got != "example.invalid/unifi:v99" {
		t.Errorf("image = %q", got)
	}
}

func TestControllerImageDefault(t *testing.T) {
	t.Setenv("UNIFI_TEST_IMAGE", "")

	if got := imageFromEnv(); got != defaultImage {
		t.Errorf("image = %q, want %q", got, defaultImage)
	}
}

// TestWaitReadyRetriesThroughBootPlaceholder pins the URL-mode readiness
// rule: an HTTP 200 with a non-JSON body (the controller's boot placeholder
// page) means "still booting", not "ready" — the poll must retry through it
// and succeed once real JSON appears.
func TestWaitReadyRetriesThroughBootPlaceholder(t *testing.T) {
	restore := readyPollInterval
	readyPollInterval = 10 * time.Millisecond
	t.Cleanup(func() { readyPollInterval = restore })

	var calls atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/api/login", func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) <= 2 {
			w.Write([]byte("<html>Server status</html>"))
			return
		}
		w.Write([]byte(`{"meta":{"rc":"ok"}}`))
	})
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()

	c := &Controller{BaseURL: srv.URL, Username: "admin", Password: "admin"}
	waitReady(context.Background(), t, c)

	if got := calls.Load(); got < 3 {
		t.Fatalf("login called %d times, want at least 3", got)
	}
}

// stateOnly is a container that answers State and nothing else.
type stateOnly struct {
	testcontainers.Container
	st *container.State
}

func (c stateOnly) State(context.Context) (*container.State, error) { return c.st, nil }

// logRecorder keeps what a helper logs so a test can read it back.
type logRecorder struct {
	testing.TB
	lines []string
}

func (r *logRecorder) Helper()                 {}
func (r *logRecorder) Log(args ...any)         { r.lines = append(r.lines, fmt.Sprint(args...)) }
func (r *logRecorder) Logf(f string, a ...any) { r.lines = append(r.lines, fmt.Sprintf(f, a...)) }

// TestDumpHealthShowsDockersVerdict pins what a failed start leaves in the
// log: Docker's health status, the failing streak and every probe result it
// kept, so a probe that kept failing reads differently from a wait that gave
// up first.
func TestDumpHealthShowsDockersVerdict(t *testing.T) {
	start := time.Date(2026, 12, 5, 7, 38, 30, 0, time.UTC)
	long := strings.Repeat("x", 5000) + "tail-of-a-long-probe"
	c := stateOnly{st: &container.State{
		Status: "running",
		Health: &container.Health{
			Status:        container.Starting,
			FailingStreak: 2,
			Log: []*container.HealthcheckResult{
				{Start: start, End: start.Add(1500 * time.Millisecond), ExitCode: 1, Output: "unifi-core not ready\n"},
				{Start: start.Add(30 * time.Second), End: start.Add(31 * time.Second), ExitCode: 1, Output: long},
			},
		},
	}}
	r := &logRecorder{TB: t}
	dumpHealth(context.Background(), r, c)
	got := strings.Join(r.lines, "\n")
	for _, want := range []string{
		"container state: running",
		"health: starting, failing streak 2",
		"probe 2026-12-05T07:38:30Z (1.5s): exit 1: unifi-core not ready",
		"tail-of-a-long-probe",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("health dump lacks %q:\n%s", want, got)
		}
	}
	if len(got) > 4<<10 {
		t.Errorf("a 5000-byte probe output was logged whole (%d bytes)", len(got))
	}

	r = &logRecorder{TB: t}
	dumpHealth(context.Background(), r, stateOnly{st: &container.State{Status: "exited", ExitCode: 255}})
	if got := strings.Join(r.lines, "\n"); !strings.Contains(got, "exit code 255") || !strings.Contains(got, "no health check") {
		t.Errorf("an image without a health check dumped:\n%s", got)
	}
}
