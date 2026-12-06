package unifi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const migratedZonesBody = `[{"_id":"z1","name":"Internal","zone_key":"internal"},{"_id":"z2","name":"External","zone_key":"external"}]`

// fakeZoneMigration serves the migrate route and the zone collection under
// prefix, which is "/proxy/network" for UniFi OS and "" for a standalone
// controller.
type fakeZoneMigration struct {
	t      *testing.T
	prefix string

	migrateStatus int
	// zones is answered to each zone read in turn; the last one repeats.
	zones []string

	mu          sync.Mutex
	migrateBody string
	migrates    int
	zoneReads   int
}

// serve handles the migration's two routes and reports whether it did.
func (f *fakeZoneMigration) serve(w http.ResponseWriter, r *http.Request) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case r.Method == http.MethodPost && r.URL.Path == f.prefix+"/v2/api/site/default/firewall/migrate":
		body, _ := io.ReadAll(r.Body)
		f.migrateBody = string(body)
		f.migrates++
		w.WriteHeader(f.migrateStatus)
		return true
	case r.Method == http.MethodGet && r.URL.Path == f.prefix+"/v2/api/site/default/firewall/zone":
		body := f.zones[min(f.zoneReads, len(f.zones)-1)]
		f.zoneReads++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
		return true
	}
	return false
}

// fastZoneMigrationChecks shrinks the wait between zone reads, restoring the
// default afterwards.
func fastZoneMigrationChecks(t *testing.T) {
	t.Helper()
	prev := zoneMigrationCheckInterval
	zoneMigrationCheckInterval = time.Millisecond
	t.Cleanup(func() { zoneMigrationCheckInterval = prev })
}

// newZoneMigrationClient runs f behind a UniFi OS console authenticated by
// API key.
func newZoneMigrationClient(t *testing.T, f *fakeZoneMigration) *ApiClient {
	t.Helper()
	f.t, f.prefix = t, "/proxy/network"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if handleNewStyleSetup(w, r) || f.serve(w, r) {
			return
		}
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)

	c, err := New(context.Background(), &Config{BaseURL: srv.URL, APIKey: "test-key"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c
}

func TestMigrateZoneBasedFirewall(t *testing.T) {
	fastZoneMigrationChecks(t)
	f := &fakeZoneMigration{migrateStatus: http.StatusNoContent, zones: []string{migratedZonesBody}}
	c := newZoneMigrationClient(t, f)

	zones, err := c.MigrateZoneBasedFirewall(context.Background(), "default")
	if err != nil {
		t.Fatalf("MigrateZoneBasedFirewall: %v", err)
	}
	if len(zones) != 2 || zones[0].ZoneKey != "internal" {
		t.Errorf("zones = %+v, want the two the controller listed", zones)
	}
	// The controller has been measured accepting a JSON null, not an empty
	// body.
	if f.migrates != 1 || f.migrateBody != "null" {
		t.Errorf("migrate sent %d time(s) with body %q, want once with null", f.migrates, f.migrateBody)
	}
}

// TestMigrateZoneBasedFirewallStandalone runs the migration on a standalone
// controller with a username and password. It must use the client's own
// session and path style: no console paths, and no second login.
func TestMigrateZoneBasedFirewallStandalone(t *testing.T) {
	fastZoneMigrationChecks(t)
	f := &fakeZoneMigration{t: t, migrateStatus: http.StatusOK, zones: []string{migratedZonesBody}}
	var logins int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/":
			http.Redirect(w, r, "/manage", http.StatusFound)
			return
		case r.Method == http.MethodPost && r.URL.Path == "/api/login":
			logins++
			http.SetCookie(w, &http.Cookie{Name: "unifises", Value: "session", Path: "/"})
			_, _ = w.Write([]byte(`{"meta":{"rc":"ok"},"data":[]}`))
			return
		case r.URL.Path == "/status":
			_, _ = w.Write([]byte(`{"meta":{"rc":"ok","server_version":"10.6.109"}}`))
			return
		case strings.HasPrefix(r.URL.Path, "/proxy/network/") || r.URL.Path == "/api/auth/login":
			t.Errorf("standalone controller got a console request %s %s", r.Method, r.URL.Path)
		}
		if _, err := r.Cookie("unifises"); err != nil {
			t.Errorf("%s %s carried no session cookie", r.Method, r.URL.Path)
		}
		if f.serve(w, r) {
			return
		}
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)

	c, err := New(context.Background(), &Config{BaseURL: srv.URL, Username: "admin", Password: "secret"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := c.MigrateZoneBasedFirewall(context.Background(), "default"); err != nil {
		t.Fatalf("MigrateZoneBasedFirewall: %v", err)
	}
	if f.migrates != 1 {
		t.Errorf("migrates = %d, want 1", f.migrates)
	}
	if logins != 1 {
		t.Errorf("logins = %d, want only the client's own", logins)
	}
}

// TestMigrateZoneBasedFirewallAlreadyZoneBased covers Network 11, which
// creates every site zone-based and answers the migrate route with 404.
func TestMigrateZoneBasedFirewallAlreadyZoneBased(t *testing.T) {
	fastZoneMigrationChecks(t)
	f := &fakeZoneMigration{migrateStatus: http.StatusNotFound, zones: []string{migratedZonesBody}}
	c := newZoneMigrationClient(t, f)

	zones, err := c.MigrateZoneBasedFirewall(context.Background(), "default")
	if err != nil {
		t.Fatalf("MigrateZoneBasedFirewall: %v", err)
	}
	if len(zones) != 2 {
		t.Errorf("zones = %+v, want the two the controller listed", zones)
	}
}

func TestMigrateZoneBasedFirewallWaitsForZones(t *testing.T) {
	fastZoneMigrationChecks(t)
	f := &fakeZoneMigration{migrateStatus: http.StatusNoContent, zones: []string{`[]`, `[]`, migratedZonesBody}}
	c := newZoneMigrationClient(t, f)

	if _, err := c.MigrateZoneBasedFirewall(context.Background(), "default"); err != nil {
		t.Fatalf("MigrateZoneBasedFirewall: %v", err)
	}
	if f.zoneReads != 3 {
		t.Errorf("zone reads = %d, want 3", f.zoneReads)
	}
}

// TestMigrateZoneBasedFirewallNoOp covers the migration a non-MongoDB
// controller wires: 204, and nothing created.
func TestMigrateZoneBasedFirewallNoOp(t *testing.T) {
	fastZoneMigrationChecks(t)
	f := &fakeZoneMigration{migrateStatus: http.StatusNoContent, zones: []string{`[]`}}
	c := newZoneMigrationClient(t, f)

	_, err := c.MigrateZoneBasedFirewall(context.Background(), "default")
	if !errors.Is(err, ErrNoFirewallZones) {
		t.Fatalf("err = %v, want ErrNoFirewallZones", err)
	}
	if f.zoneReads != zoneMigrationChecks {
		t.Errorf("zone reads = %d, want %d", f.zoneReads, zoneMigrationChecks)
	}
}

func TestMigrateZoneBasedFirewallRejected(t *testing.T) {
	fastZoneMigrationChecks(t)
	f := &fakeZoneMigration{migrateStatus: http.StatusForbidden, zones: []string{migratedZonesBody}}
	c := newZoneMigrationClient(t, f)

	if _, err := c.MigrateZoneBasedFirewall(context.Background(), "default"); err == nil {
		t.Fatal("MigrateZoneBasedFirewall succeeded after the controller refused the migration")
	}
	if f.zoneReads != 0 {
		t.Errorf("zone reads = %d, want none after a refused migration", f.zoneReads)
	}
}
