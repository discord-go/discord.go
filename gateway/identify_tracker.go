package gateway

import (
	"context"
	"errors"
	"sync"
	"time"
)

const (
	identifyLimit  = 1000
	identifyWindow = 24 * time.Hour
)

// ErrIdentifyRateLimit is returned when the local 1000 per 24h IDENTIFY limit
// or the server's session_start_limit allowance is exhausted. Client.Start
// treats it as terminal; callers must wait for the reset window before
// identifying again.
var ErrIdentifyRateLimit = errors.New("gateway: identify rate limit exceeded")

// IdentifyTracker tracks the number of IDENTIFY calls to prevent exceeding
// the global limit of 1000 calls per 24 hours, and optionally mirrors the
// server-reported session_start_limit window. A tracker is shared by every
// shard of a ShardManager.
type IdentifyTracker struct {
	mu       sync.Mutex
	attempts []time.Time

	// nowFunc allows tests to control the clock.
	nowFunc func() time.Time

	// Server-reported session_start_limit state. When seeded is false only
	// the local 1000 per 24h window is enforced.
	seeded          bool
	serverRemaining int
	serverTotal     int
	serverResetAt   time.Time
}

// NewIdentifyTracker creates a new IdentifyTracker.
func NewIdentifyTracker() *IdentifyTracker {
	return &IdentifyTracker{
		attempts: make([]time.Time, 0, identifyLimit),
	}
}

func (t *IdentifyTracker) now() time.Time {
	if t.nowFunc != nil {
		return t.nowFunc()
	}
	return time.Now()
}

// Seed applies Discord's session_start_limit values to the tracker. remaining
// is the number of IDENTIFY calls still permitted in the server's current
// window and resetAfter is how long until that window resets. A non-positive
// resetAfter is treated as a window that resets immediately. The local 1000
// per 24h accounting is kept in addition to the server window.
func (t *IdentifyTracker) Seed(remaining int, resetAfter time.Duration) {
	t.seed(identifyLimit, remaining, resetAfter)
}

// SeedSessionStartLimit seeds the tracker from the session_start_limit object
// returned by GET /gateway/bot.
func (t *IdentifyTracker) SeedSessionStartLimit(limit SessionStartLimit) {
	total := limit.Total
	if total <= 0 {
		total = identifyLimit
	}
	t.seed(total, limit.Remaining, time.Duration(limit.ResetAfter)*time.Millisecond)
}

func (t *IdentifyTracker) seed(total, remaining int, resetAfter time.Duration) {
	if total <= 0 {
		total = identifyLimit
	}
	if remaining < 0 {
		remaining = 0
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	now := t.now()
	t.seeded = true
	t.serverTotal = total
	t.serverRemaining = remaining
	if resetAfter <= 0 {
		// The next Wait observes that the reset time has passed and resets
		// the allowance to the full window.
		t.serverResetAt = now
	} else {
		t.serverResetAt = now.Add(resetAfter)
	}
}

// Wait checks if an IDENTIFY call can be made. It returns an error if the
// limit is exceeded.
// Alternatively, it could block, but erroring is safer to avoid long deadlocks.
func (t *IdentifyTracker) Wait(ctx context.Context) error {
	if ctx != nil {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	now := t.now()

	if t.seeded {
		if !t.serverResetAt.IsZero() && !now.Before(t.serverResetAt) {
			t.serverRemaining = t.serverTotal
			t.serverResetAt = now.Add(identifyWindow)
		}
		if t.serverRemaining <= 0 {
			return ErrIdentifyRateLimit
		}
	}

	windowStart := now.Add(-identifyWindow)

	// Prune old attempts
	newAttempts := t.attempts[:0]
	for _, attempt := range t.attempts {
		if attempt.After(windowStart) {
			newAttempts = append(newAttempts, attempt)
		}
	}
	t.attempts = newAttempts

	if len(t.attempts) >= identifyLimit {
		return ErrIdentifyRateLimit
	}

	t.attempts = append(t.attempts, now)
	if t.seeded {
		t.serverRemaining--
	}
	return nil
}
