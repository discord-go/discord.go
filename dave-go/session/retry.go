package session

import (
	"errors"
	"strings"
	"time"
)

const retryBackoffFactor = 2.0

// errRetrySuperseded is returned by retrySendWithGuard when the session state
// that produced the send is no longer current after a backoff wait (for
// example, a new transition or select_protocol_ack replaced it).
var errRetrySuperseded = errors.New("session: retry superseded by state change")

var (
	// retryDelay is the initial delay between attempts. Doubles per
	// attempt up to retryMaxDelay. Total worst-case window is bounded
	// by the sum of the backoff schedule (~12.5s with the defaults).
	// Tests override to 0 to keep retry tests instant.
	retryDelay = 500 * time.Millisecond //nolint:gochecknoglobals
	// retryMaxDelay caps the per-attempt delay so a long gateway
	// outage doesn't push the retry window into the tens of seconds.
	retryMaxDelay = 5 * time.Second //nolint:gochecknoglobals
	// retryMaxAttempts is the total number of send attempts (including
	// the first one) before giving up.
	retryMaxAttempts = 6 //nolint:gochecknoglobals
)

// isShardNotReady reports whether err is a transient "shard not ready" from
// the voice gateway — this happens during the brief window after a channel move
// while the WebSocket handshake hasn't completed yet.
func isShardNotReady(err error) bool {
	return err != nil && strings.Contains(err.Error(), "shard is not ready")
}

// retrySend calls fn up to retryMaxAttempts times, doubling the wait
// between attempts (capped at retryMaxDelay) when the shard is not
// ready. The sleep is interruptible: if the session is closed (via
// Closer.Close) the retry exits early with the context error so
// shutdown doesn't have to wait for the full backoff to finish.
//
// s.mu must be held by the caller on entry. retrySend keeps it held while fn
// runs, but releases it while waiting between attempts so media encryption and
// decryption (which take s.mu) are not stalled for the whole backoff window.
// It is always re-acquired before returning, and before each subsequent
// attempt. Because the lock is dropped while waiting, callers must not assume
// session state is unchanged across a retry; use retrySendWithGuard to abort
// when the state that produced fn is no longer current.
func (s *Session) retrySend(fn func() error) error {
	return s.retrySendWithGuard(fn, nil)
}

// retrySendWithGuard is retrySend with an optional guard evaluated under s.mu
// after every backoff wait, immediately before the next attempt. If guard
// returns false, retrySend stops waiting and returns errRetrySuperseded.
func (s *Session) retrySendWithGuard(fn func() error, guard func() bool) error {
	delay := retryDelay

	// retryStart is set the first time we decide to retry (i.e. the first
	// "shard is not ready" failure), not at function entry — a single fn()
	// call's own latency isn't gateway downtime. Accumulated into
	// Stats.TransportRetryDuration on every exit path (success, exhausted
	// attempts, or Close() interruption) via defer so there's one place
	// that does the bookkeeping regardless of how the loop ends.
	var retryStart time.Time

	defer func() {
		if !retryStart.IsZero() {
			s.stats.TransportRetryDuration += time.Since(retryStart)
		}
	}()

	for i := range retryMaxAttempts {
		err := fn()
		if err == nil {
			return nil
		}

		if !isShardNotReady(err) || i == retryMaxAttempts-1 {
			return err
		}

		if retryStart.IsZero() {
			retryStart = time.Now()
		}

		s.logger.Debug("shard not ready, retrying send",
			"attempt", i+1,
			"max_attempts", retryMaxAttempts,
			"delay_ms", delay.Milliseconds())

		// Release s.mu while sleeping so Encrypt/Decrypt can proceed during a
		// "shard is not ready" window instead of stalling for the full backoff.
		// The lock is re-acquired on every exit path before returning.
		s.mu.Unlock()

		// Interruptible sleep: bail out if the session is closed.
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-s.shutdownCtx.Done():
			timer.Stop()
			s.mu.Lock()

			return s.shutdownCtx.Err()
		}

		s.mu.Lock()
		if s.shutdownCtx.Err() != nil {
			return s.shutdownCtx.Err()
		}
		if guard != nil && !guard() {
			return errRetrySuperseded
		}

		// Exponential backoff with cap.
		delay = min(time.Duration(float64(delay)*retryBackoffFactor), retryMaxDelay)
	}

	return nil
}
