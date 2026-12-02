package ratelimit

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestMemoryStore(t *testing.T) {
	store := NewMemoryStore()

	_, ok := store.Get("b1")
	if ok {
		t.Error("expected not ok for missing bucket")
	}

	state := BucketState{Remaining: 10}
	store.Put("b1", state)

	got, ok := store.Get("b1")
	if !ok {
		t.Error("expected ok for existing bucket")
	}
	if got.Remaining != 10 {
		t.Errorf("expected remaining 10, got %d", got.Remaining)
	}
}

func TestPruneExpiredPreservesCooldownAndProbe(t *testing.T) {
	store := NewMemoryStore()
	l := NewLimiter(store).(*limiter)
	l.UpdateRoute("GET", "/channels/1/messages", Info{Bucket: "active", ResetAfter: time.Second})
	l.UpdateRoute("GET", "/channels/2/messages", Info{Bucket: "expired", Reset: time.Now().Add(-time.Second)})
	release, err := l.AcquireRoute(context.Background(), "GET", "/channels/2/messages")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if removed := store.PruneExpired(); removed != 1 {
		t.Fatalf("removed %d entries, want 1", removed)
	}
	for _, path := range []string{"/channels/1/messages", "/channels/2/messages"} {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		done, err := l.AcquireRoute(ctx, "GET", path)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			if done != nil {
				done()
			}
			t.Fatalf("%s was admitted after pruning: %v", path, err)
		}
	}
}
