package voiceplayer

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/discord-go/discord.go/voice"
)

type testSender struct {
	mu       sync.Mutex
	frames   [][]byte
	speaking []voice.SpeakingFlag
	sent     chan []byte
}

func (s *testSender) SendOpus(frame []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.frames = append(s.frames, append([]byte(nil), frame...))
	if s.sent != nil {
		s.sent <- append([]byte(nil), frame...)
	}
	return nil
}

func (s *testSender) SetSpeaking(flag voice.SpeakingFlag) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.speaking = append(s.speaking, flag)
	return nil
}

type channelSource struct {
	frames chan []byte
	closed chan struct{}
	once   sync.Once
}

func newChannelSource() *channelSource {
	return &channelSource{frames: make(chan []byte), closed: make(chan struct{})}
}

func (s *channelSource) ReadFrame(ctx context.Context) ([]byte, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.closed:
		return nil, io.EOF
	case frame := <-s.frames:
		return frame, nil
	}
}

func (s *channelSource) Close() error {
	s.once.Do(func() { close(s.closed) })
	return nil
}

func TestPlayerPlayCompletesAndSignalsSpeaking(t *testing.T) {
	sender := &testSender{}
	player, err := New(sender)
	if err != nil {
		t.Fatal(err)
	}
	source := newChannelSource()
	if err := player.Play(context.Background(), source); err != nil {
		t.Fatal(err)
	}
	go func() {
		source.frames <- []byte{1, 2, 3}
		source.Close()
	}()
	if err := player.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if got := player.State(); got != Idle {
		t.Fatalf("State() = %v, want idle", got)
	}
	sender.mu.Lock()
	defer sender.mu.Unlock()
	if len(sender.frames) != 1 || string(sender.frames[0]) != string([]byte{1, 2, 3}) {
		t.Fatalf("sent frames = %v, want one Opus frame", sender.frames)
	}
	if len(sender.speaking) != 2 || sender.speaking[0] != voice.Microphone || sender.speaking[1] != 0 {
		t.Fatalf("speaking transitions = %v", sender.speaking)
	}
}

func TestPlayerPauseAndResume(t *testing.T) {
	sender := &testSender{}
	player, err := New(sender)
	if err != nil {
		t.Fatal(err)
	}
	source := newChannelSource()
	if err := player.Play(context.Background(), source); err != nil {
		t.Fatal(err)
	}
	if err := player.Pause(); err != nil {
		t.Fatal(err)
	}
	if err := player.Pause(); !errors.Is(err, ErrNotPlaying) {
		t.Fatalf("second Pause() = %v, want ErrNotPlaying", err)
	}
	go func() {
		source.frames <- []byte{9}
		source.Close()
	}()
	time.Sleep(10 * time.Millisecond)
	sender.mu.Lock()
	pausedSent := len(sender.frames)
	sender.mu.Unlock()
	if pausedSent != 0 {
		t.Fatalf("sent %d frames while paused", pausedSent)
	}
	if err := player.Resume(); err != nil {
		t.Fatal(err)
	}
	if err := player.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	sender.mu.Lock()
	defer sender.mu.Unlock()
	if len(sender.frames) != 1 {
		t.Fatalf("sent %d frames after resume, want 1", len(sender.frames))
	}
}

func TestPlayerStopCancelsBlockedSource(t *testing.T) {
	player, err := New(&testSender{})
	if err != nil {
		t.Fatal(err)
	}
	source := newChannelSource()
	if err := player.Play(context.Background(), source); err != nil {
		t.Fatal(err)
	}
	if err := player.Stop(); err != nil {
		t.Fatal(err)
	}
	if err := player.Wait(); !errors.Is(err, context.Canceled) {
		t.Fatalf("Wait() = %v, want context.Canceled", err)
	}
	select {
	case <-source.closed:
	default:
		t.Fatal("Stop did not close the source")
	}
}

func TestPlayerValidation(t *testing.T) {
	if _, err := New(nil); err == nil {
		t.Fatal("New accepted a nil sender")
	}
	player, err := New(&testSender{})
	if err != nil {
		t.Fatal(err)
	}
	if err := player.Play(context.Background(), nil); err == nil {
		t.Fatal("Play accepted a nil source")
	}
	if err := player.Wait(); !errors.Is(err, ErrNotPlaying) {
		t.Fatalf("Wait() = %v, want ErrNotPlaying", err)
	}
}

type fakeTicker struct {
	ch       chan time.Time
	stopOnce sync.Once
	stopped  chan struct{}
}

func newFakeTicker() *fakeTicker {
	return &fakeTicker{ch: make(chan time.Time), stopped: make(chan struct{})}
}

