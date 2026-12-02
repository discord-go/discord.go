package session

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/discord-go/discord.go/dave-go/godave"
)

type blockingRecoveryCallbacks struct {
	testCallbacks
	started  chan struct{}
	release  chan struct{}
	once     sync.Once
	packages atomic.Int32
}

func (c *blockingRecoveryCallbacks) SendMLSKeyPackage([]byte) error {
	c.packages.Add(1)
	return nil
}

func (c *blockingRecoveryCallbacks) SendInvalidCommitWelcome(uint16) error {
	c.once.Do(func() { close(c.started) })
	<-c.release
	return nil
}

func TestWaitShutdownWaitsForInFlightWatchdog(t *testing.T) {
	cb := &blockingRecoveryCallbacks{started: make(chan struct{}), release: make(chan struct{})}
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(cb.release) }) }
	t.Cleanup(release)
	s := newRecoveryTestSession(t, cb)
	s.mu.Lock()
	s.invalidateAndResendKeyPackageLocked()
	s.mu.Unlock()
	select {
	case <-cb.started:
	case <-time.After(time.Second):
		t.Fatal("watchdog did not enter its callback")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	err := s.WaitShutdown(ctx)
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("WaitShutdown returned before the watchdog exited: %v", err)
	}
	before := cb.packages.Load()
	release()
	ctx, cancel = context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := s.WaitShutdown(ctx); err != nil {
		t.Fatalf("WaitShutdown after watchdog exit: %v", err)
	}
	if got := cb.packages.Load(); got != before {
		t.Fatalf("watchdog sent a new key package after shutdown: before=%d after=%d", before, got)
	}
}

func TestConcurrentCloseAndWaitShutdown(t *testing.T) {
	s := New("123456789", testCallbacks{})
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.Close(); err != nil {
				t.Errorf("Close: %v", err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if err := s.WaitShutdown(ctx); err != nil {
				t.Errorf("WaitShutdown: %v", err)
			}
		}()
	}
	wg.Wait()
}

// TestClose_IOCloser makes sure a *Session seen through the godave.Session
// interface can be torn down with a plain io.Closer assertion — the pattern
// a voice layer holding only the interface is expected to use — and that
// Close never fails.
func TestClose_IOCloser(t *testing.T) {
	var _ io.Closer = (*Session)(nil)
	var sess godave.Session = New("user", testCallbacks{})
	c, ok := sess.(io.Closer)
	if !ok {
		t.Fatal("godave.Session from New does not implement io.Closer")
	}
	if err := c.Close(); err != nil {
		t.Fatalf("Close must never fail, got: %v", err)
	}
}

// TestClose_Idempotent verifies Close can be called multiple times
// without panicking, blocking, or double-closing the done channel.
func TestClose_Idempotent(t *testing.T) {
	s := New("123456789", testCallbacks{})
	_ = s.Close()
	_ = s.Close()
	_ = s.Close()
}

// TestClose_StopsRecoveryWatchdog verifies that Close prevents a
// pending recovery watchdog from re-arming after the timeout, which
// is the exact zombie session behavior.
func TestClose_StopsRecoveryWatchdog(t *testing.T) {
	cb := &countingCallbacks{}
	s := newRecoveryTestSession(t, cb)

	s.mu.Lock()
	s.invalidateAndResendKeyPackageLocked()
	s.mu.Unlock()

	// Wait for the first watchdog fire so we know the loop is running.
	eventually(t, func() bool {
		invalid, _ := cb.counts()

		return invalid >= 1
	}, "recovery watchdog did not fire before Close")

	_ = s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := s.WaitShutdown(ctx); err != nil {
		t.Fatalf("watchdog did not stop: %v", err)
	}
	invalidBefore, _ := cb.counts()

	// Sleep well past the recovery timeout. If Close did not stop the
	// watchdog, it would re-fire several times.
	time.Sleep(5 * s.recoveryTimeout)

	invalidAfter, _ := cb.counts()
	if invalidAfter > invalidBefore {
		t.Fatalf("watchdog kept firing after Close: before=%d after=%d", invalidBefore, invalidAfter)
	}
}

