package controllertest

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRetryDocker(t *testing.T) {
	saved := dockerBackoff
	dockerBackoff = []time.Duration{time.Millisecond, time.Millisecond}
	t.Cleanup(func() { dockerBackoff = saved })
	reaper := errors.New("reaper: context deadline exceeded")

	calls := 0
	v, err := retryDocker(context.Background(), t, "flaky", func() (int, error) {
		calls++
		if calls < 3 {
			return 0, reaper
		}
		return 7, nil
	})
	if err != nil || v != 7 || calls != 3 {
		t.Errorf("a create that recovers: got %d, %v after %d calls; want 7 after 3", v, err, calls)
	}

	calls = 0
	_, err = retryDocker(context.Background(), t, "broken", func() (int, error) {
		calls++
		return 0, reaper
	})
	if !errors.Is(err, reaper) || calls != len(dockerBackoff)+1 {
		t.Errorf("a create that never recovers: %v after %d calls; want the error after %d", err, calls, len(dockerBackoff)+1)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	calls = 0
	_, _ = retryDocker(ctx, t, "cancelled", func() (int, error) {
		calls++
		return 0, reaper
	})
	if calls != 1 {
		t.Errorf("a cancelled context: %d calls, want 1", calls)
	}
}