func (t *fakeTicker) C() <-chan time.Time { return t.ch }
func (t *fakeTicker) Stop()               { t.stopOnce.Do(func() { close(t.stopped) }) }

type tickerCreation struct {
	ticker   *fakeTicker
	interval time.Duration
}

type signalingSource struct {
	mu     sync.Mutex
	frames [][]byte
	read   chan []byte
}

func newSignalingSource(frames ...[]byte) *signalingSource {
	return &signalingSource{frames: frames, read: make(chan []byte)}
}

func (s *signalingSource) ReadFrame(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	if len(s.frames) == 0 {
		s.mu.Unlock()
		return nil, io.EOF
	}
	frame := s.frames[0]
	s.frames = s.frames[1:]
	s.mu.Unlock()
	s.read <- frame
	return frame, nil
}

func (s *signalingSource) Close() error { return nil }

func TestPlayerPacingUsesTickerSeam(t *testing.T) {
	orig := newFrameTicker
	created := make(chan tickerCreation, 1)
	newFrameTicker = func(d time.Duration) frameTicker {
		ticker := newFakeTicker()
		created <- tickerCreation{ticker: ticker, interval: d}
		return ticker
	}
	t.Cleanup(func() { newFrameTicker = orig })

	sender := &testSender{sent: make(chan []byte)}
	player, err := New(sender)
	if err != nil {
		t.Fatal(err)
	}
	source := newSignalingSource([]byte{1}, []byte{2})
	if err := player.Play(context.Background(), source); err != nil {
		t.Fatal(err)
	}

	var ticker *fakeTicker
	select {
	case c := <-created:
		if c.interval != FrameInterval {
			t.Fatalf("ticker interval = %v, want %v", c.interval, FrameInterval)
		}
		ticker = c.ticker
	case <-time.After(time.Second):
		t.Fatal("player did not create a pacing ticker")
	}

	// The first frame is read but must not be sent until the ticker fires.
	select {
	case frame := <-source.read:
		if string(frame) != string([]byte{1}) {
			t.Fatalf("first frame = %v", frame)
		}
	case <-time.After(time.Second):
		t.Fatal("player did not read the first frame")
	}
	select {
	case frame := <-sender.sent:
		t.Fatalf("frame %v was sent before the ticker fired", frame)
	default:
	}

	ticker.ch <- time.Now()
	select {
	case frame := <-sender.sent:
		if string(frame) != string([]byte{1}) {
			t.Fatalf("sent first frame = %v", frame)
		}
	case <-time.After(time.Second):
		t.Fatal("first frame was not sent after a tick")
	}

	// The second frame also waits for its own tick.
	select {
	case frame := <-source.read:
		if string(frame) != string([]byte{2}) {
			t.Fatalf("second frame = %v", frame)
		}
	case <-time.After(time.Second):
		t.Fatal("player did not read the second frame")
	}
	select {
	case frame := <-sender.sent:
		t.Fatalf("second frame %v was sent before the ticker fired", frame)
	default:
	}
	ticker.ch <- time.Now()
	select {
	case frame := <-sender.sent:
		if string(frame) != string([]byte{2}) {
			t.Fatalf("sent second frame = %v", frame)
		}
	case <-time.After(time.Second):
		t.Fatal("second frame was not sent after a tick")
	}

	if err := player.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	select {
	case <-ticker.stopped:
	default:
		t.Fatal("pacing ticker was not stopped when playback ended")
	}
}

type blockedCloseSource struct {
	closeStarted chan struct{}
	release      chan struct{}
	once         sync.Once
}

func newBlockedCloseSource() *blockedCloseSource {
	return &blockedCloseSource{
		closeStarted: make(chan struct{}),
		release:      make(chan struct{}),
	}
}

func (s *blockedCloseSource) ReadFrame(context.Context) ([]byte, error) {
	return nil, io.EOF
}

func (s *blockedCloseSource) Close() error {
	s.once.Do(func() { close(s.closeStarted) })
	<-s.release
	return nil
}

