package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// testGatewayConn serves scripted payloads and records everything written to
// it. After the script is exhausted it either returns afterErr or blocks until
// Close is called.
type testGatewayConn struct {
	mu         sync.Mutex
	payloads   [][]byte
	index      int
	reads      int
	writes     [][]byte
	afterErr   error
	blockAfter bool
	closed     chan struct{}
	closeOnce  sync.Once
}

func newTestGatewayConn(payloads ...[]byte) *testGatewayConn {
	return &testGatewayConn{
		payloads: payloads,
		afterErr: errors.New("test: connection exhausted"),
		closed:   make(chan struct{}),
	}
}

func (c *testGatewayConn) Read() ([]byte, error) {
	c.mu.Lock()
	c.reads++
	if c.index < len(c.payloads) {
		data := c.payloads[c.index]
		c.index++
		c.mu.Unlock()
		return data, nil
	}
	block := c.blockAfter
	err := c.afterErr
	c.mu.Unlock()
	if block {
		<-c.closed
	}
	return nil, err
}

func (c *testGatewayConn) Write(data []byte) error {
	c.mu.Lock()
	c.writes = append(c.writes, append([]byte(nil), data...))
	c.mu.Unlock()
	return nil
}

func (c *testGatewayConn) Close() error {
	c.closeOnce.Do(func() { close(c.closed) })
	return nil
}

func (c *testGatewayConn) readCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reads
}

func (c *testGatewayConn) writtenPayloads() []GatewayPayload {
	c.mu.Lock()
	defer c.mu.Unlock()
	payloads := make([]GatewayPayload, 0, len(c.writes))
	for _, raw := range c.writes {
		var payload GatewayPayload
		if err := json.Unmarshal(raw, &payload); err == nil {
			payloads = append(payloads, payload)
		}
	}
	return payloads
}

func (c *testGatewayConn) hasWriteOp(op Opcode) bool {
	for _, payload := range c.writtenPayloads() {
		if payload.Op == op {
			return true
		}
	}
	return false
}

func testHelloPayload() []byte {
	return []byte(`{"op":10,"d":{"heartbeat_interval":2147483647}}`)
}

func testReadyPayload(sessionID, resumeURL string, seq int) []byte {
	data, err := json.Marshal(map[string]any{
		"session_id":         sessionID,
		"resume_gateway_url": resumeURL,
	})
	if err != nil {
		panic(err)
	}
	payload, err := json.Marshal(map[string]any{
		"op": 0,
		"t":  "READY",
		"s":  seq,
		"d":  json.RawMessage(data),
	})
	if err != nil {
		panic(err)
	}
	return payload
}

func waitForGatewayCondition(t *testing.T, cond func() bool, message string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	if !cond() {
		t.Fatal(message)
	}
}

func TestClient_ReadySessionAndResumeReconnect(t *testing.T) {
	first := newTestGatewayConn(
		testHelloPayload(),
		testReadyPayload("session-1", "wss://resume.example", 3),
	)
	first.afterErr = errors.New("drop")
	second := newTestGatewayConn(testHelloPayload())
	second.blockAfter = true

	c := NewClient(first, NewDispatcher())
	c.SetToken("token")
	c.GatewayURL = "wss://gateway.example"
	c.sleepFn = func(ctx context.Context, d time.Duration) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Millisecond):
			return nil
		}
	}

	var mu sync.Mutex
	var urls []string
	factoryCalls := 0
	c.ConnFactory = func(url string) (Connection, error) {
		mu.Lock()
		defer mu.Unlock()
		factoryCalls++
		urls = append(urls, url)
		if factoryCalls == 1 {
			return second, nil
		}
		return nil, errors.New("no more connections")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- c.Start(ctx) }()

	waitForGatewayCondition(t, func() bool {
		return second.hasWriteOp(OpcodeResume)
	}, "reconnected connection did not receive RESUME")

	session := c.getSession()
	if session == nil {
		t.Fatal("READY did not leave a session on the client")
	}
	if got := session.SessionID(); got != "session-1" {
		t.Errorf("session ID = %q, want session-1", got)
	}
	if got := session.ResumeURL(); got != "wss://resume.example/?encoding=json&v=10" {
		t.Errorf("resume URL = %q, want wss://resume.example/?encoding=json&v=10", got)
	}
	if got := session.Sequence(); got != 3 {
		t.Errorf("sequence = %d, want 3 from READY", got)
	}

	mu.Lock()
	recordedURLs := append([]string(nil), urls...)
	mu.Unlock()
	if len(recordedURLs) == 0 {
		t.Fatal("connection factory was not called")
	}
	if recordedURLs[0] != "wss://resume.example/?encoding=json&v=10" {
		t.Errorf("reconnect URL = %q, want the READY resume URL with gateway query", recordedURLs[0])
	}

	resumed := false
	for _, payload := range second.writtenPayloads() {
		if payload.Op != OpcodeResume {
			continue
		}
		var resume Resume
		if err := json.Unmarshal(payload.Data, &resume); err != nil {
			t.Fatalf("unmarshal RESUME data: %v", err)
		}
		if resume.SessionID != "session-1" || resume.Seq != 3 || resume.Token != "token" {
			t.Errorf("RESUME = %+v, want session-1 seq 3 with token", resume)
		}
		resumed = true
	}
	if !resumed {
		t.Fatal("second connection did not write a RESUME payload")
	}

	cancel()
	_ = second.Close()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Start returned %v after cancellation", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Start did not return after cancellation")
	}
}