// TestClose_StopsCommitWatchdog verifies that Close prevents the
// commit-confirm watchdog (spawned from commitProposalsLocked) from
// triggering recovery. We don't need a real commit to drive it — we
// can directly invalidate and observe that no further invalidations
// land after Close.
func TestClose_StopsCommitWatchdog(t *testing.T) {
	cb := &countingCallbacks{}
	s := newRecoveryTestSession(t, cb)

	_ = s.Close()

	// After Close, any future invalidation must NOT spawn a watchdog
	// that reaches the callback. The lock-protected path will still
	// spawn a goroutine, but it must see shutdownCtx.Done() and exit.
	s.mu.Lock()
	s.invalidateAndResendKeyPackageLocked()
	s.mu.Unlock()

	time.Sleep(5 * s.recoveryTimeout)
	invalid, _ := cb.counts()
	if invalid != 0 {
		t.Fatalf("watchdog fired after Close: %d invalid commits", invalid)
	}
}

// TestClose_PostCloseCallbackDoesNotPanic verifies that calling any
// protocol callback after Close is safe. The contract is on the
// integrator to stop calling them; we just verify the library
// doesn't blow up if they do.
func TestClose_PostCloseCallbackDoesNotPanic(t *testing.T) {
	s := New("123456789", testCallbacks{})
	s.OnSelectProtocolAck(1)
	_ = s.Close()

	s.OnDavePrepareEpoch(1, 1)
	s.OnDavePrepareTransition(5, 1)
	s.OnDaveExecuteTransition(5)
	s.OnDaveMLSExternalSenderPackage([]byte{0x01})
	s.OnDaveMLSProposals([]byte{0x00, 0x00})
	s.OnDaveMLSWelcome(0, []byte{0x01})
	s.OnDaveMLSPrepareCommitTransition(0, []byte{0x01})
	if _, err := s.Encrypt(0, []byte{0x01, 0x02}, make([]byte, 64)); err != nil {
		t.Fatalf("Encrypt after Close returned error: %v", err)
	}
	if _, err := s.Decrypt("user1", []byte{0x01, 0x02}, make([]byte, 64)); err != nil {
		t.Fatalf("Decrypt after Close returned error: %v", err)
	}
}

// TestWaitShutdown_ResolvesAfterClose verifies WaitShutdown returns
// nil promptly once Close was called.
func TestWaitShutdown_ResolvesAfterClose(t *testing.T) {
	s := New("123456789", testCallbacks{})
	_ = s.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	if err := s.WaitShutdown(ctx); err != nil {
		t.Fatalf("WaitShutdown returned error after Close: %v", err)
	}
}

// TestWaitShutdown_RespectsContext verifies WaitShutdown honors ctx
// when Close was not called.
func TestWaitShutdown_RespectsContext(t *testing.T) {
	s := New("123456789", testCallbacks{})
	// Do NOT call Close.

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := s.WaitShutdown(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

// TestCreateFunc_HookSessionIsTheOneReturned verifies WithSessionHook hands
// the integrator the exact *Session the voice layer receives, and that its
// lifecycle methods work on that handle.
func TestCreateFunc_HookSessionIsTheOneReturned(t *testing.T) {
	cb := testCallbacks{}
	var got *Session

	createFunc := CreateFunc(WithSessionHook(func(s *Session) {
		got = s
	}))

	s := createFunc(nil, "123456789", cb)
	if s == nil {
		t.Fatal("CreateFunc create func returned nil")
	}
	if got == nil {
		t.Fatal("session hook was not invoked")
	}
	if s.(*Session) != got {
		t.Fatal("session returned does not match the one delivered to the hook")
	}

	_ = got.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := got.WaitShutdown(ctx); err != nil {
		t.Fatalf("WaitShutdown after Close on hook-delivered session: %v", err)
	}
}
