// Package voiceplayer provides paced playback of Opus frames over a connected
// Discord voice client. It intentionally leaves decoding and media acquisition
// to the application.
//
// A Source returns one Opus packet at a time. The musicbot template in
// docs/examples/templates/musicbot contains a complete FFmpeg/local-file
// adapter and a per-guild queue. Both live outside this package so the core
// player stays free of CGO and media dependencies.
package voiceplayer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/discord-go/discord.go/voice"
)

var (
	ErrAlreadyPlaying = errors.New("voiceplayer: player is already active")
	ErrNotPlaying     = errors.New("voiceplayer: player is not active")
	// ErrTeardownTimeout is returned by Wait when Source.Close or the final
	// Sender.SetSpeaking call did not return within teardownTimeout.
	ErrTeardownTimeout = errors.New("voiceplayer: playback teardown timed out")
)

// FrameInterval is the wall-clock interval for Discord's standard 20ms Opus
// packet cadence. It matches voice.Client's RTP timestamp increment.
const FrameInterval = 20 * time.Millisecond

var (
	// teardownTimeout bounds how long playback waits for Source.Close and the
	// final Sender.SetSpeaking(0) after the playback loop stops. It is a
	// variable so tests can shorten it.
	teardownTimeout = 2 * time.Second
	// stopTimeout bounds how long the default Stop waits for the playback
	// worker to finish. Use StopContext for a caller-chosen deadline.
	stopTimeout = 5 * time.Second
)

// frameTicker is the pacing clock used by the player. It is an interface so
// tests can replace newFrameTicker with a deterministic fake.
type frameTicker interface {
	C() <-chan time.Time
	Stop()
}

type realFrameTicker struct {
	t *time.Ticker
}

func (t realFrameTicker) C() <-chan time.Time { return t.t.C }
func (t realFrameTicker) Stop()               { t.t.Stop() }

// newFrameTicker constructs the pacing ticker. It is a variable so tests can
// drive pacing deterministically instead of sleeping on the wall clock.
var newFrameTicker = func(d time.Duration) frameTicker {
	return realFrameTicker{t: time.NewTicker(d)}
}

// Sender is the subset of a voice client needed to play audio.
type Sender interface {
	SendOpus([]byte) error
	SetSpeaking(voice.SpeakingFlag) error
}

// Source returns one Opus packet at a time. Implementations must return when
// ctx is canceled so Stop can release a blocked source read. Close is called
// after the playback loop stops; a Close that blocks is bounded by
// teardownTimeout (and StopContext's deadline).
type Source interface {
	ReadFrame(ctx context.Context) ([]byte, error)
	Close() error
}

// State reports the current player state.
type State uint8

const (
	Idle State = iota
	Playing
	Paused
)

func (s State) String() string {
	switch s {
	case Idle:
		return "idle"
	case Playing:
		return "playing"
	case Paused:
		return "paused"
	default:
		return fmt.Sprintf("State(%d)", s)
	}
}

// Player sends source frames at Discord's usual 20ms Opus frame interval.
type Player struct {
	mu      sync.Mutex
	sender  Sender
	state   State
	changed chan struct{}
	cancel  context.CancelFunc
	run     *playback
}

type playback struct {
	done     chan struct{}
	err      error
	finished bool // guarded by Player.mu
}

// New creates a player that uses Discord's standard 20ms Opus packet cadence.
func New(sender Sender) (*Player, error) {
	if sender == nil {
		return nil, errors.New("voiceplayer: sender is required")
	}
	return &Player{sender: sender, state: Idle, changed: make(chan struct{})}, nil
}

// Play starts source playback asynchronously. The caller can observe the
// result with Wait, pause or resume it, or stop it. A source is closed when
// playback finishes for any reason.
func (p *Player) Play(ctx context.Context, source Source) error {
	if source == nil {
		return errors.New("voiceplayer: source is required")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state != Idle {
		return ErrAlreadyPlaying
	}
	playCtx, cancel := context.WithCancel(ctx)
	p.cancel = cancel
	run := &playback{done: make(chan struct{})}
	p.run = run
	p.state = Playing
	p.notifyLocked()
	go p.playRun(playCtx, source, run, cancel)
	return nil
}

// Pause suspends packet sending. The source read is context-aware and may
// finish one frame already in progress; that frame is held until playback
// resumes.
func (p *Player) Pause() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state != Playing {
		return ErrNotPlaying
	}
	p.state = Paused
	p.notifyLocked()
	return nil
}

// Resume resumes a paused player.
func (p *Player) Resume() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state != Paused {
		return ErrNotPlaying
	}
	p.state = Playing
	p.notifyLocked()
	return nil
}

