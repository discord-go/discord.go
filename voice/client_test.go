package voice

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/discord-go/discord.go/dave-go/godave"
	"github.com/discord-go/discord.go/snowflake"
)

func TestAudioReadLoopContinuesAfterIdleTimeout(t *testing.T) {
	var key [32]byte
	block, err := aes.NewCipher(key[:])
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	header := NewRTPHeader(42, 960, 99)
	packet, err := EncryptAEAD(key, header.Marshal(), []byte{1, 2, 3}, 1)
	if err != nil {
		t.Fatal(err)
	}
	c := NewClient(&mockConn{}, 1, 2, 3)
	c.UDP = &UDPConnection{}
	c.aead = aead
	c.SSRCUsers[99] = "speaker"
	var received int
	c.OnAudioPacket = func(user string, sequence uint16, _ uint32, data []byte) {
		received++
		if user != "speaker" || sequence != 42 || string(data) != string([]byte{1, 2, 3}) {
			t.Errorf("unexpected audio packet: %q %d %v", user, sequence, data)
		}
	}
	reads := 0
	c.audioReadLoopWithReader(func(*UDPConnection) ([]byte, error) {
		reads++
		switch reads {
		case 1:
			return nil, &net.OpError{Op: "read", Err: os.ErrDeadlineExceeded}
		case 2:
			return packet, nil
		default:
			return nil, io.EOF
		}
	})
	if received != 1 || reads != 3 {
		t.Fatalf("received %d packets after %d reads", received, reads)
	}
}

func TestAudioReadLoopTrimsRTPPaddingFromDecryptedRtpsizePayload(t *testing.T) {
	var key [32]byte
	block, err := aes.NewCipher(key[:])
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}

	header := NewRTPHeader(7, 960, 99)
	header.Padding = true
	opus := []byte{0x11, 0x22, 0x33}
	// RFC 3550 padding: trailing padding bytes whose final byte is the count,
	// including the count byte itself. It is part of the encrypted RTP payload.
	plaintext := append(append([]byte(nil), opus...), 0x00, 0x00, 0x00, 0x04)
	packet, err := EncryptAEAD(key, header.Marshal(), plaintext, 5)
	if err != nil {
		t.Fatal(err)
	}

	c := NewClient(&mockConn{}, 1, 2, 3)
	c.UDP = &UDPConnection{}
	c.aead = aead
	c.SSRCUsers[99] = "speaker"
	received := 0
	c.OnAudioPacket = func(user string, sequence uint16, _ uint32, data []byte) {
		received++
		if user != "speaker" || sequence != 7 || string(data) != string(opus) {
			t.Errorf("unexpected audio packet: %q %d %v", user, sequence, data)
		}
	}
	reads := 0
	c.audioReadLoopWithReader(func(*UDPConnection) ([]byte, error) {
		reads++
		if reads == 1 {
			return packet, nil
		}
		return nil, io.EOF
	})
	if received != 1 {
		t.Fatalf("received %d padded packets, want 1", received)
	}
}

func TestVoiceHandshakeContextUsesDefaultOrCallerDeadline(t *testing.T) {
	before := time.Now()
	ctx, cancel := voiceHandshakeContext(context.Background())
	after := time.Now()
	deadline, ok := ctx.Deadline()
	if !ok || deadline.Before(before.Add(30*time.Second)) || deadline.After(after.Add(30*time.Second)) {
		t.Fatalf("default handshake deadline = %v, present = %v", deadline, ok)
	}
	cancel()
	parent, stopParent := context.WithTimeout(context.Background(), time.Minute)
	defer stopParent()
	ctx, cancel = voiceHandshakeContext(parent)
	defer cancel()
	got, _ := ctx.Deadline()
	want, _ := parent.Deadline()
	if !got.Equal(want) {
		t.Fatalf("handshake deadline = %v, want caller deadline %v", got, want)
	}
}

func TestAudioReadLoopStopsWhenUDPConnectionIsReplaced(t *testing.T) {
	c := NewClient(&mockConn{}, 1, 2, 3)
	c.UDP = &UDPConnection{}
	reads := 0
	c.audioReadLoopWithReader(func(*UDPConnection) ([]byte, error) {
		reads++
		if reads > 1 {
			return nil, io.EOF
		}
		c.mu.Lock()
		c.UDP = &UDPConnection{}
		c.mu.Unlock()
		return nil, &net.OpError{Op: "read", Err: os.ErrDeadlineExceeded}
	})
	if reads != 1 {
		t.Fatalf("old audio loop read the replacement connection: %d reads", reads)
	}
}

type transitionSession struct {
	godave.Session
	id uint16
}

type invalidEncryptSession struct{ godave.Session }

