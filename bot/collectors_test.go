package bot

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func waitFor(t *testing.T, timeout time.Duration, condition func() bool, message string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if condition() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal(message)
		}
		time.Sleep(time.Millisecond)
	}
}

func (b *Bot) activeJobs() int {
	b.jobsMu.Lock()
	defer b.jobsMu.Unlock()
	return len(b.jobs)
}

func TestEveryStopsWhenContextCancelled(t *testing.T) {
	b := New("token")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	started := make(chan struct{}, 1)
	stopped := make(chan struct{})
	var stoppedOnce sync.Once
	stop := b.Every(ctx, time.Millisecond, func(jobCtx context.Context) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-jobCtx.Done()
		stoppedOnce.Do(func() { close(stopped) })
	})
	defer stop()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("job never started")
	}
	cancel()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("job did not observe cancellation of the context passed to Every")
	}
	waitFor(t, 2*time.Second, func() bool { return b.activeJobs() == 0 }, "Every loop did not exit after its context was cancelled")
}

func TestEveryStopsWhenContextDeadlinePasses(t *testing.T) {
	b := New("token")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	started := make(chan struct{}, 1)
	stopped := make(chan struct{})
	var stoppedOnce sync.Once
	stop := b.Every(ctx, time.Millisecond, func(jobCtx context.Context) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-jobCtx.Done()
		stoppedOnce.Do(func() { close(stopped) })
	})
	defer stop()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("job never started")
	}
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("job did not observe its deadline")
	}
	waitFor(t, 2*time.Second, func() bool { return b.activeJobs() == 0 }, "Every loop did not exit after its deadline")
}

func TestEveryStopsWhenRunEnds(t *testing.T) {
	b := New("token")
	runCtx, cancelRun := context.WithCancel(context.Background())
	b.stateMu.Lock()
	b.runCtx = runCtx
	b.stateMu.Unlock()
	defer func() {
		b.stateMu.Lock()
		b.runCtx = nil
		b.stateMu.Unlock()
	}()

	started := make(chan struct{}, 1)
	stopped := make(chan struct{})
	var stoppedOnce sync.Once
	stop := b.Every(context.Background(), time.Millisecond, func(jobCtx context.Context) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-jobCtx.Done()
		stoppedOnce.Do(func() { close(stopped) })
	})
	defer stop()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("job never started")
	}
	cancelRun()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("job did not stop when the bot run lifecycle ended")
	}
	waitFor(t, 2*time.Second, func() bool { return b.activeJobs() == 0 }, "Every loop did not exit after the run ended")
}

func TestEveryStopsWhenStopFunctionCalled(t *testing.T) {
	b := New("token")
	started := make(chan struct{}, 1)
	stopped := make(chan struct{})
	var stoppedOnce sync.Once
	stop := b.Every(context.Background(), time.Millisecond, func(jobCtx context.Context) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-jobCtx.Done()
		stoppedOnce.Do(func() { close(stopped) })
	})

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("job never started")
	}
	stop()
	stop() // stopping must be idempotent
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("job did not stop when its stop function was called")
	}
}

