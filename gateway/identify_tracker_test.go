package gateway

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestIdentifyTracker_SeedServerRemainingAndReset(t *testing.T) {
	clock := time.Unix(1_700_000_000, 0)
	tracker := NewIdentifyTracker()
	tracker.nowFunc = func() time.Time { return clock }
	tracker.Seed(2, time.Hour)

	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if err := tracker.Wait(ctx); err != nil {
			t.Fatalf("Wait %d: %v", i, err)
		}
	}
	if err := tracker.Wait(ctx); !errors.Is(err, ErrIdentifyRateLimit) {
		t.Fatalf("third Wait = %v, want ErrIdentifyRateLimit", err)
	}

	clock = clock.Add(30 * time.Minute)
	if err := tracker.Wait(ctx); !errors.Is(err, ErrIdentifyRateLimit) {
		t.Fatalf("Wait before server reset = %v, want ErrIdentifyRateLimit", err)
	}

	clock = clock.Add(31 * time.Minute)
	if err := tracker.Wait(ctx); err != nil {
		t.Fatalf("Wait after server reset: %v", err)
	}
}

func TestIdentifyTracker_SeedSessionStartLimitUsesTotalAfterReset(t *testing.T) {
	clock := time.Unix(1_700_000_000, 0)
	tracker := NewIdentifyTracker()
	tracker.nowFunc = func() time.Time { return clock }
	tracker.SeedSessionStartLimit(SessionStartLimit{
		Total:      5,
		Remaining:  1,
		ResetAfter: 1000,
	})

	ctx := context.Background()
	if err := tracker.Wait(ctx); err != nil {
		t.Fatalf("first Wait: %v", err)
	}
	if err := tracker.Wait(ctx); !errors.Is(err, ErrIdentifyRateLimit) {
		t.Fatalf("second Wait = %v, want ErrIdentifyRateLimit", err)
	}

	clock = clock.Add(time.Second)
	for i := 0; i < 5; i++ {
		if err := tracker.Wait(ctx); err != nil {
			t.Fatalf("Wait %d after reset: %v", i, err)
		}
	}
	if err := tracker.Wait(ctx); !errors.Is(err, ErrIdentifyRateLimit) {
		t.Fatalf("Wait after consuming reset total = %v, want ErrIdentifyRateLimit", err)
	}
}

func TestIdentifyTracker_LocalLimitStillEnforced(t *testing.T) {
	clock := time.Unix(1_700_000_000, 0)
	tracker := NewIdentifyTracker()
	tracker.nowFunc = func() time.Time { return clock }

	ctx := context.Background()
	for i := 0; i < 1000; i++ {
		if err := tracker.Wait(ctx); err != nil {
			t.Fatalf("Wait %d: %v", i, err)
		}
	}
	if err := tracker.Wait(ctx); !errors.Is(err, ErrIdentifyRateLimit) {
		t.Fatalf("Wait past local limit = %v, want ErrIdentifyRateLimit", err)
	}

	clock = clock.Add(24*time.Hour + time.Second)
	if err := tracker.Wait(ctx); err != nil {
		t.Fatalf("Wait after local window: %v", err)
	}
}

func TestIdentifyTracker_UnseededDoesNotUseServerWindow(t *testing.T) {
	clock := time.Unix(1_700_000_000, 0)
	tracker := NewIdentifyTracker()
	tracker.nowFunc = func() time.Time { return clock }

	if err := tracker.Wait(context.Background()); err != nil {
		t.Fatalf("Wait on unseeded tracker: %v", err)
	}
}
