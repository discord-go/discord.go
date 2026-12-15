package voice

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

// scriptedConn is a concurrency-safe fake websocket: it serves scripted
// messages, blocks when they run out, and unblocks Read on Close.
type scriptedConn struct {
	mu        sync.Mutex
	messages  [][]byte
	closed    chan struct{}
	closeOnce sync.Once
	closeErr  error
}

func newScriptedConn(messages ...[]byte) *scriptedConn {
	return &scriptedConn{
		messages: append([][]byte(nil), messages...),
		closed:   make(chan struct{}),
	}
}

func (c *scriptedConn) nextMessage() ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.messages) == 0 {
		return nil, false
	}
	msg := c.messages[0]
	c.messages = c.messages[1:]
	return msg, true
}

func (c *scriptedConn) Read() ([]byte, error) {
	_, msg, err := c.ReadMessage()
	return msg, err
}

func (c *scriptedConn) ReadMessage() (int, []byte, error) {
	if msg, ok := c.nextMessage(); ok {
		return MsgTypeText, msg, nil
	}
	<-c.closed
	return 0, nil, io.EOF
}

func (c *scriptedConn) Write([]byte) error {
	select {
	case <-c.closed:
		return errors.New("voice test connection closed")
	default:
		return nil
	}
}

func (c *scriptedConn) WriteBinary([]byte) error { return c.Write(nil) }

func (c *scriptedConn) Close() error {
	c.closeOnce.Do(func() { close(c.closed) })
	return c.closeErr
}

// fakeDaveSession records calls and reports readiness. Its methods are
// concurrency-safe so the race detector (and the concurrency test) can observe
// concurrent gateway events, SendOpus, and teardown.
type fakeDaveSession struct {
	mu           sync.Mutex
	ready        bool
	closeCalls   int
	encryptCalls int
	decryptCalls int
	closeOnce    sync.Once
	closed       chan struct{}
	events       chan string
}

func newFakeDaveSession(ready bool) *fakeDaveSession {
	return &fakeDaveSession{
		ready:  ready,
		closed: make(chan struct{}),
		events: make(chan string, 1024),
	}
}

func (s *fakeDaveSession) record(event string) {
	select {
	case s.events <- event:
	default:
	}
}

func (s *fakeDaveSession) MaxSupportedProtocolVersion() int { return 1 }
func (s *fakeDaveSession) Ready() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ready
}
func (s *fakeDaveSession) ShouldHoldFrames() bool { return !s.Ready() }
func (s *fakeDaveSession) Close() error {
	s.mu.Lock()
	s.closeCalls++
	s.mu.Unlock()
	s.closeOnce.Do(func() { close(s.closed) })
	return nil
}
func (s *fakeDaveSession) closeCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closeCalls
}
func (s *fakeDaveSession) SetChannelID(godave.ChannelID) {}
func (s *fakeDaveSession) AssignSsrcToCodec(uint32, godave.Codec) {
}
func (s *fakeDaveSession) MaxEncryptedFrameSize(n int) int { return n + 16 }
func (s *fakeDaveSession) Encrypt(_ uint32, frame, out []byte) (int, error) {
	s.mu.Lock()
	s.encryptCalls++
	s.mu.Unlock()
	if len(out) < len(frame) {
		return 0, errors.New("fake dave: output too small")
	}
	return copy(out, frame), nil
}
func (s *fakeDaveSession) MaxDecryptedFrameSize(_ godave.UserID, n int) int { return n }
func (s *fakeDaveSession) Decrypt(_ godave.UserID, frame, out []byte) (int, error) {
	s.mu.Lock()
	s.decryptCalls++
	s.mu.Unlock()
	return copy(out, frame), nil
}
func (s *fakeDaveSession) AddUser(id godave.UserID) {
	s.record("AddUser:" + string(id))
}
func (s *fakeDaveSession) RemoveUser(id godave.UserID) {
	s.record("RemoveUser:" + string(id))
}
func (s *fakeDaveSession) OnSelectProtocolAck(uint16) {
	s.record("SelectProtocolAck")
}
func (s *fakeDaveSession) OnDavePrepareTransition(uint16, uint16) {
	s.record("PrepareTransition")
}
func (s *fakeDaveSession) OnDaveExecuteTransition(uint16) {
	s.record("ExecuteTransition")
}
func (s *fakeDaveSession) OnDavePrepareEpoch(int, uint16) {
	s.record("PrepareEpoch")
}
func (s *fakeDaveSession) OnDaveMLSExternalSenderPackage([]byte) {
	s.record("ExternalSenderPackage")
}
func (s *fakeDaveSession) OnDaveMLSProposals([]byte) { s.record("Proposals") }
func (s *fakeDaveSession) OnDaveMLSPrepareCommitTransition(uint16, []byte) {
	s.record("PrepareCommitTransition")
}
func (s *fakeDaveSession) OnDaveMLSWelcome(uint16, []byte) {
	s.record("MLSWelcome")
}

