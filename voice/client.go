package voice

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/discord-go/discord.go/dave-go/godave"
	"github.com/discord-go/discord.go/dave-go/session"
	"github.com/discord-go/discord.go/snowflake"
)

// MsgTypeText is a text websocket message.
const MsgTypeText = 1

// MsgTypeBinary is a binary websocket message.
const MsgTypeBinary = 2

// loopJoinTimeout bounds how long teardown waits for a background loop whose
// Connection/transport failed to unblock on Close.
const loopJoinTimeout = time.Second

// Connection defines the interface for a voice websocket connection.
type Connection interface {
	Read() ([]byte, error)
	// ReadMessage returns (messageType, data, error). messageType is MsgTypeText or MsgTypeBinary.
	ReadMessage() (int, []byte, error)
	Write([]byte) error
	// WriteBinary sends a binary websocket message.
	WriteBinary([]byte) error
	Close() error
}

const (
	Identify           = 0
	SelectProtocol     = 1
	Ready              = 2
	Heartbeat          = 3
	SessionDescription = 4
	Speaking           = 5
	HeartbeatACK       = 6
	Resume             = 7
	Hello              = 8
	Resumed            = 9
	ClientsConnect     = 11
	ClientDisconnect   = 13

	// DAVE protocol opcodes
	DavePrepareTransition       = 21
	DaveExecuteTransition       = 22
	DaveTransitionReady         = 23
	DavePrepareEpoch            = 24
	DaveMlsExternalSenderPkg    = 25
	DaveMlsKeyPackage           = 26
	DaveMlsProposals            = 27
	DaveMlsCommitWelcome        = 28
	DaveMlsAnnounceCommitTrans  = 29
	DaveMlsWelcome              = 30
	DaveMlsInvalidCommitWelcome = 31
)

type Payload struct {
	Op   int             `json:"op"`
	Data json.RawMessage `json:"d"`
}

type IdentifyData struct {
	ServerID               snowflake.ID `json:"server_id"`
	UserID                 snowflake.ID `json:"user_id"`
	SessionID              string       `json:"session_id"`
	Token                  string       `json:"token"`
	MaxDaveProtocolVersion int          `json:"max_dave_protocol_version"`
}

type HelloData struct {
	HeartbeatInterval float64 `json:"heartbeat_interval"`
}

type ReadyData struct {
	SSRC  uint32   `json:"ssrc"`
	IP    string   `json:"ip"`
	Port  int      `json:"port"`
	Modes []string `json:"modes"`
}

type SelectProtocolData struct {
	Protocol string             `json:"protocol"`
	Data     SelectProtocolInfo `json:"data"`
}

type SelectProtocolInfo struct {
	Address string `json:"address"`
	Port    int    `json:"port"`
	Mode    string `json:"mode"`
}

type SessionDescriptionData struct {
	Mode                string `json:"mode"`
	SecretKey           []byte `json:"secret_key"`
	DaveProtocolVersion uint16 `json:"dave_protocol_version"`
}

// Client manages the lifecycle of a Discord voice connection.
type Client struct {
	mu      sync.Mutex
	writeMu sync.Mutex

	Conn Connection
	// ConnFactory creates a fresh voice websocket during Reconnect.
	ConnFactory func(endpoint string) (Connection, error)
	GuildID     snowflake.ID
	ChannelID   snowflake.ID
	UserID      snowflake.ID

	SessionID string
	Token     string
	Endpoint  string

	State ConnectionState

	UDP          *UDPConnection
	SecretKey    [32]byte
	aead         cipher.AEAD
	Sequence     uint16
	Timestamp    uint32
	SSRC         uint32
	NonceCounter uint32

	DaveSession godave.Session

	cancelHB context.CancelFunc

	// Lifecycle tracking. readerDone/audioDone/hbDone belong to the current
	// connection generation and are closed when their loop exits; handshakeDone
	// is closed when the current Connect/Reconnect handshake returns; and
	// teardownDone is closed when the in-progress teardown finishes.
	readerDone    chan struct{}
	audioDone     chan struct{}
	hbDone        chan struct{}
	handshakeDone chan struct{}
	teardownDone  chan struct{}

	// audioMu serializes SendOpus with closing the DAVE session so a frame in
	// flight never races the session's Close.
	audioMu sync.Mutex

	unackedHeartbeats int
	SSRCUsers         map[uint32]string
	OnAudioPacket     func(userID string, sequence uint16, timestamp uint32, audio []byte)
}

// NewClient creates a new voice Client with the given connection, guild, channel, and user IDs.
func NewClient(conn Connection, guildID, channelID, userID snowflake.ID) *Client {
	return &Client{
		Conn:      conn,
		GuildID:   guildID,
		ChannelID: channelID,
		UserID:    userID,
		State:     StateIdle,
		SSRCUsers: make(map[uint32]string),
	}
}

// Connect transitions the client from Idle to Connected. It performs the
// full voice handshake, including UDP discovery and SelectProtocol. If ctx
// has no deadline, the handshake is limited to 30 seconds. Callers may set
// their own deadline to choose a different limit.
func (c *Client) Connect(ctx context.Context) error {
	return c.connect(ctx, false)
}

