package unifi

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ubiquiti-community/go-unifi/unifi/types"
)

// Bounds for adopting a device and waiting on it. Each wait stops at its
// default or when the caller's context ends, whichever comes first, so a
// caller that budgets its own context can size it from these.
const (
	// DefaultDeviceSeenTimeout bounds the wait for a device to appear in
	// stat/device. A couple of inform cycles land the record; two minutes
	// is the ceiling for an inform that is going nowhere.
	DefaultDeviceSeenTimeout = 2 * time.Minute

	// DefaultAdoptRetryTimeout bounds how long AdoptDeviceWithRetry keeps
	// re-sending an adopt the controller is not ready for yet.
	DefaultAdoptRetryTimeout = 2 * time.Minute

	// DefaultAdoptRetryInterval is the wait between adopt attempts.
	DefaultAdoptRetryInterval = 3 * time.Second

	// DefaultDeviceConnectTimeout bounds the wait for an adopted device to
	// finish its inform handshake and report connected.
	DefaultDeviceConnectTimeout = 2 * time.Minute

	// DefaultDevicePollInterval is the wait between stat/device reads.
	DefaultDevicePollInterval = 2 * time.Second
)

// The intervals are vars so tests can shorten them; production code never
// changes them.
var (
	adoptRetryInterval = DefaultAdoptRetryInterval
	devicePollInterval = DefaultDevicePollInterval
)

// DeviceWaitError reports a wait that ended before the device reached the
// state it was waiting for. Device is the last record the controller
// returned, or nil when it never listed the device at all.
type DeviceWaitError struct {
	MAC string
	// Want names the condition that was never met: "seen", "pending" or
	// "connected".
	Want   string
	Device *Device
	// Err is why the wait stopped: the context's error, or a read the
	// controller failed outright.
	Err error
}

func (err *DeviceWaitError) Error() string {
	if err.Device == nil {
		return fmt.Sprintf("device %s never %s: the controller never listed it: %v", err.MAC, err.Want, err.Err)
	}
	return fmt.Sprintf("device %s never %s: last record has state %s, adopted=%t: %v",
		err.MAC, err.Want, err.Device.State, err.Device.Adopted, err.Err)
}

func (err *DeviceWaitError) Unwrap() error { return err.Err }

// DeviceAlreadyAdoptedError reports a device that was adopted before
// anything adopted it. For a device the caller just started, that means its
// MAC collided with one the controller already knows.
type DeviceAlreadyAdoptedError struct {
	MAC    string
	Device *Device
}

func (err *DeviceAlreadyAdoptedError) Error() string {
	return fmt.Sprintf("device %s is already adopted (state %s): its MAC collides with a device the controller already has",
		err.MAC, err.Device.State)
}

// AdoptRejectedError reports an adopt the controller refused with a code
// AdoptDeviceWithRetry does not retry. Err is the controller's *APIError.
type AdoptRejectedError struct {
	MAC    string
	Device *Device
	Err    error
}

func (err *AdoptRejectedError) Error() string {
	return fmt.Sprintf("adopt %s rejected: %v", err.MAC, err.Err)
}

func (err *AdoptRejectedError) Unwrap() error { return err.Err }

// AdoptTimeoutError reports an adopt the controller was still refusing as
// not ready when the retries ran out. Rejection is the last refusal, Device
// the last record read (nil if the controller had none), and Err why the
// retries stopped.
type AdoptTimeoutError struct {
	MAC       string
	Device    *Device
	Rejection error
	Err       error
}

func (err *AdoptTimeoutError) Error() string {
	return fmt.Sprintf("adopt %s still refused (%v) when the retries stopped: %v", err.MAC, err.Rejection, err.Err)
}

func (err *AdoptTimeoutError) Unwrap() error { return err.Err }

// WaitForDeviceSeen waits until stat/device lists mac in any state and
// returns that record. It proves the device's inform URL reaches the
// controller, and does not care whether the device is pending, adopted or
// connected.
//
// A device the controller does not list yet, or answers for with NotFound or
// api.err.UnknownDevice, is not there yet. Any other read error ends the
// wait.
func (c *ApiClient) WaitForDeviceSeen(ctx context.Context, site, mac string) (*Device, error) {
	return c.waitForDevice(ctx, site, mac, "seen", DefaultDeviceSeenTimeout, func(*Device) (bool, error) {
		return true, nil
	})
}

// WaitForDevicePending waits until stat/device lists mac as not yet adopted
// and returns that record. A device that shows up already adopted is a
// *DeviceAlreadyAdoptedError: nothing adopted it, so its MAC collided with
// one the controller already has.
//
// Missing devices are treated as in WaitForDeviceSeen.
func (c *ApiClient) WaitForDevicePending(ctx context.Context, site, mac string) (*Device, error) {
	return c.waitForDevice(ctx, site, mac, "pending", DefaultDeviceSeenTimeout, func(d *Device) (bool, error) {
		if d.Adopted {
			return false, &DeviceAlreadyAdoptedError{MAC: mac, Device: d}
		}
		return true, nil
	})
}