// Stop cancels playback and waits, up to stopTimeout, for the source and
// worker to exit. It is bounded even if Source.Close or Sender blocks: with
// the default timeouts the worker gives up on teardown after teardownTimeout
// and Stop returns nil; if the worker is still stuck in playback after
// stopTimeout, Stop abandons the run and returns an error. Use StopContext to
// choose the deadline explicitly.
func (p *Player) Stop() error {
	ctx, cancel := context.WithTimeout(context.Background(), stopTimeout)
	defer cancel()
	if err := p.StopContext(ctx); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("voiceplayer: stop timed out: %w", err)
		}
		return err
	}
	return nil
}

// StopContext cancels playback and waits for the playback worker to finish or
// for ctx to be done. If ctx is done first, the run is marked finished so
// State becomes Idle and Wait returns ctx.Err(), even if a misbehaving source
// or sender is still blocked in a call; that call is left to return on its
// own. StopContext returns nil when playback stopped (or was already idle) and
// ctx.Err() when the caller's deadline won the race.
func (p *Player) StopContext(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	p.mu.Lock()
	if p.state == Idle {
		p.mu.Unlock()
		return nil
	}
	cancel, run := p.cancel, p.run
	p.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if run == nil {
		return nil
	}
	select {
	case <-run.done:
		return nil
	case <-ctx.Done():
		select {
		case <-run.done:
			return nil
		default:
		}
		p.abandonRun(run, ctx.Err())
		return ctx.Err()
	}
}

// Wait blocks until the current playback ends and returns its error. It
// returns ErrNotPlaying when no playback has been started.
func (p *Player) Wait() error {
	p.mu.Lock()
	run := p.run
	if run == nil {
		p.mu.Unlock()
		return ErrNotPlaying
	}
	p.mu.Unlock()
	<-run.done
	return run.err
}

// State returns the current state.
func (p *Player) State() State {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state
}

func (p *Player) playRun(ctx context.Context, source Source, run *playback, cancel context.CancelFunc) {
	err := p.play(ctx, source)
	cancel()
	cleanupErr := p.teardown(source)
	if err == nil {
		err = cleanupErr
	}
	p.finishRun(run, err)
}

// teardown closes the source and clears speaking without letting a blocked
// Close or SetSpeaking hold the player forever. Both calls run independently
// so one blocking call does not prevent the other; any call still running
// after teardownTimeout is abandoned (the goroutine finishes on its own).
func (p *Player) teardown(source Source) error {
	closeCh := make(chan error, 1)
	speakCh := make(chan error, 1)
	go func() { closeCh <- source.Close() }()
	go func() { speakCh <- p.sender.SetSpeaking(0) }()

	timer := time.NewTimer(teardownTimeout)
	defer timer.Stop()

	var closeErr, speakErr error
	closeDone, speakDone := false, false
	for !closeDone || !speakDone {
		select {
		case closeErr = <-closeCh:
			closeDone = true
			closeCh = nil
		case speakErr = <-speakCh:
			speakDone = true
			speakCh = nil
		case <-timer.C:
			return ErrTeardownTimeout
		}
	}
	if closeErr != nil {
		return closeErr
	}
	return speakErr
}

func (p *Player) play(ctx context.Context, source Source) error {
	if err := p.sender.SetSpeaking(voice.Microphone); err != nil {
		return err
	}
	ticker := newFrameTicker(FrameInterval)
	defer ticker.Stop()
	for {
		if err := p.waitUntilPlaying(ctx); err != nil {
			return err
		}
		frame, err := source.ReadFrame(ctx)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if len(frame) == 0 {
			return errors.New("voiceplayer: source returned an empty Opus frame")
		}
		if err := p.waitUntilPlaying(ctx); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C():
		}
		if err := p.waitUntilPlaying(ctx); err != nil {
			return err
		}
		if err := p.sender.SendOpus(frame); err != nil {
			return err
		}
	}
}

func (p *Player) finishRun(run *playback, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.run != run || run.finished {
		return
	}
	run.err = err
	run.finished = true
	p.state = Idle
	p.cancel = nil
	p.notifyLocked()
	close(run.done)
}

// abandonRun marks a run finished without waiting for its worker. The worker
// still closes its source when it eventually unblocks, but its finishRun call
// becomes a no-op because run.finished is set here.
func (p *Player) abandonRun(run *playback, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.run != run || run.finished {
		return
	}
	run.err = err
	run.finished = true
	p.state = Idle
	p.cancel = nil
	p.notifyLocked()
	close(run.done)
}

func (p *Player) waitUntilPlaying(ctx context.Context) error {
	for {
		p.mu.Lock()
		state, changed := p.state, p.changed
		p.mu.Unlock()
		if state == Playing {
			return nil
		}
		if state == Idle {
			return context.Canceled
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-changed:
		}
	}
}

func (p *Player) notifyLocked() {
	close(p.changed)
	p.changed = make(chan struct{})
}
