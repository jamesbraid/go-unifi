package unifi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// versionServer answers the three endpoints version detection asks, in the
// shapes a UniFi OS console with an API key gives them. A path left out of
// replies answers 404.
func versionServer(t *testing.T, replies map[string]string) *ApiClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/" {
			w.WriteHeader(http.StatusOK)
			return
		}
		body, ok := replies[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	c, err := New(context.Background(), &Config{BaseURL: srv.URL, APIKey: "test-key"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c
}

// Network 11.0.104 leaves server_version out of status; sysinfo on the
// default site still carries it.
func TestVersionFromSysinfoWhenStatusHasNone(t *testing.T) {
	c := versionServer(t, map[string]string{
		"/proxy/network/status":                     `{"meta":{"rc":"ok","uuid":"u1"},"data":[]}`,
		"/proxy/network/api/s/default/stat/sysinfo": `{"meta":{"rc":"ok"},"data":[{"version":"11.0.104"}]}`,
	})
	if c.Version() != "11.0.104" || c.VersionErr() != nil {
		t.Fatalf("Version() = %q, VersionErr() = %v; want 11.0.104 and nil", c.Version(), c.VersionErr())
	}
	if c.ControllerUUID() != "u1" {
		t.Errorf("ControllerUUID() = %q, want u1", c.ControllerUUID())
	}
}

// A controller with no site called default cannot answer sysinfo there; the
// Integration API names no site.
func TestVersionFromIntegrationInfoWithoutADefaultSite(t *testing.T) {
	c := versionServer(t, map[string]string{
		"/proxy/network/status":              `{"meta":{"rc":"ok"},"data":[]}`,
		"/proxy/network/integration/v1/info": `{"applicationVersion":"11.0.104"}`,
	})
	if c.Version() != "11.0.104" || c.VersionErr() != nil {
		t.Fatalf("Version() = %q, VersionErr() = %v; want 11.0.104 and nil", c.Version(), c.VersionErr())
	}
}

// When nothing answers, the caller gets the reason from every endpoint
// rather than a bare empty string.
func TestVersionErrNamesEveryFailedEndpoint(t *testing.T) {
	c := versionServer(t, map[string]string{
		"/proxy/network/status": `{"meta":{"rc":"ok"},"data":[]}`,
	})
	if c.Version() != "" {
		t.Fatalf("Version() = %q, want empty", c.Version())
	}
	err := c.VersionErr()
	if err == nil {
		t.Fatal("VersionErr() = nil with no version found")
	}
	for _, want := range []string{"status: no server_version", "sysinfo on site default", "integration/v1/info"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("VersionErr() = %q, does not mention %q", err, want)
		}
	}
}