// WaitForDeviceConnected waits until mac is adopted and connected (state 1)
// and returns that record. A wait that runs out is a *DeviceWaitError that
// carries the last record read.
func (c *ApiClient) WaitForDeviceConnected(ctx context.Context, site, mac string) (*Device, error) {
	return c.waitForDevice(ctx, site, mac, "connected", DefaultDeviceConnectTimeout, func(d *Device) (bool, error) {
		return d.State == DeviceStateConnected && d.Adopted, nil
	})
}

// AdoptDeviceWithRetry adopts mac, retrying while the controller says it is
// not ready, and returns once the controller accepts. It does not wait for
// the device to connect; follow it with WaitForDeviceConnected.
//
// The adopt is addressed by MAC. A controller answers api.err.CannotAdopt or
// api.err.CanNotAdoptUnknownDevice while the pending record is seconds old,
// and a failed attempt can drop the record until the device's next inform
// re-creates it. A person clicks Adopt again; this does the same every
// DefaultAdoptRetryInterval for up to DefaultAdoptRetryTimeout. The device
// record decides: a refusal while the record already shows adopted=true is
// an adopt that landed, and counts as success.
//
// Any other refusal returns an *AdoptRejectedError at once. Still being
// refused when the retries stop returns an *AdoptTimeoutError.
func (c *ApiClient) AdoptDeviceWithRetry(ctx context.Context, site, mac string) error {
	ctx, cancel := context.WithTimeout(ctx, DefaultAdoptRetryTimeout)
	defer cancel()

	mac = types.NormalizeMAC(mac)
	var (
		last      *Device
		rejection error
	)
	for {
		err := c.adoptDevice(ctx, site, mac)
		if err == nil {
			return nil
		}
		var apiErr *APIError
		if !errors.As(err, &apiErr) {
			if rejection != nil && ctx.Err() != nil {
				return &AdoptTimeoutError{MAC: mac, Device: last, Rejection: rejection, Err: ctx.Err()}
			}
			return fmt.Errorf("adopt %s: %w", mac, err)
		}
		// A failed read leaves the previous record in place: without a
		// fresh one a slow adopt cannot be told from a landed one, so the
		// retry carries on.
		if d, rerr := c.deviceRecord(ctx, site, mac); rerr == nil && d != nil {
			last = d
		}
		if !adoptNotReady(apiErr) {
			return &AdoptRejectedError{MAC: mac, Device: last, Err: err}
		}
		if last != nil && last.Adopted {
			return nil
		}
		rejection = err
		select {
		case <-ctx.Done():
			return &AdoptTimeoutError{MAC: mac, Device: last, Rejection: rejection, Err: ctx.Err()}
		case <-time.After(adoptRetryInterval):
		}
	}
}

// adoptDevice sends one adopt and reports a refusal as an *APIError whether
// the controller sent it with an error status or with HTTP 200 and rc error.
func (c *ApiClient) adoptDevice(ctx context.Context, site, mac string) error {
	reqBody := struct {
		Cmd string `json:"cmd"`
		MAC string `json:"mac"`
	}{
		Cmd: "adopt",
		MAC: mac,
	}
	var respBody struct {
		Meta meta `json:"meta"`
	}
	if err := c.siteCommand(ctx, site, "devmgr", reqBody, &respBody); err != nil {
		return err
	}
	if respBody.Meta.RC == "" {
		return nil
	}
	return respBody.Meta.error()
}

// adoptNotReady reports the refusals a controller gives an adopt that came
// too soon after the device's first inform.
func adoptNotReady(err *APIError) bool {
	switch err.Message {
	case "api.err.CannotAdopt", "api.err.CanNotAdoptUnknownDevice":
		return true
	}
	return false
}

// waitForDevice polls mac's record until done accepts it, done fails, or the
// wait runs out.
func (c *ApiClient) waitForDevice(
	ctx context.Context,
	site, mac, want string,
	timeout time.Duration,
	done func(*Device) (bool, error),
) (*Device, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	mac = types.NormalizeMAC(mac)
	var last *Device
	for {
		d, err := c.deviceRecord(ctx, site, mac)
		if err != nil {
			if ctx.Err() != nil {
				return nil, &DeviceWaitError{MAC: mac, Want: want, Device: last, Err: ctx.Err()}
			}
			return nil, &DeviceWaitError{MAC: mac, Want: want, Device: last, Err: err}
		}
		if d != nil {
			last = d
			ok, err := done(d)
			if err != nil {
				return nil, err
			}
			if ok {
				return d, nil
			}
		}
		select {
		case <-ctx.Done():
			return nil, &DeviceWaitError{MAC: mac, Want: want, Device: last, Err: ctx.Err()}
		case <-time.After(devicePollInterval):
		}
	}
}

// deviceRecord reads mac's stat/device record. It returns nil and no error
// for a device the controller does not know yet: a pending record can be
// dropped and re-created by the next inform, and the controller answers for
// a missing device with an empty list, NotFound or api.err.UnknownDevice.
func (c *ApiClient) deviceRecord(ctx context.Context, site, mac string) (*Device, error) {
	d, err := c.getDevice(ctx, site, mac)
	if err == nil {
		return d, nil
	}
	var notFound *NotFoundError
	if errors.As(err, &notFound) {
		return nil, nil
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) && strings.Contains(apiErr.Message, "api.err.UnknownDevice") {
		return nil, nil
	}
	return nil, err
}