func handshakeMessages(ip string, port int, heartbeatMS float64) [][]byte {
	return [][]byte{
		buildPayload(Hello, HelloData{HeartbeatInterval: heartbeatMS}),
		buildPayload(Ready, ReadyData{
			IP:    ip,
			Port:  port,
			SSRC:  1234,
			Modes: []string{"aead_aes256_gcm_rtpsize"},
		}),
		buildPayload(SessionDescription, SessionDescriptionData{
			Mode:                "aead_aes256_gcm_rtpsize",
			SecretKey:           make([]byte, 32),
			DaveProtocolVersion: 1,
		}),
	}
}

func gatewayEventMessage(n int) []byte {
	switch n % 5 {
	case 0:
		return buildPayload(ClientsConnect, map[string]any{"user_ids": []string{"42"}})
	case 1:
		return buildPayload(ClientDisconnect, map[string]any{"user_id": "42"})
	case 2:
		return buildPayload(DavePrepareTransition, map[string]any{
			"transition_id":    7,
			"protocol_version": 1,
		})
	case 3:
		return buildPayload(DaveExecuteTransition, map[string]any{
			"transition_id":    7,
			"protocol_version": 1,
		})
	default:
		return buildPayload(DavePrepareEpoch, map[string]any{
			"epoch":            1,
			"protocol_version": 1,
		})
	}
}

func waitForGatewayEvent(t *testing.T, events <-chan string) string {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case event := <-events:
			if event != "SelectProtocolAck" {
				return event
			}
		case <-deadline:
			t.Fatal("timed out waiting for a DAVE gateway event")
		}
	}
}

func waitForState(t *testing.T, c *Client, want ConnectionState) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if c.GetState() == want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("state = %v, want %v", c.GetState(), want)
}