func TestClient_ReadySessionFallsBackToGatewayURL(t *testing.T) {
	for _, tc := range []struct {
		name       string
		currentURL string
		gatewayURL string
		want       string
	}{
		{
			name:       "gateway URL",
			gatewayURL: "wss://gateway.example",
			want:       "wss://gateway.example/?encoding=json&v=10",
		},
		{
			name:       "current URL",
			currentURL: "wss://current.example",
			gatewayURL: "wss://gateway.example",
			want:       "wss://current.example/?encoding=json&v=10",
		},
		{
			name:       "gateway URL query preserved",
			gatewayURL: "wss://gateway.example/?encoding=json&v=10&compress=zlib-stream",
			want:       "wss://gateway.example/?compress=zlib-stream&encoding=json&v=10",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := newTestGatewayConn(testReadyPayload("session-fallback", "", 1))
			c := NewClient(conn, NewDispatcher())
			// Exercise lazy session creation for clients constructed without
			// NewClient's default session.
			c.Session = nil
			c.currentURL = tc.currentURL
			c.GatewayURL = tc.gatewayURL

			if err := c.readLoop(context.Background()); err == nil {
				t.Fatal("readLoop returned nil after the scripted connection ended")
			}

			session := c.getSession()
			if session == nil {
				t.Fatal("READY did not create a session")
			}
			if got := session.SessionID(); got != "session-fallback" {
				t.Errorf("session ID = %q, want session-fallback", got)
			}
			if got := session.ResumeURL(); got != tc.want {
				t.Errorf("resume URL = %q, want %q", got, tc.want)
			}
			if got := session.Sequence(); got != 1 {
				t.Errorf("sequence = %d, want 1", got)
			}
		})
	}
}

func TestReadLoop_ResumedMarksSessionEstablished(t *testing.T) {
	conn := newTestGatewayConn([]byte(`{"op":0,"t":"RESUMED","s":9,"d":{}}`))
	c := NewClient(conn, NewDispatcher())
	c.sessionEstablished.Store(false)

	if err := c.readLoop(context.Background()); err == nil {
		t.Fatal("readLoop returned nil after the scripted connection ended")
	}
	if !c.sessionEstablished.Load() {
		t.Fatal("RESUMED did not mark the session as established")
	}
	if got := c.getSession().Sequence(); got != 9 {
		t.Errorf("sequence = %d, want 9", got)
	}
}

