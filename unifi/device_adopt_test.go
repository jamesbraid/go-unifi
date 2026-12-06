package unifi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

const fakeAdoptMAC = "aa:bb:cc:dd:ee:ff"

// fakeAdoptController answers stat/device/{mac} and cmd/devmgr from scripts.
// Each script entry is one response; the last one repeats.
type fakeAdoptController struct {
	t *testing.T

	mu      sync.Mutex
	reads   []fakeResponse
	adopts  []fakeResponse
	nReads  int
	nAdopts int
	adopted []string // the mac each adopt carried
}

type fakeResponse struct {
	status int
	body   string
}

// Device records as stat/device/{mac} returns them.
const (
	devicePendingBody   = `{"meta":{"rc":"ok"},"data":[{"_id":"d1","mac":"aa:bb:cc:dd:ee:ff","state":2,"adopted":false}]}`
	deviceAdoptingBody  = `{"meta":{"rc":"ok"},"data":[{"_id":"d1","mac":"aa:bb:cc:dd:ee:ff","state":7,"adopted":true}]}`
	deviceConnectedBody = `{"meta":{"rc":"ok"},"data":[{"_id":"d1","mac":"aa:bb:cc:dd:ee:ff","state":1,"adopted":true}]}`
	deviceAbsentBody    = `{"meta":{"rc":"ok"},"data":[]}`
	unknownDeviceBody   = `{"meta":{"rc":"error","msg":"api.err.UnknownDevice"},"data":[]}`
	adoptOKBody         = `{"meta":{"rc":"ok"},"data":[]}`
	cannotAdoptBody     = `{"meta":{"rc":"error","msg":"api.err.CannotAdopt"},"data":[]}`
	unknownAdoptBody    = `{"meta":{"rc":"error","msg":"api.err.CanNotAdoptUnknownDevice"},"data":[]}`
)

func okResponse(body string) fakeResponse { return fakeResponse{http.StatusOK, body} }

func (f *fakeAdoptController) start() *ApiClient {
	f.t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if handleNewStyleSetup(w, r) {
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		var resp fakeResponse
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/proxy/network/api/s/default/stat/device/"+fakeAdoptMAC:
			resp = f.reads[min(f.nReads, len(f.reads)-1)]
			f.nReads++
		case r.Method == http.MethodPost && r.URL.Path == "/proxy/network/api/s/default/cmd/devmgr":
			var body struct{ Cmd, MAC string }
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Cmd != "adopt" {
				f.t.Errorf("devmgr body: %+v, %v", body, err)
			}
			f.adopted = append(f.adopted, body.MAC)
			resp = f.adopts[min(f.nAdopts, len(f.adopts)-1)]
			f.nAdopts++
		default:
			f.t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(resp.status)
		_, _ = w.Write([]byte(resp.body))
	}))
	f.t.Cleanup(srv.Close)

	c, err := New(context.Background(), &Config{BaseURL: srv.URL, APIKey: "test-key"})
	if err != nil {
		f.t.Fatalf("New: %v", err)
	}
	return c
}

// fastAdoptPolling shrinks the retry and poll intervals so the tests run in
// milliseconds, restoring the defaults afterwards.
func fastAdoptPolling(t *testing.T) {
	t.Helper()
	prevAdopt, prevPoll := adoptRetryInterval, devicePollInterval
	adoptRetryInterval, devicePollInterval = time.Millisecond, time.Millisecond
	t.Cleanup(func() { adoptRetryInterval, devicePollInterval = prevAdopt, prevPoll })
}

func TestWaitForDeviceSeen(t *testing.T) {
	fastAdoptPolling(t)

	// Absent, NotFound and UnknownDevice all mean "not yet", and an
	// already adopted device is still a seen one.
	f := &fakeAdoptController{t: t, reads: []fakeResponse{
		{http.StatusBadRequest, unknownDeviceBody},
		{http.StatusNotFound, ""},
		okResponse(deviceAbsentBody),
		okResponse(deviceConnectedBody),
	}}
	c := f.start()

	d, err := c.WaitForDeviceSeen(context.Background(), "default", "AA-BB-CC-DD-EE-FF")
	if err != nil {
		t.Fatalf("WaitForDeviceSeen: %v", err)
	}
	if d.State != DeviceStateConnected || f.nReads != 4 {
		t.Errorf("got state %s after %d reads, want connected after 4", d.State, f.nReads)
	}
}

