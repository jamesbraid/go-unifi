package unifi

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

// Network 11.0.104 answers a dpiapp POST with rc ok and the body echoed back
// but no _id, and stores nothing. The client must not report that as a
// created object.
func TestCreateWithNoIDIsAnError(t *testing.T) {
	srv, _ := maskedUpdateServer(t, nil,
		`{"meta":{"rc":"ok"},"data":[{"name":"x","enabled":true,"site_id":"s1"}]}`)
	c := maskedUpdateClient(t, srv)

	_, err := c.CreateDpiApp(context.Background(), "default", &DpiApp{Name: "x", Enabled: true})
	if !errors.Is(err, ErrCreateNotStored) {
		t.Fatalf("CreateDpiApp with no _id in the reply: err = %v, want ErrCreateNotStored", err)
	}
}

func TestCreateWithAnIDSucceeds(t *testing.T) {
	srv, seen := maskedUpdateServer(t, nil,
		`{"meta":{"rc":"ok"},"data":[{"_id":"f1","name":"x","group_type":"address-group"}]}`)
	c := maskedUpdateClient(t, srv)

	got, err := c.CreateFirewallGroup(context.Background(), "default", &FirewallGroup{Name: "x", GroupType: "address-group"})
	if err != nil || got.ID != "f1" {
		t.Fatalf("CreateFirewallGroup = %+v, %v; want ID f1", got, err)
	}
	expectOneWrite(t, *seen, http.MethodPost, "/proxy/network/api/s/default/rest/firewallgroup")
}