func TestClient_StartReturnsIdentifyRateLimit(t *testing.T) {
	tracker := NewIdentifyTracker()
	tracker.Seed(0, time.Hour)

	conn := newTestGatewayConn(testHelloPayload())
	c := NewClient(conn, NewDispatcher())
	c.SetToken("token")
	c.IdentifyTracker = tracker

	var sleeps []time.Duration
	c.sleepFn = func(ctx context.Context, d time.Duration) error {
		sleeps = append(sleeps, d)
		return nil
	}
	factoryCalls := 0
	c.ConnFactory = func(string) (Connection, error) {
		factoryCalls++
		return newTestGatewayConn(), nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := c.Start(ctx)
	if !errors.Is(err, ErrIdentifyRateLimit) {
		t.Fatalf("Start error = %v, want ErrIdentifyRateLimit", err)
	}
	if factoryCalls != 0 {
		t.Errorf("connection factory called %d times, want 0 after terminal rate limit", factoryCalls)
	}
	if len(sleeps) != 0 {
		t.Errorf("Start slept %d times before returning rate limit error", len(sleeps))
	}
	select {
	case <-conn.closed:
	default:
		t.Error("connection was not closed on terminal rate limit error")
	}
}

func TestClient_StartBackoffOnConnectionFailures(t *testing.T) {
	initial := newTestGatewayConn()
	c := NewClient(initial, NewDispatcher())
	c.SetToken("token")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var delays []time.Duration
	c.sleepFn = func(ctx context.Context, d time.Duration) error {
		delays = append(delays, d)
		if len(delays) >= 3 {
			cancel()
			return ctx.Err()
		}
		return nil
	}

	factoryCalls := 0
	c.ConnFactory = func(string) (Connection, error) {
		factoryCalls++
		return nil, errors.New("dial failed")
	}

	err := c.Start(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Start error = %v, want context.Canceled", err)
	}
	if len(delays) != 3 {
		t.Fatalf("sleep count = %d, want 3", len(delays))
	}
	if !(delays[0] < delays[1] && delays[1] < delays[2]) {
		t.Errorf("delays = %v, want strictly increasing backoff across failed attempts", delays)
	}
	if factoryCalls != 2 {
		t.Errorf("factory calls = %d, want 2 before cancellation", factoryCalls)
	}
	if got := initial.readCount(); got != 1 {
		t.Errorf("initial connection read %d times, want 1 (no reads from closed connection)", got)
	}
}

func TestClient_StartBackoffResetsOnlyAfterReady(t *testing.T) {
	first := newTestGatewayConn(
		testHelloPayload(),
		testReadyPayload("session-1", "wss://resume.example", 1),
	)
	first.afterErr = errors.New("drop")
	second := newTestGatewayConn(testHelloPayload())
	second.afterErr = errors.New("drop")

	c := NewClient(first, NewDispatcher())
	c.SetToken("token")
	c.GatewayURL = "wss://gateway.example"

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var delays []time.Duration
	var urls []string
	c.sleepFn = func(ctx context.Context, d time.Duration) error {
		delays = append(delays, d)
		if len(delays) >= 3 {
			cancel()
			return ctx.Err()
		}
		return nil
	}
	factoryCalls := 0
	c.ConnFactory = func(url string) (Connection, error) {
		factoryCalls++
		urls = append(urls, url)
		if factoryCalls == 1 {
			return second, nil
		}
		return nil, errors.New("dial failed")
	}

	err := c.Start(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Start error = %v, want context.Canceled", err)
	}
	if len(delays) != 3 {
		t.Fatalf("sleep count = %d, want 3", len(delays))
	}
	// READY reset the attempt counter, so the first reconnect waits in the
	// attempt-0 window; the next failure, which never reached READY or RESUMED,
	// must back off to the attempt-1 window rather than resetting again.
	if delays[0] >= 2*time.Second {
		t.Errorf("first delay = %v, want attempt-0 backoff below 2s", delays[0])
	}
	if delays[1] < 2*time.Second {
		t.Errorf("second delay = %v, want attempt-1 backoff of at least 2s", delays[1])
	}
	if len(urls) == 0 || urls[0] != "wss://resume.example/?encoding=json&v=10" {
		t.Errorf("first reconnect URL = %v, want the READY resume URL with gateway query", urls)
	}
}

func TestClient_StartBackoffResetsAfterResumed(t *testing.T) {
	first := newTestGatewayConn(
		testHelloPayload(),
		[]byte(`{"op":0,"t":"RESUMED","s":1,"d":{}}`),
	)
	first.afterErr = errors.New("drop")
	second := newTestGatewayConn(testHelloPayload())
	second.afterErr = errors.New("drop")

	c := NewClient(first, NewDispatcher())
	c.SetToken("token")
	c.GatewayURL = "wss://gateway.example"
	session := NewSession()
	session.SetSessionID("session-resume")
	session.SetResumeURL("wss://resume.example")
	c.Session = session

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var delays []time.Duration
	c.sleepFn = func(ctx context.Context, d time.Duration) error {
		delays = append(delays, d)
		if len(delays) >= 3 {
			cancel()
			return ctx.Err()
		}
		return nil
	}
	factoryCalls := 0
	c.ConnFactory = func(string) (Connection, error) {
		factoryCalls++
		if factoryCalls == 1 {
			return second, nil
		}
		return nil, errors.New("dial failed")
	}

	err := c.Start(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Start error = %v, want context.Canceled", err)
	}
	if len(delays) != 3 {
		t.Fatalf("sleep count = %d, want 3", len(delays))
	}
	if delays[0] >= 2*time.Second {
		t.Errorf("first delay = %v, want attempt-0 backoff below 2s", delays[0])
	}
	if delays[1] < 2*time.Second {
		t.Errorf("second delay = %v, want attempt-1 backoff of at least 2s", delays[1])
	}
}

func TestClient_ConcurrentSendDuringReconnect(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	var created []*testGatewayConn
	track := func(conn *testGatewayConn) *testGatewayConn {
		mu.Lock()
		created = append(created, conn)
		mu.Unlock()
		return conn
	}

	first := track(newTestGatewayConn())
	first.blockAfter = true
	c := NewClient(first, NewDispatcher())
	c.SetToken("token")
	c.sleepFn = func(ctx context.Context, d time.Duration) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Millisecond):
			return nil
		}
	}
	c.ConnFactory = func(string) (Connection, error) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		conn := newTestGatewayConn()
		conn.blockAfter = true
		return track(conn), nil
	}

	done := make(chan error, 1)
	go func() { done <- c.Start(ctx) }()

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-ctx.Done():
					return
				default:
				}
				sendCtx, sendCancel := context.WithTimeout(ctx, 2*time.Millisecond)
				_ = c.Send(sendCtx, GatewayPayload{Op: OpcodeHeartbeat})
				sendCancel()
			}
		}()
	}

	for i := 0; i < 10; i++ {
		time.Sleep(2 * time.Millisecond)
		_ = c.CloseConn()
	}
	cancel()

	deadline := time.Now().Add(3 * time.Second)
	for {
		_ = c.CloseConn()
		mu.Lock()
		for _, conn := range created {
			_ = conn.Close()
		}
		mu.Unlock()
		select {
		case <-done:
			wg.Wait()
			return
		case <-time.After(5 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatal("Start did not return after cancellation")
		}
	}
}