// TestVoiceReconnectSendOpusAndDaveEventsConcurrent exercises the lifecycle
// fix: Reconnect must preserve the DAVE session without ever exposing a nil
// session that lets SendOpus emit a plaintext frame, while the new websocket's
// reader keeps pumping gateway events into that session.
func TestVoiceReconnectSendOpusAndDaveEventsConcurrent(t *testing.T) {
	ip, port, cleanup := startLocalUDPServer(t)
	defer cleanup()

	c := NewClient(newScriptedConn(handshakeMessages(ip, port, 1000)...), 1, 2, 3)
	c.Token = "test-bypass"
	c.Endpoint = "test-endpoint"
	var connectionIndex atomic.Int32
	c.ConnFactory = func(string) (Connection, error) {
		idx := int(connectionIndex.Add(1))
		messages := append(handshakeMessages(ip, port, 1000), gatewayEventMessage(idx))
		return newScriptedConn(messages...), nil
	}
	if err := c.Connect(context.Background()); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	fake := newFakeDaveSession(false)
	c.mu.Lock()
	oldDave := c.DaveSession
	c.DaveSession = fake
	c.mu.Unlock()
	if oldDave != nil {
		_ = oldDave.Close()
	}

	var successfulSends atomic.Int32
	stop := make(chan struct{})
	var senders sync.WaitGroup
	for i := 0; i < 4; i++ {
		senders.Add(1)
		go func() {
			defer senders.Done()
			frame := []byte{0xF8, 0xFF, 0xFE}
			for {
				select {
				case <-stop:
					return
				default:
				}
				if err := c.SendOpus(frame); err == nil {
					successfulSends.Add(1)
				}
			}
		}()
	}

	for i := 0; i < 20; i++ {
		if err := c.Reconnect(context.Background()); err != nil {
			t.Fatalf("Reconnect %d: %v", i, err)
		}
		c.mu.Lock()
		session := c.DaveSession
		c.mu.Unlock()
		if session != fake {
			t.Fatalf("Reconnect %d replaced/cleared the preserved DAVE session", i)
		}
		waitForGatewayEvent(t, fake.events)
	}

	close(stop)
	senders.Wait()

	// The fake session reports !Ready, so every connected SendOpus must be
	// refused. A successful send would mean a plaintext frame slipped out while
	// the DAVE session was nil or bypassed.
	if got := successfulSends.Load(); got != 0 {
		t.Fatalf("%d SendOpus calls succeeded while the DAVE session was not ready", got)
	}
	if calls := fake.closeCount(); calls != 0 {
		t.Fatalf("Reconnect closed the preserved DAVE session %d times", calls)
	}
	select {
	case <-fake.closed:
		t.Fatal("Reconnect closed the preserved DAVE session")
	default:
	}
	if calls := connectionIndex.Load(); calls != 20 {
		t.Fatalf("ConnFactory calls = %d, want 20", calls)
	}

	if err := c.Disconnect(); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	select {
	case <-fake.closed:
	case <-time.After(time.Second):
		t.Fatal("Disconnect did not close the DAVE session")
	}
	if calls := fake.closeCount(); calls != 1 {
		t.Fatalf("DAVE session closed %d times, want 1", calls)
	}
	if c.GetState() != StateIdle {
		t.Fatalf("state = %v, want Idle", c.GetState())
	}
}

// TestVoiceZombieHeartbeatTearsDownWebsocketAndDAVE verifies that zombie
// detection runs the shared teardown rather than only closing UDP and leaving
// the websocket, reader, and DAVE session alive.
func TestVoiceZombieHeartbeatTearsDownWebsocketAndDAVE(t *testing.T) {
	ip, port, cleanup := startLocalUDPServer(t)
	defer cleanup()

	conn := newScriptedConn(handshakeMessages(ip, port, 50)...)
	c := NewClient(conn, 1, 2, 3)
	c.Token = "test-bypass"
	if err := c.Connect(context.Background()); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	fake := newFakeDaveSession(true)
	c.mu.Lock()
	oldDave := c.DaveSession
	c.DaveSession = fake
	c.mu.Unlock()
	if oldDave != nil {
		_ = oldDave.Close()
	}

	select {
	case <-conn.closed:
	case <-time.After(3 * time.Second):
		t.Fatal("zombie heartbeat detection did not close the websocket")
	}
	select {
	case <-fake.closed:
	case <-time.After(time.Second):
		t.Fatal("zombie heartbeat detection did not close the DAVE session")
	}
	waitForState(t, c, StateIdle)
	if calls := fake.closeCount(); calls != 1 {
		t.Fatalf("DAVE session closed %d times, want 1", calls)
	}

	// The client must be reusable: Connect on a fresh socket starts exactly one
	// reader for the new generation.
	fresh := newScriptedConn(handshakeMessages(ip, port, 1000)...)
	c.mu.Lock()
	c.Conn = fresh
	c.mu.Unlock()
	if err := c.Connect(context.Background()); err != nil {
		t.Fatalf("re-Connect after zombie teardown: %v", err)
	}
	defer func() { _ = c.Disconnect() }()
	waitForState(t, c, StateConnected)
}