func TestCollectorFilterDoesNotBlockDispatch(t *testing.T) {
	b := New("token")
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseFilter := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseFilter()

	filterStarted := make(chan struct{}, 1)
	interactions, stop := b.CollectInteractions(context.Background(), func(*InteractionContext) bool {
		select {
		case filterStarted <- struct{}{}:
		default:
		}
		<-release
		return true
	})
	defer stop()

	dispatched := make(chan struct{})
	go func() {
		b.handleRawDispatch([]byte(`{"op":0,"t":"INTERACTION_CREATE","d":{"id":"1","type":3,"data":{"custom_id":"slow","component_type":2}}}`))
		close(dispatched)
	}()

	select {
	case <-dispatched:
	case <-time.After(2 * time.Second):
		t.Fatal("event dispatch blocked on a slow collector filter")
	}
	select {
	case <-filterStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("collector filter did not run off the dispatch path")
	}
	releaseFilter()
	select {
	case interaction := <-interactions:
		if interaction.CustomID() != "slow" {
			t.Fatalf("collected custom ID = %q, want slow", interaction.CustomID())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("slow filter result was not delivered")
	}
}

func TestCollectorDeliveriesRemainOrdered(t *testing.T) {
	b := New("token")
	interactions, stop := b.CollectInteractions(context.Background(), nil)
	defer stop()

	const count = 5
	for i := 1; i <= count; i++ {
		payload := fmt.Sprintf(`{"op":0,"t":"INTERACTION_CREATE","d":{"id":"%d","type":3,"data":{"custom_id":"id:%d","component_type":2}}}`, i, i)
		b.handleRawDispatch([]byte(payload))
	}
	for i := 1; i <= count; i++ {
		select {
		case interaction := <-interactions:
			if got, want := interaction.CustomID(), fmt.Sprintf("id:%d", i); got != want {
				t.Fatalf("interaction %d custom ID = %q, want %q", i, got, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for interaction %d", i)
		}
	}
}

func TestCollectorFilterPanicIsReportedAndSwallowed(t *testing.T) {
	b := New("token")
	reported := make(chan error, 1)
	b.OnError(func(err error) {
		select {
		case reported <- err:
		default:
		}
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var calls atomic.Int32
	result := make(chan *MessageContext, 1)
	go func() {
		message, err := b.AwaitMessage(ctx, func(*MessageContext) bool {
			if calls.Add(1) == 1 {
				panic("filter boom")
			}
			return true
		})
		if err == nil {
			result <- message
		}
	}()
	waitFor(t, 2*time.Second, func() bool {
		b.collectorMu.Lock()
		defer b.collectorMu.Unlock()
		return len(b.messageCollectors) == 1
	}, "message collector was not registered")

	b.handleRawDispatch([]byte(`{"op":0,"t":"MESSAGE_CREATE","d":{"id":"1","channel_id":"2","content":"first"}}`))

	select {
	case err := <-reported:
		var panicErr *HandlerPanicError
		if !errors.As(err, &panicErr) {
			t.Fatalf("reported error = %T %v, want *HandlerPanicError", err, err)
		}
		if !strings.Contains(panicErr.Event, "MESSAGE_CREATE") {
			t.Fatalf("panic event = %q, want it to name MESSAGE_CREATE", panicErr.Event)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("collector filter panic was not reported")
	}

	// The panicking event was swallowed; a later matching event is delivered.
	b.handleRawDispatch([]byte(`{"op":0,"t":"MESSAGE_CREATE","d":{"id":"2","channel_id":"3","content":"second"}}`))
	select {
	case message := <-result:
		if message == nil {
			t.Fatal("nil message delivered")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("collector did not deliver a matching event after a filter panic")
	}
}

func TestReactionCollectorFilterPanicIsReportedAndSwallowed(t *testing.T) {
	b := New("token")
	reported := make(chan error, 1)
	b.OnError(func(err error) {
		select {
		case reported <- err:
		default:
		}
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := b.AwaitReaction(ctx, func(*ReactionContext) bool {
			panic("reaction filter boom")
		})
		done <- err
	}()
	waitFor(t, 2*time.Second, func() bool {
		b.collectorMu.Lock()
		defer b.collectorMu.Unlock()
		return len(b.reactionCollectors) == 1
	}, "reaction collector was not registered")

	b.handleRawDispatch([]byte(`{"op":0,"t":"MESSAGE_REACTION_ADD","d":{"user_id":"1","channel_id":"2","message_id":"3","emoji":{"name":"x"}}}`))

	select {
	case err := <-reported:
		var panicErr *HandlerPanicError
		if !errors.As(err, &panicErr) {
			t.Fatalf("reported error = %T %v, want *HandlerPanicError", err, err)
		}
		if !strings.Contains(panicErr.Event, "MESSAGE_REACTION_ADD") {
			t.Fatalf("panic event = %q, want it to name MESSAGE_REACTION_ADD", panicErr.Event)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("reaction filter panic was not reported")
	}

	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("AwaitReaction error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("reaction collector was not released after its context was cancelled")
	}
}