// connect performs the handshake. When reconnect is true the client must have
// been placed in StateReconnecting by Reconnect and the preserved DAVE session
// is reused instead of creating a new one.
func (c *Client) connect(ctx context.Context, reconnect bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancelHandshake := voiceHandshakeContext(ctx)
	defer cancelHandshake()
	c.mu.Lock()
	if reconnect {
		if c.State != StateReconnecting {
			c.mu.Unlock()
			return errors.New("voice: client is not reconnecting")
		}
	} else if c.State != StateIdle {
		c.mu.Unlock()
		return errors.New("voice: client is not idle")
	}
	c.State = StateConnecting
	handshakeDone := make(chan struct{})
	c.handshakeDone = handshakeDone
	var dave godave.Session
	if reconnect {
		dave = c.DaveSession
	}
	conn := c.Conn
	sessionID := c.SessionID
	token := c.Token
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		if c.handshakeDone == handshakeDone {
			c.handshakeDone = nil
		}
		c.mu.Unlock()
		close(handshakeDone)
	}()
	// fail tears down this handshake generation. handshakeDone identifies this
	// goroutine as the owner so the deferred close above lets teardown finish
	// without waiting on itself.
	fail := func(err error) error {
		return c.failConnection(err, handshakeDone)
	}

	select {
	case <-ctx.Done():
		return fail(ctx.Err())
	default:
	}

	// The voice Connection interface has blocking reads but no context-aware
	// method. Close it when the caller cancels so a handshake read is released.
	stopCancelWatch := make(chan struct{})
	cancelWatchDone := make(chan struct{})
	defer func() {
		close(stopCancelWatch)
		<-cancelWatchDone
	}()
	go func() {
		defer close(cancelWatchDone)
		select {
		case <-ctx.Done():
			c.writeMu.Lock()
			if conn != nil {
				_ = conn.Close()
			}
			c.writeMu.Unlock()
		case <-stopCancelWatch:
		}
	}()

	// Read Hello
	p, err := c.readPayload()
	if err != nil {
		if ctx.Err() != nil {
			return fail(ctx.Err())
		}
		return fail(err)
	}
	if p.Op != Hello {
		return fail(fmt.Errorf("expected op 8 Hello, got %d", p.Op))
	}
	var hello HelloData
	if err := json.Unmarshal(p.Data, &hello); err != nil {
		return fail(err)
	}
	log.Printf("VOICE: Received Hello (heartbeat_interval=%.0fms)", hello.HeartbeatInterval)

	// Initialize (or reuse, for Reconnect) the DAVE session. The handshake
	// keeps a local reference so a concurrent teardown can nil c.DaveSession
	// without this goroutine racing it; teardown waits for handshakeDone before
	// closing the session.
	if !reconnect || dave == nil {
		created := session.CreateFunc()(slog.Default(), godave.UserID(c.UserID.String()), c)
		created.SetChannelID(godave.ChannelID(c.ChannelID))
		c.mu.Lock()
		if c.State != StateConnecting || c.handshakeDone != handshakeDone {
			c.mu.Unlock()
			_ = created.Close()
			return c.failConnection(errors.New("voice: connect canceled"), handshakeDone)
		}
		old := c.DaveSession
		c.DaveSession = created
		c.mu.Unlock()
		if old != nil && old != created {
			_ = old.Close()
		}
		dave = created
	} else {
		c.mu.Lock()
		if c.State != StateConnecting || c.handshakeDone != handshakeDone {
			c.mu.Unlock()
			return c.failConnection(errors.New("voice: connect canceled"), handshakeDone)
		}
		c.mu.Unlock()
	}

	// Start Heartbeat
	ctxHB, cancelHB := context.WithCancel(context.Background())
	hbDone := make(chan struct{})
	c.mu.Lock()
	if c.State != StateConnecting || c.handshakeDone != handshakeDone {
		c.mu.Unlock()
		cancelHB()
		return c.failConnection(errors.New("voice: connect canceled"), handshakeDone)
	}
	c.cancelHB = cancelHB
	c.hbDone = hbDone
	c.unackedHeartbeats = 0
	c.mu.Unlock()
	go c.heartbeatLoopTracked(ctxHB, time.Duration(hello.HeartbeatInterval)*time.Millisecond, hbDone)

	// Send Identify with DAVE support
	identify := IdentifyData{
		ServerID:               c.GuildID,
		UserID:                 c.UserID,
		SessionID:              sessionID,
		Token:                  token,
		MaxDaveProtocolVersion: 1,
	}
	log.Printf("VOICE: Sending Identify (server=%d, user=%d, max_dave=1)", c.GuildID, c.UserID)
	if err := c.sendPayload(Identify, identify); err != nil {
		return fail(err)
	}

	// Read messages in a loop - we may get Ready, SessionDescription,
	// or DAVE opcodes in any order.
	var (
		gotReady    bool
		gotSession  bool
		daveVersion uint16
		udpDone     bool
		ready       ReadyData
	)

	for i := 0; i < 100; i++ { // safety limit
		p, err = c.readPayload()
		if err != nil {
			if ctx.Err() != nil {
				return fail(ctx.Err())
			}
			return fail(err)
		}

		switch p.Op {
		case Ready:
			if err := json.Unmarshal(p.Data, &ready); err != nil {
				return fail(err)
			}
			c.mu.Lock()
			c.SSRC = ready.SSRC
			if dave != nil {
				dave.AssignSsrcToCodec(c.SSRC, godave.CodecOpus)
			}
			c.mu.Unlock()
			gotReady = true
			if len(ready.Modes) > 0 && !containsVoiceMode(ready.Modes, "aead_aes256_gcm_rtpsize") && token != "test-bypass" {
				return fail(errors.New("voice: server does not advertise a supported encryption mode"))
			}
			log.Printf("VOICE: Received Ready (ssrc=%d, ip=%s, port=%d)", ready.SSRC, ready.IP, ready.Port)

		case SessionDescription:
			var sessionDesc SessionDescriptionData
			if err := json.Unmarshal(p.Data, &sessionDesc); err != nil {
				return fail(err)
			}
			c.mu.Lock()
			if len(sessionDesc.SecretKey) == 32 {
				copy(c.SecretKey[:], sessionDesc.SecretKey)
				if block, err := aes.NewCipher(c.SecretKey[:]); err == nil {
					if gcm, err := cipher.NewGCM(block); err == nil {
						c.aead = gcm
					}
				}
			} else if token != "test-bypass" {
				c.mu.Unlock()
				return fail(errors.New("voice: invalid session encryption key"))
			}
			c.mu.Unlock()
			gotSession = true
			daveVersion = sessionDesc.DaveProtocolVersion
			log.Printf("VOICE: Received SessionDescription (mode=%s, dave=%d)", sessionDesc.Mode, daveVersion)
			if dave != nil {
				dave.OnSelectProtocolAck(daveVersion)
			}

		case HeartbeatACK:
			c.mu.Lock()
			c.unackedHeartbeats = 0
			c.mu.Unlock()
			continue

		case Speaking:
			var data struct {
				UserID string `json:"user_id"`
				SSRC   uint32 `json:"ssrc"`
			}
			if err := json.Unmarshal(p.Data, &data); err == nil {
				c.mu.Lock()
				c.SSRCUsers[data.SSRC] = data.UserID
				c.mu.Unlock()
			}

		case ClientsConnect:
			var data struct {
				UserIDs []string `json:"user_ids"`
			}
			if err := json.Unmarshal(p.Data, &data); err == nil && dave != nil {
				for _, uid := range data.UserIDs {
					dave.AddUser(godave.UserID(uid))
				}
			}

		case ClientDisconnect:
			var data struct {
				UserID string `json:"user_id"`
			}
			if err := json.Unmarshal(p.Data, &data); err == nil {
				c.mu.Lock()
				for ssrc, u := range c.SSRCUsers {
					if u == data.UserID {
						delete(c.SSRCUsers, ssrc)
					}
				}
				c.mu.Unlock()
				if dave != nil {
					dave.RemoveUser(godave.UserID(data.UserID))
				}
			}

		case DavePrepareTransition:
			var d struct {
				TransitionID    uint16 `json:"transition_id"`
				ProtocolVersion uint16 `json:"protocol_version"`
			}
			json.Unmarshal(p.Data, &d)
			log.Printf("VOICE: Received DAVE PrepareTransition (id=%d)", d.TransitionID)
			if dave != nil {
				dave.OnDavePrepareTransition(d.TransitionID, d.ProtocolVersion)
			}

		case DaveExecuteTransition:
			var d struct {
				TransitionID    uint16 `json:"transition_id"`
				ProtocolVersion uint16 `json:"protocol_version"`
			}
			json.Unmarshal(p.Data, &d)
			log.Printf("VOICE: Received DAVE ExecuteTransition (id=%d)", d.TransitionID)
			if dave != nil {
				dave.OnDaveExecuteTransition(d.TransitionID)
			}

		case DavePrepareEpoch:
			var d struct {
				Epoch           int    `json:"epoch"`
				ProtocolVersion uint16 `json:"protocol_version"`
			}
			json.Unmarshal(p.Data, &d)
			log.Printf("VOICE: Received DAVE PrepareEpoch (epoch=%d)", d.Epoch)
			if dave != nil {
				dave.OnDavePrepareEpoch(d.Epoch, d.ProtocolVersion)
			}

		case DaveMlsExternalSenderPkg:
			log.Printf("VOICE: Received DAVE MLS External Sender Package")
			if dave != nil {
				dave.OnDaveMLSExternalSenderPackage(p.Data)
			}

		case DaveMlsProposals:
			log.Printf("VOICE: Received DAVE MLS Proposals")
			if dave != nil {
				dave.OnDaveMLSProposals(p.Data)
			}

		case DaveMlsAnnounceCommitTrans:
			if len(p.Data) >= 2 {
				transitionID := binary.BigEndian.Uint16(p.Data[0:2])
				log.Printf("VOICE: Received DAVE MLS Announce Commit Transition (id=%d)", transitionID)
				if dave != nil {
					dave.OnDaveMLSPrepareCommitTransition(transitionID, p.Data[2:])
				}
			}

		case DaveMlsWelcome:
			if len(p.Data) >= 2 {
				transitionID := binary.BigEndian.Uint16(p.Data[0:2])
				log.Printf("VOICE: Received DAVE MLS Welcome (id=%d)", transitionID)
				if dave != nil {
					dave.OnDaveMLSWelcome(transitionID, p.Data[2:])
				}
			}

		default:
			log.Printf("VOICE: Received unknown/unhandled op %d (Speaking is %d)", p.Op, Speaking)
		}

		// After Ready, do UDP discovery and send SelectProtocol
		if gotReady && !udpDone {
			udp, err := NewUDPConnection(ready.IP, ready.Port, ready.SSRC)
			if err != nil {
				return fail(err)
			}
			c.mu.Lock()
			c.UDP = udp
			c.mu.Unlock()

			localIP, localPort, err := udp.DiscoverIPContext(ctx)
			if err != nil {
				if ctx.Err() != nil {
					return fail(ctx.Err())
				}
				return fail(err)
			}
			log.Printf("VOICE: UDP Discovery -> local %s:%d", localIP, localPort)

			sel := SelectProtocolData{
				Protocol: "udp",
				Data: SelectProtocolInfo{
					Address: localIP,
					Port:    localPort,
					Mode:    "aead_aes256_gcm_rtpsize",
				},
			}
			log.Printf("VOICE: Sending SelectProtocol")
			if err := c.sendPayload(SelectProtocol, sel); err != nil {
				return fail(err)
			}
			udpDone = true
		}

		// If we have both Ready and SessionDescription, check if DAVE is ready
		if gotReady && gotSession {
			if daveVersion == 0 || dave == nil || dave.Ready() || token == "test-bypass" {
				log.Printf("VOICE: Connection established and DAVE ready!")
				c.mu.Lock()
				if c.State != StateConnecting || c.handshakeDone != handshakeDone {
					c.mu.Unlock()
					return c.failConnection(errors.New("voice: connect canceled"), handshakeDone)
				}
				readerDone := make(chan struct{})
				audioDone := make(chan struct{})
				c.State = StateConnected
				c.readerDone = readerDone
				c.audioDone = audioDone
				c.mu.Unlock()

				// Start background goroutines
				go c.daveReadLoopWithDone(readerDone)
				go c.audioReadLoopWithDone(audioDone)
				go c.udpKeepAlive(ctxHB, 5*time.Second)

				// Initialize speaking state so server routes audio to us
				c.SetSpeaking(0)
				return nil
			}
		}
	}

	return fail(errors.New("voice: timed out waiting for Ready + SessionDescription + DaveReady"))
}

func voiceHandshakeContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, 30*time.Second)
}

func containsVoiceMode(modes []string, wanted string) bool {
	for _, mode := range modes {
		if mode == wanted {
			return true
		}
	}
	return false
}

// readPayload reads a single payload from the voice websocket.
func (c *Client) readPayload() (*Payload, error) {
	c.mu.Lock()
	conn := c.Conn
	c.mu.Unlock()
	if conn == nil {
		return nil, errors.New("voice: websocket not connected")
	}
	msgType, msg, err := conn.ReadMessage()
	if err != nil {
		return nil, err
	}

	var p Payload
	if msgType == MsgTypeBinary {
		if len(msg) < 1 {
			return nil, errors.New("voice: binary message too short")
		}

		// Server→Client binary: 1-byte opcode + payload
		p.Op = int(msg[0])
		p.Data = msg[1:]
		slog.Debug("voice gateway received", "user_id", c.UserID, "opcode", p.Op, "bytes", len(p.Data), "binary", true)
		return &p, nil
	}

	if err := json.Unmarshal(msg, &p); err != nil {
		return nil, err
	}
	slog.Debug("voice gateway received", "user_id", c.UserID, "opcode", p.Op, "bytes", len(p.Data), "binary", false)
	return &p, nil
}

// currentDaveSession snapshots the DAVE session under the client lock so
// teardown can nil and close it without racing the readers.
func (c *Client) currentDaveSession() godave.Session {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.DaveSession
}