func TestPlayerStopIsBoundedWhenSourceCloseBlocks(t *testing.T) {
	origTeardown, origStop := teardownTimeout, stopTimeout
	teardownTimeout = 50 * time.Millisecond
	stopTimeout = time.Second
	t.Cleanup(func() {
		teardownTimeout = origTeardown
		stopTimeout = origStop
	})

	sender := &testSender{}
	player, err := New(sender)
	if err != nil {
		t.Fatal(err)
	}
	source := newBlockedCloseSource()
	if err := player.Play(context.Background(), source); err != nil {
		t.Fatal(err)
	}
	select {
	case <-source.closeStarted:
	case <-time.After(time.Second):
		t.Fatal("playback never called Source.Close")
	}

	stopped := make(chan error, 1)
	go func() { stopped <- player.Stop() }()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatalf("Stop: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Stop hung on a blocked Source.Close")
	}
	if got := player.State(); got != Idle {
		t.Fatalf("State() = %v, want idle", got)
	}
	if err := player.Wait(); !errors.Is(err, ErrTeardownTimeout) {
		t.Fatalf("Wait() = %v, want ErrTeardownTimeout", err)
	}
	sender.mu.Lock()
	sawStop := len(sender.speaking) > 0 && sender.speaking[len(sender.speaking)-1] == 0
	sender.mu.Unlock()
	if !sawStop {
		t.Fatal("teardown skipped SetSpeaking(0) because Source.Close was blocked")
	}

	close(source.release)
}

type blockedSpeakingSender struct {
	mu             sync.Mutex
	stopStarted    chan struct{}
	releaseStop    chan struct{}
	once           sync.Once
	blockOnSilence bool
}

func (s *blockedSpeakingSender) SendOpus([]byte) error { return nil }

func (s *blockedSpeakingSender) SetSpeaking(flag voice.SpeakingFlag) error {
	if flag == 0 && s.blockOnSilence {
		s.once.Do(func() { close(s.stopStarted) })
		<-s.releaseStop
	}
	return nil
}

func TestPlayerStopIsBoundedWhenSenderBlocks(t *testing.T) {
	origTeardown, origStop := teardownTimeout, stopTimeout
	teardownTimeout = 50 * time.Millisecond
	stopTimeout = time.Second
	t.Cleanup(func() {
		teardownTimeout = origTeardown
		stopTimeout = origStop
	})

	sender := &blockedSpeakingSender{
		stopStarted:    make(chan struct{}),
		releaseStop:    make(chan struct{}),
		blockOnSilence: true,
	}
	player, err := New(sender)
	if err != nil {
		t.Fatal(err)
	}
	source := newBlockedCloseSource()
	close(source.release) // only SetSpeaking blocks in this test
	if err := player.Play(context.Background(), source); err != nil {
		t.Fatal(err)
	}
	select {
	case <-sender.stopStarted:
	case <-time.After(time.Second):
		t.Fatal("playback never called SetSpeaking(0)")
	}

	stopped := make(chan error, 1)
	go func() { stopped <- player.Stop() }()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatalf("Stop: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Stop hung on a blocked Sender.SetSpeaking")
	}
	if got := player.State(); got != Idle {
		t.Fatalf("State() = %v, want idle", got)
	}
	if err := player.Wait(); !errors.Is(err, ErrTeardownTimeout) {
		t.Fatalf("Wait() = %v, want ErrTeardownTimeout", err)
	}
	close(sender.releaseStop)
}

type blockedSendSender struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (s *blockedSendSender) SendOpus([]byte) error {
	s.once.Do(func() { close(s.entered) })
	<-s.release
	return nil
}

func (s *blockedSendSender) SetSpeaking(voice.SpeakingFlag) error { return nil }

func TestPlayerStopContextAbandonsBlockedSender(t *testing.T) {
	origTicker := newFrameTicker
	created := make(chan *fakeTicker, 1)
	newFrameTicker = func(time.Duration) frameTicker {
		ticker := newFakeTicker()
		created <- ticker
		return ticker
	}
	t.Cleanup(func() { newFrameTicker = origTicker })

	sender := &blockedSendSender{entered: make(chan struct{}), release: make(chan struct{})}
	player, err := New(sender)
	if err != nil {
		t.Fatal(err)
	}
	source := newSignalingSource([]byte{1})
	if err := player.Play(context.Background(), source); err != nil {
		t.Fatal(err)
	}
	ticker := <-created
	if frame := <-source.read; string(frame) != string([]byte{1}) {
		t.Fatalf("frame = %v", frame)
	}
	ticker.ch <- time.Now()
	select {
	case <-sender.entered:
	case <-time.After(time.Second):
		t.Fatal("SendOpus was never called")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := player.StopContext(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("StopContext() = %v, want context.DeadlineExceeded", err)
	}
	if got := player.State(); got != Idle {
		t.Fatalf("State() = %v, want idle after StopContext abandoned a blocked worker", got)
	}
	if err := player.Wait(); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Wait() = %v, want context.DeadlineExceeded", err)
	}

	close(sender.release)
	// Let the abandoned worker unwind before the test restores package globals.
	time.Sleep(20 * time.Millisecond)
}