func TestClient_InvalidSessionResumable(t *testing.T) {
	for _, tc := range []struct {
		name      string
		payload   []byte
		wantError error
	}{
		{
			name:      "resumable true",
			payload:   []byte(`{"op":9,"d":true}`),
			wantError: ErrInvalidSessionResumable,
		},
		{
			name:      "resumable false",
			payload:   []byte(`{"op":9,"d":false}`),
			wantError: ErrInvalidSession,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := NewClient(newTestGatewayConn(tc.payload), NewDispatcher())
			err := c.readLoop(context.Background())
			if !errors.Is(err, tc.wantError) {
				t.Fatalf("readLoop error = %v, want %v", err, tc.wantError)
			}
		})
	}
}

func TestReadLoop_SessionTimedOutInvalidatesSession(t *testing.T) {
	conn := newTestGatewayConn()
	conn.afterErr = &websocket.CloseError{Code: 4009, Text: "session timed out"}
	c := NewClient(conn, NewDispatcher())

	err := c.readLoop(context.Background())
	if !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("readLoop error = %v, want ErrInvalidSession for close code 4009", err)
	}
}

func TestClient_ReconnectURLForInvalidSession(t *testing.T) {
	session := NewSession()
	session.SetSessionID("session-1")
	session.SetResumeURL("wss://resume.example")

	c := NewClient(nil, NewDispatcher())
	c.Session = session
	c.GatewayURL = "wss://gateway.example"

	if got := c.reconnectURL(ErrInvalidSessionResumable); got != "wss://resume.example/?encoding=json&v=10" {
		t.Errorf("resumable invalid session URL = %q, want resume URL with gateway query", got)
	}
	if got := c.getSession().SessionID(); got != "session-1" {
		t.Errorf("resumable invalid session reset the session: session ID = %q", got)
	}

	if got := c.reconnectURL(ErrInvalidSession); got != "wss://gateway.example" {
		t.Errorf("invalid session URL = %q, want gateway URL", got)
	}
	if c.getSession().CanResume() {
		t.Error("invalid session did not reset resumable state")
	}
}