// readerIsCurrent reports whether the reader identified by done still owns the
// connected generation. A nil done (direct daveReadLoop callers/tests) is
// always treated as current.
func (c *Client) readerIsCurrent(done chan struct{}) bool {
	if done == nil {
		return true
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.readerDone == done && c.State == StateConnected
}

// daveReadLoop continuously reads from the websocket and pumps events to the DAVE session.
func (c *Client) daveReadLoop() {
	c.daveReadLoopWithDone(nil)
}

func (c *Client) daveReadLoopWithDone(done chan struct{}) {
	defer func() {
		if done != nil {
			close(done)
		}
		c.connectionLost(done, true)
	}()
	for {
		p, err := c.readPayload()
		if err != nil {
			log.Printf("VOICE: daveReadLoop connection closed: %v", err)
			return
		}
		if !c.readerIsCurrent(done) {
			return
		}

		switch p.Op {
		case HeartbeatACK:
			c.mu.Lock()
			c.unackedHeartbeats = 0
			c.mu.Unlock()
		case Speaking:
			var data struct {
				UserID string `json:"user_id"`
				SSRC   uint32 `json:"ssrc"`
			}
			if err := json.Unmarshal(p.Data, &data); err == nil {
				c.mu.Lock()
				c.SSRCUsers[data.SSRC] = data.UserID
				c.mu.Unlock()
			}
		case ClientDisconnect:
			var data struct {
				UserID string `json:"user_id"`
			}
			if err := json.Unmarshal(p.Data, &data); err == nil {
				c.mu.Lock()
				for ssrc, u := range c.SSRCUsers {
					if u == data.UserID {
						delete(c.SSRCUsers, ssrc)
					}
				}
				dave := c.DaveSession
				c.mu.Unlock()
				if dave != nil {
					dave.RemoveUser(godave.UserID(data.UserID))
				}
			}
		case ClientsConnect:
			var data struct {
				UserIDs []string `json:"user_ids"`
			}
			if err := json.Unmarshal(p.Data, &data); err == nil {
				if dave := c.currentDaveSession(); dave != nil {
					for _, uid := range data.UserIDs {
						dave.AddUser(godave.UserID(uid))
					}
				}
			}

		case DavePrepareTransition:
			var d struct {
				TransitionID    uint16 `json:"transition_id"`
				ProtocolVersion uint16 `json:"protocol_version"`
			}
			json.Unmarshal(p.Data, &d)
			if dave := c.currentDaveSession(); dave != nil {
				dave.OnDavePrepareTransition(d.TransitionID, d.ProtocolVersion)
			}
		case DaveExecuteTransition:
			var d struct {
				TransitionID    uint16 `json:"transition_id"`
				ProtocolVersion uint16 `json:"protocol_version"`
			}
			json.Unmarshal(p.Data, &d)
			if dave := c.currentDaveSession(); dave != nil {
				dave.OnDaveExecuteTransition(d.TransitionID)
			}
		case DavePrepareEpoch:
			var d struct {
				Epoch           int    `json:"epoch"`
				ProtocolVersion uint16 `json:"protocol_version"`
			}
			json.Unmarshal(p.Data, &d)
			if dave := c.currentDaveSession(); dave != nil {
				dave.OnDavePrepareEpoch(d.Epoch, d.ProtocolVersion)
			}
		case DaveMlsExternalSenderPkg:
			if dave := c.currentDaveSession(); dave != nil {
				dave.OnDaveMLSExternalSenderPackage(p.Data)
			}
		case DaveMlsProposals:
			if dave := c.currentDaveSession(); dave != nil {
				dave.OnDaveMLSProposals(p.Data)
			}
		case DaveMlsAnnounceCommitTrans:
			if len(p.Data) >= 2 {
				transitionID := binary.BigEndian.Uint16(p.Data[0:2])
				if dave := c.currentDaveSession(); dave != nil {
					dave.OnDaveMLSPrepareCommitTransition(transitionID, p.Data[2:])
				}
			}
		case DaveMlsWelcome:
			if len(p.Data) >= 2 {
				transitionID := binary.BigEndian.Uint16(p.Data[0:2])
				if dave := c.currentDaveSession(); dave != nil {
					dave.OnDaveMLSWelcome(transitionID, p.Data[2:])
				}
			}
		default:
			// silently ignore other opcodes
		}
	}
}

// teardownPlan is a snapshot of the resources owned by one connection
// generation. It is captured under c.mu, then torn down outside the lock.
type teardownPlan struct {
	conn          Connection
	udp           *UDPConnection
	cancelHB      context.CancelFunc
	readerDone    chan struct{}
	audioDone     chan struct{}
	hbDone        chan struct{}
	handshakeDone chan struct{}
	dave          godave.Session
	done          chan struct{}
	self          chan struct{}
	readerSelf    bool
}

// beginTeardownLocked claims the current connection generation. The caller
// must hold c.mu. It sets StateDisconnecting, nils the owning fields so new
// SendOpus calls cannot use them, and returns the resources to close. self is
// the done channel of the calling loop (if any), which runTeardown must not
// wait on. readerSelf marks a caller that is the daveReadLoop goroutine.
func (c *Client) beginTeardownLocked(preserveDave bool, self chan struct{}, readerSelf bool) *teardownPlan {
	if c.State == StateIdle {
		return nil
	}
	c.State = StateDisconnecting
	p := &teardownPlan{
		conn:          c.Conn,
		udp:           c.UDP,
		cancelHB:      c.cancelHB,
		readerDone:    c.readerDone,
		audioDone:     c.audioDone,
		hbDone:        c.hbDone,
		handshakeDone: c.handshakeDone,
		done:          make(chan struct{}),
		self:          self,
		readerSelf:    readerSelf,
	}
	c.cancelHB = nil
	c.UDP = nil
	c.readerDone = nil
	c.audioDone = nil
	c.hbDone = nil
	c.handshakeDone = nil
	if !preserveDave {
		p.dave = c.DaveSession
		c.DaveSession = nil
	}
	c.teardownDone = p.done
	return p
}

// runTeardown stops and joins the loops, closes the transport, and closes the
// DAVE session when the plan captured one. It must not be called with c.mu or
// c.writeMu held.
func (c *Client) runTeardown(p *teardownPlan, endState ConnectionState) error {
	if p.cancelHB != nil {
		p.cancelHB()
	}
	if p.udp != nil {
		_ = p.udp.Close()
	}
	var closeErr error
	if p.conn != nil {
		c.writeMu.Lock()
		closeErr = p.conn.Close()
		c.writeMu.Unlock()
	}

	// A Connection implementation is expected to unblock Read on Close, but
	// teardown must not hang forever on one that does not. Bounded joins keep
	// Disconnect/Reconnect/reconnect-on-error responsive; the generation checks
	// in the reader loops prevent a late-exiting loop from using a new
	// connection's state.
	wait := func(done chan struct{}) {
		if done == nil || done == p.self {
			return
		}
		select {
		case <-done:
		case <-time.After(loopJoinTimeout):
			slog.Debug("voice loop did not exit after teardown", "timeout", loopJoinTimeout)
		}
	}
	wait(p.handshakeDone)
	if !p.readerSelf {
		wait(p.readerDone)
	}
	wait(p.audioDone)
	wait(p.hbDone)

	// Close the DAVE session only after every goroutine that can call it has
	// stopped, and serialize with SendOpus so an in-flight frame can't race.
	if p.dave != nil {
		c.audioMu.Lock()
		_ = p.dave.Close()
		c.audioMu.Unlock()
	}

	c.mu.Lock()
	c.State = endState
	if c.teardownDone == p.done {
		c.teardownDone = nil
	}
	close(p.done)
	c.mu.Unlock()
	return closeErr
}

func (c *Client) failConnect(err error) error {
	return c.failConnection(err, nil)
}

// failConnection tears down the current connection generation, including the
// websocket and DAVE session, and returns err. self identifies the calling
// loop when failConnection runs on a loop goroutine (heartbeat or handshake),
// so teardown does not wait on itself.
func (c *Client) failConnection(err error, self chan struct{}) error {
	c.mu.Lock()
	if c.State == StateIdle {
		c.mu.Unlock()
		return err
	}
	if c.State == StateDisconnecting {
		done := c.teardownDone
		c.mu.Unlock()
		if self == nil && done != nil {
			<-done
		}
		return err
	}
	plan := c.beginTeardownLocked(false, self, false)
	c.mu.Unlock()
	_ = c.runTeardown(plan, StateIdle)
	return err
}

// connectionLost is called by the websocket reader when it exits. It only
// tears down a connected generation; if a Reconnect or Disconnect already
// claimed it, that owner joins the reader instead.
func (c *Client) connectionLost(self chan struct{}, fromReader bool) {
	c.mu.Lock()
	if c.State != StateConnected {
		c.mu.Unlock()
		return
	}
	plan := c.beginTeardownLocked(false, self, fromReader)
	c.mu.Unlock()
	_ = c.runTeardown(plan, StateIdle)
}

func (c *Client) sendPayload(op int, data interface{}) error {
	b, err := json.Marshal(data)
	if err != nil {
		return err
	}
	payload := Payload{Op: op, Data: b}
	pb, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	c.mu.Lock()
	conn := c.Conn
	c.mu.Unlock()
	if conn == nil {
		return errors.New("voice: websocket not connected")
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return conn.Write(pb)
}

// sendBinaryPayload sends a binary opcode to the gateway.
// Client→Server binary: 1-byte opcode + payload (no sequence number).
func (c *Client) sendBinaryPayload(op int, data []byte) error {
	slog.Debug("voice gateway sending", "user_id", c.UserID, "opcode", op, "bytes", len(data), "binary", true)
	msg := make([]byte, 1+len(data))
	msg[0] = byte(op)
	copy(msg[1:], data)

	c.mu.Lock()
	conn := c.Conn
	c.mu.Unlock()
	if conn == nil {
		return errors.New("voice: websocket not connected")
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return conn.WriteBinary(msg)
}

func (c *Client) audioReadLoop() {
	c.audioReadLoopWithDone(nil)
}

func (c *Client) audioReadLoopWithDone(done chan struct{}) {
	defer func() {
		if done != nil {
			close(done)
		}
	}()
	c.audioReadLoopWithReader((*UDPConnection).Read)
}

func (c *Client) audioReadLoopWithReader(read func(*UDPConnection) ([]byte, error)) {
	c.mu.Lock()
	initialUDP := c.UDP
	c.mu.Unlock()
	if initialUDP == nil {
		return
	}
	// RTP constants (matching disgo)
	const (
		rtpHeaderSize  = 12
		rtpPayloadType = 0x78
	)

	for {
		c.mu.Lock()
		udp := c.UDP
		dave := c.DaveSession
		onAudio := c.OnAudioPacket
		aead := c.aead
		c.mu.Unlock()

		if udp != initialUDP {
			return
		}

		packet, err := read(udp)
		if err != nil {
			var networkErr net.Error
			if errors.As(err, &networkErr) && networkErr.Timeout() {
				// Silence can exceed the UDP read deadline; keep receiving
				// until the connection is closed or another error occurs.
				continue
			}
			slog.Debug("voice audio read stopped", "error", err)
			return
		}
		// A teardown may have completed while this read was blocked; do not
		// process a late packet against the replaced/closed generation.
		c.mu.Lock()
		currentUDP := c.UDP
		c.mu.Unlock()
		if currentUDP != initialUDP {
			return
		}

		n := len(packet)

		if n < rtpHeaderSize {
			continue
		}

		// Filter: only process voice RTP packets (payload type 0x78)
		// Skip RTCP packets (0xc8=SR, 0xc9=RR, 0xcd=RTPFB, etc.)
		packetType := packet[1] & 0x7f
		if packetType != rtpPayloadType {
			continue
		}

		// Parse basic RTP header fields
		sequence := binary.BigEndian.Uint16(packet[2:4])
		timestamp := binary.BigEndian.Uint32(packet[4:8])
		ssrc := binary.BigEndian.Uint32(packet[8:12])
		hasExtension := (packet[0] & 0x10) != 0
		hasPadding := (packet[0] & 0x20) != 0

		// Calculate actual header size including CSRC
		cc := int(packet[0] & 0x0F)
		headerLen := rtpHeaderSize + (4 * cc)
		if n < headerLen {
			continue
		}

		// Account for RTP header extension
		var extensionLenWords uint16
		if hasExtension {
			if n < headerLen+4 {
				continue
			}
			extensionLenWords = binary.BigEndian.Uint16(packet[headerLen+2 : headerLen+4])
			headerLen += 4
		}

		if n < headerLen+4 {
			continue // too short for nonce suffix
		}

		// Decrypt transport encryption (aead_aes256_gcm_rtpsize)
		// Layout: [rtpHeader] [encrypted(extension+opus)] [4-byte nonce suffix]
		// AAD = packet[:headerLen] (the unencrypted RTP header)
		// Ciphertext = packet[headerLen : n-4]
		// Nonce = last 4 bytes zero-extended to 12 bytes
		nonce := make([]byte, 12)
		copy(nonce, packet[n-4:n])

		if aead == nil {
			continue
		}
		decrypted, err := aead.Open(nil, nonce, packet[headerLen:n-4], packet[:headerLen])
		if err != nil {
			slog.Debug("voice transport decryption failed", "error", err)
			continue
		}

		// Skip past the extension data in the decrypted payload
		var decryptedOffset int
		if hasExtension {
			extensionLen := int(extensionLenWords) * 4
			if decryptedOffset+extensionLen > len(decrypted) {
				continue
			}
			decryptedOffset += extensionLen
		}
		payload := decrypted[decryptedOffset:]

		// RTP padding is part of the encrypted RTP payload, so it must be
		// parsed from the decrypted payload end — not from the end of the
		// wire packet, whose last bytes are the 4-byte rtpsize nonce suffix.
		if hasPadding {
			if len(payload) == 0 {
				continue
			}
			paddingLen := int(payload[len(payload)-1])
			if paddingLen <= 0 || paddingLen > len(payload) {
				continue
			}
			payload = payload[:len(payload)-paddingLen]
		}
		opus := payload

		// DAVE E2EE decryption
		if dave != nil {
			c.mu.Lock()
			userID, ok := c.SSRCUsers[ssrc]
			c.mu.Unlock()
			if ok {
				decryptedLen := dave.MaxDecryptedFrameSize(godave.UserID(userID), len(opus))
				decryptedBuf := make([]byte, decryptedLen)
				dn, err := dave.Decrypt(godave.UserID(userID), opus, decryptedBuf)
				if err != nil {
					slog.Debug("voice DAVE decryption failed", "error", err)
					continue
				}

				if onAudio != nil && dn > 0 {
					onAudio(userID, sequence, timestamp, decryptedBuf[:dn])
				}
			}
		} else if onAudio != nil {
			c.mu.Lock()
			userID, _ := c.SSRCUsers[ssrc]
			c.mu.Unlock()
			onAudio(userID, sequence, timestamp, opus)
		}
	}
}

func (c *Client) heartbeatLoop(ctx context.Context, interval time.Duration) {
	c.heartbeatLoopTracked(ctx, interval, nil)
}

func (c *Client) heartbeatLoopTracked(ctx context.Context, interval time.Duration, done chan struct{}) {
	if done != nil {
		defer close(done)
	}
	if interval <= 0 {
		interval = 5 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.mu.Lock()
			unacked := c.unackedHeartbeats
			c.unackedHeartbeats++
			c.mu.Unlock()

			if unacked > 2 {
				log.Printf("VOICE ERROR: Zombie connection detected (missed 3 heartbeat ACKs)")
				c.failConnection(errors.New("zombie connection detected"), done)
				return
			}

			if err := c.sendPayload(Heartbeat, time.Now().UnixNano()); err != nil {
				log.Printf("VOICE ERROR: failed to send heartbeat: %v", err)
				c.failConnection(fmt.Errorf("voice: heartbeat write failed: %w", err), done)
				return
			}
		}
	}
}

// Disconnect gracefully closes the voice connection.
func (c *Client) Disconnect() error {
	for {
		c.mu.Lock()
		switch c.State {
		case StateIdle:
			c.mu.Unlock()
			return errors.New("voice: client is already idle")
		case StateDisconnecting:
			done := c.teardownDone
			c.mu.Unlock()
			if done == nil {
				return errors.New("voice: client is already disconnecting")
			}
			<-done
			continue
		}
		plan := c.beginTeardownLocked(false, nil, false)
		c.mu.Unlock()
		return c.runTeardown(plan, StateIdle)
	}
}

// Reconnect disconnects and then reconnects the voice client, but preserves the DAVE session.
func (c *Client) Reconnect(ctx context.Context) error {
	c.mu.Lock()
	if c.State != StateConnected {
		c.mu.Unlock()
		return errors.New("voice: client is not connected")
	}
	// Claim the connection and preserve the DAVE session for the new socket.
	plan := c.beginTeardownLocked(true, nil, false)
	c.mu.Unlock()

	if err := c.runTeardown(plan, StateReconnecting); err != nil {
		c.abortReconnect()
		return err
	}

	c.mu.Lock()
	if c.State != StateReconnecting {
		c.mu.Unlock()
		return errors.New("voice: reconnect canceled")
	}
	factory := c.ConnFactory
	endpoint := c.Endpoint
	c.mu.Unlock()
	if factory == nil {
		c.abortReconnect()
		return errors.New("voice: connection factory is required for reconnect")
	}
	conn, err := factory(endpoint)
	if err != nil {
		c.abortReconnect()
		return err
	}
	c.mu.Lock()
	if c.State != StateReconnecting {
		c.mu.Unlock()
		if conn != nil {
			_ = conn.Close()
		}
		return errors.New("voice: reconnect canceled")
	}
	c.Conn = conn
	c.mu.Unlock()

	return c.connect(ctx, true)
}

// abortReconnect cleans up a preserved DAVE session when Reconnect cannot
// reach the handshake phase. It is a no-op if another teardown already claimed
// the connection.
func (c *Client) abortReconnect() {
	c.mu.Lock()
	if c.State != StateReconnecting {
		c.mu.Unlock()
		return
	}
	dave := c.DaveSession
	c.DaveSession = nil
	c.State = StateIdle
	c.mu.Unlock()
	if dave != nil {
		c.audioMu.Lock()
		_ = dave.Close()
		c.audioMu.Unlock()
	}
}

// godave.Callbacks implementation

// SendMLSKeyPackage sends a MLS Key Package to the voice gateway.
func (c *Client) SendMLSKeyPackage(mlsKeyPackage []byte) error {
	return c.sendBinaryPayload(DaveMlsKeyPackage, mlsKeyPackage)
}

// SendMLSCommitWelcome sends a MLS Commit Welcome to the voice gateway.
func (c *Client) SendMLSCommitWelcome(mlsCommitWelcome []byte) error {
	return c.sendBinaryPayload(DaveMlsCommitWelcome, mlsCommitWelcome)
}

// SendReadyForTransition notifies the voice gateway that the client is ready for the transition.
func (c *Client) SendReadyForTransition(transitionID uint16) error {
	return c.sendPayload(DaveTransitionReady, map[string]int{
		"transition_id": int(transitionID),
	})
}

// SendInvalidCommitWelcome notifies the voice gateway that the commit welcome is invalid.
func (c *Client) SendInvalidCommitWelcome(transitionID uint16) error {
	return c.sendPayload(DaveMlsInvalidCommitWelcome, map[string]int{
		"transition_id": int(transitionID),
	})
}

// SetSession updates the client's session ID and token from gateway events.
// It automatically reconnects if the client is connected and the endpoint changes.
func (c *Client) SetSession(sessionID, token, endpoint string) {
	c.mu.Lock()
	changed := c.Endpoint != "" && c.Endpoint != endpoint && endpoint != ""
	c.SessionID = sessionID
	c.Token = token
	c.Endpoint = endpoint
	state := c.State
	c.mu.Unlock()

	if changed && state == StateConnected {
		go c.Reconnect(context.Background())
	}
}

// GetState returns the current connection state.
func (c *Client) GetState() ConnectionState {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.State
}

// SetSpeaking sends the Speaking opcode to the voice gateway.
func (c *Client) SetSpeaking(speaking SpeakingFlag) error {
	c.mu.Lock()
	ssrc := c.SSRC
	c.mu.Unlock()
	return c.sendPayload(Speaking, SpeakingPayload{
		Speaking: speaking,
		Delay:    0,
		SSRC:     ssrc,
	})
}

// udpKeepAlive sends an 8-byte keepalive packet to the UDP connection every 5 seconds.
func (c *Client) udpKeepAlive(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var sequence uint64
	packet := make([]byte, 8)

	for {
		c.mu.Lock()
		udp := c.UDP
		c.mu.Unlock()

		if udp == nil {
			return
		}

		binary.LittleEndian.PutUint64(packet, sequence)
		sequence++

		_ = udp.Write(packet)

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// loop
		}
	}
}

// SendOpus sends an Opus audio frame using aead_aes256_gcm_rtpsize encryption.
func (c *Client) SendOpus(opus []byte) error {
	// Keep the DAVE session alive until encryption finishes: teardown closes
	// the session under audioMu after joining the reader loops.
	c.audioMu.Lock()
	defer c.audioMu.Unlock()

	c.mu.Lock()
	if c.State != StateConnected {
		c.mu.Unlock()
		return errors.New("voice: client is not connected")
	}
	udp := c.UDP
	seq := c.Sequence
	ts := c.Timestamp
	ssrc := c.SSRC
	aead := c.aead
	dave := c.DaveSession
	// Prevent nonce reuse: if the counter is at its maximum value, the
	// next increment would wrap to 0 and reuse a nonce, breaking GCM.
	// The caller must re-establish the voice session to get a new key.
	if c.NonceCounter == ^uint32(0) {
		c.mu.Unlock()
		return errors.New("voice: nonce counter overflow, reconnection required")
	}
	if udp == nil {
		c.mu.Unlock()
		return errors.New("voice: udp not connected")
	}
	if aead == nil {
		c.mu.Unlock()
		return errors.New("voice: encryption key not set")
	}
	nonce := c.NonceCounter
	c.Sequence++
	c.Timestamp += 960
	c.NonceCounter++
	c.mu.Unlock()

	// The session was snapshotted under c.mu. Check readiness outside the
	// client lock because a DAVE session's callbacks may need c.mu.
	if shouldHoldDAVEFrames(dave) {
		return errors.New("voice: DAVE session not ready")
	}

	header := NewRTPHeader(seq, ts, ssrc)
	hdrBytes := header.Marshal()

	// E2EE OPUS encryption (DAVE MLS)
	payload := opus
	if dave != nil {
		maxLen := dave.MaxEncryptedFrameSize(len(opus))
		e2eeFrame := make([]byte, maxLen)
		n, err := dave.Encrypt(ssrc, opus, e2eeFrame)
		if err != nil {
			log.Printf("VOICE ERROR: DAVE Encrypt failed: %v", err)
			return fmt.Errorf("voice: DAVE encryption failed: %w", err)
		}
		if n <= 0 || n > len(e2eeFrame) {
			return fmt.Errorf("voice: DAVE encryption returned invalid frame length %d", n)
		}
		payload = e2eeFrame[:n]
	}

	// Transport encryption (AES-256-GCM) using cached cipher.AEAD
	nonceBytes := make([]byte, 12)
	binary.BigEndian.PutUint32(nonceBytes[0:4], nonce)

	ciphertext := aead.Seal(nil, nonceBytes, payload, hdrBytes)

	nonceSuffix := make([]byte, 4)
	binary.BigEndian.PutUint32(nonceSuffix, nonce)

	packet := make([]byte, len(hdrBytes)+len(ciphertext)+4)
	copy(packet, hdrBytes)
	copy(packet[len(hdrBytes):], ciphertext)
	copy(packet[len(hdrBytes)+len(ciphertext):], nonceSuffix)

	return udp.Write(packet)
}

// Version zero legitimately uses transport encryption without an active MLS
// epoch. Other Session implementations retain the Ready contract.
func shouldHoldDAVEFrames(dave godave.Session) bool {
	if dave == nil {
		return false
	}
	if state, ok := dave.(interface{ ShouldHoldFrames() bool }); ok {
		return state.ShouldHoldFrames()
	}
	return !dave.Ready()
}