func (*invalidEncryptSession) Ready() bool                                 { return true }
func (*invalidEncryptSession) MaxEncryptedFrameSize(int) int               { return 32 }
func (*invalidEncryptSession) Encrypt(uint32, []byte, []byte) (int, error) { return 0, nil }

func TestSendOpusRejectsEmptyDAVEOutput(t *testing.T) {
	block, err := aes.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	client := NewClient(&mockConn{}, 1, 2, 3)
	client.UDP, err = NewUDPConnection("127.0.0.1", 12345, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer client.UDP.Close()
	client.aead = aead
	client.DaveSession = &invalidEncryptSession{}
	if err := client.SendOpus([]byte{1, 2, 3}); err == nil {
		t.Fatal("empty DAVE output must not be sent as plaintext")
	}
}

func (s *transitionSession) OnDaveExecuteTransition(id uint16) { s.id = id }

func TestDaveReadLoopPassesTransitionID(t *testing.T) {
	conn := &mockConn{readData: [][]byte{buildPayload(DaveExecuteTransition, map[string]any{
		"transition_id":    42,
		"protocol_version": 1,
	})}}
	session := &transitionSession{}
	client := NewClient(conn, 1, 2, 3)
	client.DaveSession = session
	client.daveReadLoop()
	if session.id != 42 {
		t.Fatalf("execute transition ID = %d, want 42", session.id)
	}
}

type mockConn struct {
	readData [][]byte
	readErrs []error
	readIdx  int

	writeData [][]byte
	writeErr  error
	closeErr  error
	closed    bool
	blockRead chan struct{}
}

type blockingVoiceConn struct {
	closed chan struct{}
}

type closeTrackingVoiceConn struct {
	*mockConn
	closedNotify chan struct{}
	once         sync.Once
}

func (c *closeTrackingVoiceConn) Close() error {
	c.once.Do(func() {
		_ = c.mockConn.Close()
		close(c.closedNotify)
	})
	return nil
}

func (c *blockingVoiceConn) Read() ([]byte, error) {
	<-c.closed
	return nil, errors.New("closed")
}
func (c *blockingVoiceConn) ReadMessage() (int, []byte, error) {
	data, err := c.Read()
	return MsgTypeText, data, err
}
func (c *blockingVoiceConn) Write([]byte) error       { return nil }
func (c *blockingVoiceConn) WriteBinary([]byte) error { return nil }
func (c *blockingVoiceConn) Close() error {
	select {
	case <-c.closed:
	default:
		close(c.closed)
	}
	return nil
}

func (m *mockConn) Read() ([]byte, error) {
	if m.readIdx >= len(m.readData) {
		if m.blockRead != nil {
			<-m.blockRead
		}
		if m.readIdx < len(m.readData)+len(m.readErrs) {
			err := m.readErrs[m.readIdx-len(m.readData)]
			m.readIdx++
			return nil, err
		}
		return nil, errors.New("EOF")
	}
	data := m.readData[m.readIdx]
	m.readIdx++
	return data, nil
}

func (m *mockConn) Write(data []byte) error {
	if m.writeErr != nil {
		return m.writeErr
	}
	m.writeData = append(m.writeData, data)
	return nil
}

func (m *mockConn) Close() error {
	m.closed = true
	return m.closeErr
}

func (m *mockConn) ReadMessage() (int, []byte, error) {
	data, err := m.Read()
	return MsgTypeText, data, err
}

func (m *mockConn) WriteBinary(data []byte) error {
	return m.Write(data)
}

func startLocalUDPServer(t *testing.T) (string, int, func()) {
	serverAddr, err := net.ResolveUDPAddr("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serverConn, err := net.ListenUDP("udp", serverAddr)
	if err != nil {
		t.Fatal(err)
	}

	serverPort := serverConn.LocalAddr().(*net.UDPAddr).Port
	done := make(chan struct{})

	go func() {
		buf := make([]byte, 2048)
		for {
			select {
			case <-done:
				return
			default:
			}
			serverConn.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
			n, addr, err := serverConn.ReadFromUDP(buf)
			if err != nil {
				continue
			}
			if n == 74 {
				resp := make([]byte, 74)
				copy(resp[8:], []byte("127.0.0.1"))
				resp[72] = byte(12345 >> 8)
				resp[73] = byte(12345 & 0xFF)
				serverConn.WriteToUDP(resp, addr)
			}
		}
	}()

	return "127.0.0.1", serverPort, func() {
		close(done)
		serverConn.Close()
	}
}

func buildPayload(op int, data interface{}) []byte {
	b, _ := json.Marshal(data)
	p, _ := json.Marshal(Payload{Op: op, Data: b})
	return p
}

func TestNewClient(t *testing.T) {
	conn := &mockConn{}
	guildID := snowflake.ID(1)
	channelID := snowflake.ID(2)
	userID := snowflake.ID(3)

	c := NewClient(conn, guildID, channelID, userID)

	if c.Conn != conn {
		t.Error("expected Conn to be set")
	}
	if c.GuildID != guildID {
		t.Errorf("expected GuildID %v, got %v", guildID, c.GuildID)
	}
	if c.ChannelID != channelID {
		t.Errorf("expected ChannelID %v, got %v", channelID, c.ChannelID)
	}
	if c.UserID != userID {
		t.Errorf("expected UserID %v, got %v", userID, c.UserID)
	}
	if c.State != StateIdle {
		t.Errorf("expected State %v, got %v", StateIdle, c.State)
	}
}

func TestClient_ConnectNegotiatedVersionZero(t *testing.T) {
	ip, port, cleanup := startLocalUDPServer(t)
	defer cleanup()

	conn := &mockConn{
		readData: [][]byte{
			buildPayload(Hello, HelloData{HeartbeatInterval: 1000}),
			buildPayload(Ready, ReadyData{IP: ip, Port: port, SSRC: 1234, Modes: []string{"aead_aes256_gcm_rtpsize"}}),
			buildPayload(SessionDescription, SessionDescriptionData{SecretKey: make([]byte, 32)}),
		},
		blockRead: make(chan struct{}),
	}
	defer close(conn.blockRead)
	c := NewClient(conn, snowflake.ID(1), snowflake.ID(2), snowflake.ID(3))
	c.Token = "test-negotiated-version-zero"

	err := c.Connect(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if shouldHoldDAVEFrames(c.DaveSession) {
		t.Fatal("negotiated version zero must not wait for an MLS epoch")
	}
	if err := c.SendOpus([]byte{0xf8, 0xff, 0xfe}); err != nil {
		t.Fatalf("send on version zero: %v", err)
	}

	if c.State != StateConnected {
		t.Errorf("expected State %v, got %v", StateConnected, c.State)
	}
	if len(conn.writeData) < 2 {
		t.Fatalf("expected at least 2 writes, got %d", len(conn.writeData))
	}

	var p Payload
	json.Unmarshal(conn.writeData[0], &p)
	if p.Op != Identify {
		t.Errorf("expected Identify, got %d", p.Op)
	}
	json.Unmarshal(conn.writeData[1], &p)
	if p.Op != SelectProtocol {
		t.Errorf("expected SelectProtocol, got %d", p.Op)
	}
}

func TestConnectContextCancellationAfterSuccessKeepsConnection(t *testing.T) {
	ip, port, cleanup := startLocalUDPServer(t)
	defer cleanup()
	conn := &closeTrackingVoiceConn{mockConn: &mockConn{
		readData: [][]byte{
			buildPayload(Hello, HelloData{HeartbeatInterval: 1000}),
			buildPayload(Ready, ReadyData{IP: ip, Port: port, SSRC: 1234, Modes: []string{"aead_aes256_gcm_rtpsize"}}),
			buildPayload(SessionDescription, SessionDescriptionData{SecretKey: make([]byte, 32)}),
		},
		blockRead: make(chan struct{}),
	}, closedNotify: make(chan struct{})}
	defer close(conn.blockRead)
	c := NewClient(conn, 1, 2, 3)
	c.Token = "test-negotiated-version-zero"
	ctx, cancel := context.WithCancel(context.Background())
	if err := c.Connect(ctx); err != nil {
		cancel()
		t.Fatal(err)
	}
	defer c.Disconnect()
	cancel()
	select {
	case <-conn.closedNotify:
		t.Fatal("canceling the completed handshake closed the voice connection")
	case <-time.After(30 * time.Millisecond):
	}
}

func TestClient_Connect_NotIdle(t *testing.T) {
	conn := &mockConn{}
	c := NewClient(conn, snowflake.ID(1), snowflake.ID(2), snowflake.ID(3))
	c.State = StateConnected

	err := c.Connect(context.Background())
	if err == nil {
		t.Fatal("expected error for non-idle state")
	}
	if err.Error() != "voice: client is not idle" {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestClient_Connect_ContextCancelled(t *testing.T) {
	conn := &mockConn{}
	c := NewClient(conn, snowflake.ID(1), snowflake.ID(2), snowflake.ID(3))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := c.Connect(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("expected context.Canceled, got %v", err)
	}
	if c.State != StateIdle {
		t.Errorf("expected State %v after cancelled connect, got %v", StateIdle, c.State)
	}
}

func TestClient_Connect_CancellationInterruptsBlockedRead(t *testing.T) {
	conn := &blockingVoiceConn{closed: make(chan struct{})}
	c := NewClient(conn, snowflake.ID(1), snowflake.ID(2), snowflake.ID(3))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Connect(ctx) }()

	select {
	case <-time.After(20 * time.Millisecond):
		cancel()
	case err := <-done:
		t.Fatalf("Connect returned before cancellation: %v", err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Connect error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Connect did not unblock after cancellation")
	}
	if c.State != StateIdle {
		t.Fatalf("state = %v, want idle", c.State)
	}
}

func TestClient_Connect_WriteError(t *testing.T) {
	conn := &mockConn{
		readData: [][]byte{
			buildPayload(Hello, HelloData{HeartbeatInterval: 1000}),
		},
		writeErr: errors.New("write failed"),
	}
	c := NewClient(conn, snowflake.ID(1), snowflake.ID(2), snowflake.ID(3))

	err := c.Connect(context.Background())
	if err == nil {
		t.Fatal("expected write error")
	}
	if err.Error() != "write failed" {
		t.Errorf("unexpected error: %v", err)
	}
	if c.State != StateIdle {
		t.Errorf("expected State %v after write error, got %v", StateIdle, c.State)
	}
}

func TestClient_Disconnect(t *testing.T) {
	conn := &mockConn{}
	c := NewClient(conn, snowflake.ID(1), snowflake.ID(2), snowflake.ID(3))
	c.State = StateConnected
	c.cancelHB = func() {}
	c.UDP, _ = NewUDPConnection("127.0.0.1", 12345, 1234)

	err := c.Disconnect()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if c.State != StateIdle {
		t.Errorf("expected State %v, got %v", StateIdle, c.State)
	}
	if !conn.closed {
		t.Error("expected connection to be closed")
	}
}

func TestClient_Disconnect_AlreadyIdle(t *testing.T) {
	conn := &mockConn{}
	c := NewClient(conn, snowflake.ID(1), snowflake.ID(2), snowflake.ID(3))

	err := c.Disconnect()
	if err == nil {
		t.Fatal("expected error for idle disconnect")
	}
	if err.Error() != "voice: client is already idle" {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestClient_Disconnect_CloseError(t *testing.T) {
	conn := &mockConn{closeErr: errors.New("close failed")}
	c := NewClient(conn, snowflake.ID(1), snowflake.ID(2), snowflake.ID(3))
	c.State = StateConnected
	c.cancelHB = func() {}

	err := c.Disconnect()
	if err == nil {
		t.Fatal("expected close error")
	}
	if err.Error() != "close failed" {
		t.Errorf("unexpected error: %v", err)
	}
	if c.State != StateIdle {
		t.Errorf("expected State %v, got %v", StateIdle, c.State)
	}
}

func TestClient_Reconnect_NotConnected(t *testing.T) {
	conn := &mockConn{}
	c := NewClient(conn, snowflake.ID(1), snowflake.ID(2), snowflake.ID(3))

	err := c.Reconnect(context.Background())
	if err == nil {
		t.Fatal("expected error for non-connected reconnect")
	}
	if err.Error() != "voice: client is not connected" {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestClient_Reconnect_CloseError(t *testing.T) {
	conn := &mockConn{closeErr: errors.New("close error")}
	c := NewClient(conn, snowflake.ID(1), snowflake.ID(2), snowflake.ID(3))
	c.State = StateConnected
	c.cancelHB = func() {}

	err := c.Reconnect(context.Background())
	if err == nil {
		t.Fatal("expected close error")
	}
	if err.Error() != "close error" {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestClient_SetSession(t *testing.T) {
	conn := &mockConn{}
	c := NewClient(conn, snowflake.ID(1), snowflake.ID(2), snowflake.ID(3))

	c.SetSession("session-123", "token-abc", "us-west.discord.gg")

	if c.SessionID != "session-123" {
		t.Errorf("expected SessionID %q, got %q", "session-123", c.SessionID)
	}
	if c.Token != "token-abc" {
		t.Errorf("expected Token %q, got %q", "token-abc", c.Token)
	}
	if c.Endpoint != "us-west.discord.gg" {
		t.Errorf("expected Endpoint %q, got %q", "us-west.discord.gg", c.Endpoint)
	}
}

func TestClient_GetState(t *testing.T) {
	conn := &mockConn{}
	c := NewClient(conn, snowflake.ID(1), snowflake.ID(2), snowflake.ID(3))

	if got := c.GetState(); got != StateIdle {
		t.Errorf("expected State %v, got %v", StateIdle, got)
	}

	c.State = StateConnected
	if got := c.GetState(); got != StateConnected {
		t.Errorf("expected State %v, got %v", StateConnected, got)
	}
}