func TestWaitForDeviceSeenFailsOnAnotherError(t *testing.T) {
	fastAdoptPolling(t)

	f := &fakeAdoptController{t: t, reads: []fakeResponse{
		{http.StatusBadRequest, `{"meta":{"rc":"error","msg":"api.err.NoSiteContext"}}`},
	}}
	c := f.start()

	_, err := c.WaitForDeviceSeen(context.Background(), "default", fakeAdoptMAC)
	var waitErr *DeviceWaitError
	if !errors.As(err, &waitErr) || waitErr.Want != "seen" {
		t.Fatalf("err = %v, want a *DeviceWaitError for seen", err)
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Message != "api.err.NoSiteContext" {
		t.Errorf("err = %v, want it to wrap the controller's error", err)
	}
	if f.nReads != 1 {
		t.Errorf("reads = %d, want 1: an unexpected error ends the wait", f.nReads)
	}
}

func TestWaitForDeviceSeenTimesOut(t *testing.T) {
	fastAdoptPolling(t)

	f := &fakeAdoptController{t: t, reads: []fakeResponse{okResponse(deviceAbsentBody)}}
	c := f.start()

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := c.WaitForDeviceSeen(ctx, "default", fakeAdoptMAC)
	var waitErr *DeviceWaitError
	if !errors.As(err, &waitErr) || waitErr.Device != nil {
		t.Fatalf("err = %v, want a *DeviceWaitError with no record", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want it to wrap the context deadline", err)
	}
}

func TestWaitForDevicePending(t *testing.T) {
	fastAdoptPolling(t)

	f := &fakeAdoptController{t: t, reads: []fakeResponse{
		{http.StatusNotFound, ""},
		okResponse(devicePendingBody),
	}}
	c := f.start()

	d, err := c.WaitForDevicePending(context.Background(), "default", fakeAdoptMAC)
	if err != nil {
		t.Fatalf("WaitForDevicePending: %v", err)
	}
	if d.Adopted || d.State != DeviceStatePending {
		t.Errorf("got %+v, want a pending record", d)
	}
}

func TestWaitForDevicePendingRejectsAnAdoptedDevice(t *testing.T) {
	fastAdoptPolling(t)

	f := &fakeAdoptController{t: t, reads: []fakeResponse{okResponse(deviceConnectedBody)}}
	c := f.start()

	_, err := c.WaitForDevicePending(context.Background(), "default", fakeAdoptMAC)
	var adoptedErr *DeviceAlreadyAdoptedError
	if !errors.As(err, &adoptedErr) {
		t.Fatalf("err = %v, want a *DeviceAlreadyAdoptedError", err)
	}
	if adoptedErr.Device.State != DeviceStateConnected {
		t.Errorf("record state = %s, want the record the controller sent", adoptedErr.Device.State)
	}
}

func TestAdoptDeviceWithRetry(t *testing.T) {
	fastAdoptPolling(t)

	// Both not-ready codes are retried, whether the controller sends them
	// with an error status or with HTTP 200 and rc error.
	f := &fakeAdoptController{
		t:     t,
		reads: []fakeResponse{okResponse(devicePendingBody)},
		adopts: []fakeResponse{
			{http.StatusBadRequest, cannotAdoptBody},
			okResponse(unknownAdoptBody),
			okResponse(adoptOKBody),
		},
	}
	c := f.start()

	if err := c.AdoptDeviceWithRetry(context.Background(), "default", "AA:BB:CC:DD:EE:FF"); err != nil {
		t.Fatalf("AdoptDeviceWithRetry: %v", err)
	}
	if f.nAdopts != 3 {
		t.Errorf("adopts = %d, want 3", f.nAdopts)
	}
	for _, mac := range f.adopted {
		if mac != fakeAdoptMAC {
			t.Errorf("adopt carried %q, want the normalised %q", mac, fakeAdoptMAC)
		}
	}
}

func TestAdoptDeviceWithRetryAcceptsALandedAdopt(t *testing.T) {
	fastAdoptPolling(t)

	f := &fakeAdoptController{
		t:      t,
		reads:  []fakeResponse{okResponse(deviceAdoptingBody)},
		adopts: []fakeResponse{{http.StatusBadRequest, cannotAdoptBody}},
	}
	c := f.start()

	if err := c.AdoptDeviceWithRetry(context.Background(), "default", fakeAdoptMAC); err != nil {
		t.Fatalf("AdoptDeviceWithRetry: %v", err)
	}
	if f.nAdopts != 1 {
		t.Errorf("adopts = %d, want 1: the record already showed adopted", f.nAdopts)
	}
}

func TestAdoptDeviceWithRetryFailsOnAnotherRejection(t *testing.T) {
	fastAdoptPolling(t)

	f := &fakeAdoptController{
		t:      t,
		reads:  []fakeResponse{okResponse(devicePendingBody)},
		adopts: []fakeResponse{{http.StatusBadRequest, `{"meta":{"rc":"error","msg":"api.err.NoSecondGateway"},"data":[]}`}},
	}
	c := f.start()

	err := c.AdoptDeviceWithRetry(context.Background(), "default", fakeAdoptMAC)
	var rejected *AdoptRejectedError
	if !errors.As(err, &rejected) {
		t.Fatalf("err = %v, want an *AdoptRejectedError", err)
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Message != "api.err.NoSecondGateway" {
		t.Errorf("err = %v, want it to wrap the controller's code", err)
	}
	if rejected.Device == nil || rejected.Device.State != DeviceStatePending {
		t.Errorf("record = %+v, want the pending record", rejected.Device)
	}
	if f.nAdopts != 1 {
		t.Errorf("adopts = %d, want 1", f.nAdopts)
	}
}

func TestAdoptDeviceWithRetryTimesOut(t *testing.T) {
	fastAdoptPolling(t)

	f := &fakeAdoptController{
		t:      t,
		reads:  []fakeResponse{okResponse(devicePendingBody)},
		adopts: []fakeResponse{{http.StatusBadRequest, cannotAdoptBody}},
	}
	c := f.start()

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err := c.AdoptDeviceWithRetry(ctx, "default", fakeAdoptMAC)
	var timeout *AdoptTimeoutError
	if !errors.As(err, &timeout) {
		t.Fatalf("err = %v, want an *AdoptTimeoutError", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want it to wrap the context deadline", err)
	}
	var apiErr *APIError
	if !errors.As(timeout.Rejection, &apiErr) || apiErr.Message != "api.err.CannotAdopt" {
		t.Errorf("rejection = %v, want the last CannotAdopt", timeout.Rejection)
	}
	if timeout.Device == nil || timeout.Device.Adopted {
		t.Errorf("record = %+v, want the pending record", timeout.Device)
	}
	if f.nAdopts < 2 {
		t.Errorf("adopts = %d, want the adopt retried", f.nAdopts)
	}
}

func TestWaitForDeviceConnected(t *testing.T) {
	fastAdoptPolling(t)

	f := &fakeAdoptController{t: t, reads: []fakeResponse{
		{http.StatusBadRequest, unknownDeviceBody},
		okResponse(deviceAdoptingBody),
		okResponse(deviceConnectedBody),
	}}
	c := f.start()

	d, err := c.WaitForDeviceConnected(context.Background(), "default", fakeAdoptMAC)
	if err != nil {
		t.Fatalf("WaitForDeviceConnected: %v", err)
	}
	if d.State != DeviceStateConnected || !d.Adopted {
		t.Errorf("got %+v, want a connected, adopted record", d)
	}
}

func TestWaitForDeviceConnectedReportsTheLastRecord(t *testing.T) {
	fastAdoptPolling(t)

	f := &fakeAdoptController{t: t, reads: []fakeResponse{okResponse(deviceAdoptingBody)}}
	c := f.start()

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := c.WaitForDeviceConnected(ctx, "default", fakeAdoptMAC)
	var waitErr *DeviceWaitError
	if !errors.As(err, &waitErr) || waitErr.Want != "connected" {
		t.Fatalf("err = %v, want a *DeviceWaitError for connected", err)
	}
	if waitErr.Device == nil || waitErr.Device.State != DeviceStateAdopting {
		t.Errorf("record = %+v, want the last record, still adopting", waitErr.Device)
	}
}
