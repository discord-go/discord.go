package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/discord-go/discord.go/cache"
	"github.com/discord-go/discord.go/intents"
	"github.com/discord-go/discord.go/internal/backoff"
	"github.com/discord-go/discord.go/internal/compression"
	"github.com/discord-go/discord.go/snowflake"
)

// Connection defines the interface for a websocket-like connection.
type Connection interface {
	Read() ([]byte, error)
	Write([]byte) error
	Close() error
}

// Client represents a Discord gateway client.
type Client struct {
	Conn        Connection
	Dispatcher  *Dispatcher
	Session     *Session
	Heartbeater *Heartbeater

	token   string
	Intents intents.Intent
	// Capabilities is the Identify capabilities bitfield. It opts the
	// connection into gateway behaviors such as
	// CapabilityChannelObfuscation; zero omits the field.
	Capabilities Capability
	Shard        []int
	Cache        cache.Cache

	ConnFactory func(url string) (Connection, error)
	GatewayURL  string
	Compressed  bool
	compression *compression.Stream

	IdentifyTracker *IdentifyTracker

	sendMu      sync.Mutex
	sendTimes   [120]time.Time
	sendTimeIdx int

	// connMu guards Conn for internal users. The exported field is kept for
	// compatibility; internal code must use getConn/setConn/CloseConn.
	connMu sync.RWMutex
	// currentURL is the gateway URL of the current connection and is used
	// when READY omits resume_gateway_url.
	currentURL string

	// sessionMu guards the Session pointer. The exported field is kept for
	// compatibility; internal code uses getSession/ensureSession.
	sessionMu sync.RWMutex

	// sessionEstablished records that READY or RESUMED was observed on the
	// current connection. Start uses it to reset reconnect backoff.
	sessionEstablished atomic.Bool

	// sleepFn overrides the reconnect delay in tests.
	sleepFn func(ctx context.Context, d time.Duration) error
}

// SetToken sets the bot token used for gateway identification. The token
// is stored unexported and is only accessible via the internal gateway
// path. Treat the token as a secret: do not log it or commit it to
// version control.
func (c *Client) SetToken(token string) {
	c.token = token
}

// NewClient creates a new Client.
func NewClient(conn Connection, dispatcher *Dispatcher) *Client {
	return &Client{
		Conn:       newSynchronizedConnection(conn),
		Dispatcher: dispatcher,
		Session:    NewSession(),
		Cache:      cache.NewMemoryCache(),
	}
}

type synchronizedConnection struct {
	conn    Connection
	writeMu sync.Mutex
}

func newSynchronizedConnection(conn Connection) Connection {
	if conn == nil {
		return nil
	}
	return &synchronizedConnection{conn: conn}
}

func (c *synchronizedConnection) Read() ([]byte, error) { return c.conn.Read() }
func (c *synchronizedConnection) Write(data []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return c.conn.Write(data)
}
func (c *synchronizedConnection) Close() error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return c.conn.Close()
}

// getConn returns the current connection.
func (c *Client) getConn() Connection {
	c.connMu.RLock()
	defer c.connMu.RUnlock()
	return c.Conn
}

// setConn replaces the current connection with a synchronized wrapper.
func (c *Client) setConn(conn Connection) {
	wrapped := newSynchronizedConnection(conn)
	c.connMu.Lock()
	c.Conn = wrapped
	c.connMu.Unlock()
}

// CloseConn closes the current connection and clears the Client's Conn field.
// It is safe to call concurrently with Send and with Start's reconnect loop;
// calling it when no connection is installed returns nil.
func (c *Client) CloseConn() error {
	c.connMu.Lock()
	conn := c.Conn
	c.Conn = nil
	c.connMu.Unlock()
	if conn == nil {
		return nil
	}
	return conn.Close()
}

// getSession returns the current Session pointer, which may be nil.
func (c *Client) getSession() *Session {
	c.sessionMu.RLock()
	defer c.sessionMu.RUnlock()
	return c.Session
}

// ensureSession returns the current Session, creating one lazily if needed.
func (c *Client) ensureSession() *Session {
	c.sessionMu.RLock()
	session := c.Session
	c.sessionMu.RUnlock()
	if session != nil {
		return session
	}

	c.sessionMu.Lock()
	defer c.sessionMu.Unlock()
	if c.Session == nil {
		c.Session = NewSession()
	}
	return c.Session
}

// sleepContext waits for delay or until ctx is cancelled.
func (c *Client) sleepContext(ctx context.Context, delay time.Duration) error {
	if c.sleepFn != nil {
		return c.sleepFn(ctx, delay)
	}
	if delay <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// reconnectURL returns the URL that should be used for the next connection
// attempt. An invalidated session is reset so the next connection identifies
// again; otherwise a resumable session uses its resume URL.
func (c *Client) reconnectURL(err error) string {
	session := c.getSession()
	if errors.Is(err, ErrInvalidSession) {
		if session != nil {
			session.Reset()
		}
		return c.GatewayURL
	}
	if session != nil && session.CanResume() {
		if resumeURL := session.ResumeURL(); resumeURL != "" {
			return normalizeResumeURL(resumeURL, c.GatewayURL, c.Compressed)
		}
	}
	return c.GatewayURL
}

// normalizeResumeURL turns Discord's bare resume_gateway_url into a usable
// WebSocket URL. Discord requires the resumed connection to use the same
// version and encoding as the original connection, so missing query parameters
// are copied from the initial gateway URL; v=10 and encoding=json are used when
// no base parameters are available. Compression is preserved or appended when
// the client uses it.
func normalizeResumeURL(resumeURL, baseURL string, compressed bool) string {
	if resumeURL == "" {
		return ""
	}
	parsed, err := url.Parse(resumeURL)
	if err != nil {
		return resumeURL
	}
	if parsed.Path == "" {
		parsed.Path = "/"
	}
	query := parsed.Query()
	if base, err := url.Parse(baseURL); err == nil {
		for key, values := range base.Query() {
			if !query.Has(key) {
				query[key] = values
			}
		}
	}
	if !query.Has("v") {
		query.Set("v", "10")
	}
	if !query.Has("encoding") {
		query.Set("encoding", "json")
	}
	if compressed && !query.Has("compress") {
		query.Set("compress", "zlib-stream")
	}
	parsed.RawQuery = query.Encode()
	return parsed.String()
}

// Start starts reading from the connection and dispatches events.
//
// Start reconnects automatically after recoverable connection errors. The
// reconnect backoff only resets after READY or RESUMED is observed on a
// connection. ErrFatalClose and ErrIdentifyRateLimit are terminal: Start
// closes the connection and returns the error to the caller instead of
// retrying. When the identify rate limit is reached, callers must wait for
// Discord's session_start_limit reset_after before identifying again.
func (c *Client) Start(ctx context.Context) error {
	if c.currentURL == "" {
		c.currentURL = c.GatewayURL
	}
	var attempt int
	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		c.sessionEstablished.Store(false)
		err := c.readLoop(ctx)

		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}

		if errors.Is(err, ErrFatalClose) || errors.Is(err, ErrIdentifyRateLimit) {
			_ = c.CloseConn()
			return err
		}

		// Only a connection that reached READY or RESUMED resets the backoff.
		if c.sessionEstablished.Swap(false) {
			attempt = 0
		}

		// Close the existing connection before waiting to reconnect.
		_ = c.CloseConn()

		if c.ConnFactory == nil {
			return err
		}

		// Calculate backoff
		delay := backoff.Calculate(attempt, time.Second, 30*time.Second)
		attempt++

		if waitErr := c.sleepContext(ctx, delay); waitErr != nil {
			return waitErr
		}

		// Reconnect
		url := c.reconnectURL(err)

		for {
			conn, connErr := c.ConnFactory(url)
			if connErr == nil && conn == nil {
				connErr = errors.New("gateway: connection factory returned a nil connection")
			}
			if connErr == nil {
				c.currentURL = url
				c.setConn(conn)
				c.compression = nil
				break
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			// Creating a connection is itself a retryable attempt; keep
			// backing off without reading from the closed connection.
			delay = backoff.Calculate(attempt, time.Second, 30*time.Second)
			attempt++
			if waitErr := c.sleepContext(ctx, delay); waitErr != nil {
				return waitErr
			}
		}
	}
}

// RequestGuildMembersData represents the data for a Request Guild Members payload.
type RequestGuildMembersData struct {
	GuildID   snowflake.ID   `json:"guild_id,string"`
	Query     *string        `json:"query,omitempty"`
	Limit     int            `json:"limit"`
	Presences bool           `json:"presences,omitempty"`
	UserIDs   []snowflake.ID `json:"user_ids,omitempty"`
	Nonce     string         `json:"nonce,omitempty"`
}

// RequestGuildMembers sends a request to fetch guild members.
func (c *Client) RequestGuildMembers(data RequestGuildMembersData) error {
	return c.RequestGuildMembersContext(context.Background(), data)
}

// RequestGuildMembersContext sends a request to fetch guild members with the
// given context, allowing cancellation of the underlying gateway send.
func (c *Client) RequestGuildMembersContext(ctx context.Context, data RequestGuildMembersData) error {
	b, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return c.Send(ctx, GatewayPayload{Op: OpcodeRequestGuildMembers, Data: b})
}

// Channel info fields Discord accepts in RequestChannelInfoData.
const (
	ChannelInfoFieldStatus         = "status"
	ChannelInfoFieldVoiceStartTime = "voice_start_time"
)

// RequestChannelInfoData represents the data for a Request Channel Info
// payload (opcode 43). Voice channel status and voice session start time are
// ephemeral and are never included on the channel object, so this command is
// the only way to read them; Discord answers with a "Channel Info" dispatch
// event. Fields lists the values to fetch, for example
// ChannelInfoFieldStatus and ChannelInfoFieldVoiceStartTime.
type RequestChannelInfoData struct {
	GuildID snowflake.ID `json:"guild_id,string"`
	Fields  []string     `json:"fields,omitempty"`
}

// RequestChannelInfo requests the ephemeral channel fields for a guild using
// the background context.
func (c *Client) RequestChannelInfo(data RequestChannelInfoData) error {
	return c.RequestChannelInfoContext(context.Background(), data)
}

// RequestChannelInfoContext requests the ephemeral channel fields for a
// guild, allowing cancellation of the underlying gateway send.
func (c *Client) RequestChannelInfoContext(ctx context.Context, data RequestChannelInfoData) error {
	b, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return c.Send(ctx, GatewayPayload{Op: OpcodeRequestChannelInfo, Data: b})
}

// VoiceStateUpdateData represents the payload to join or leave a voice
// channel. ChannelID is zero to disconnect; Discord requires the key present
// with null on the wire, which the omitempty-free tag preserves.
type VoiceStateUpdateData struct {
	GuildID   snowflake.ID `json:"guild_id,string"`
	ChannelID snowflake.ID `json:"channel_id,string"`
	SelfMute  bool         `json:"self_mute"`
	SelfDeaf  bool         `json:"self_deaf"`
}

// JoinVoiceChannel sends an Opcode 4 VoiceStateUpdate.
func (c *Client) JoinVoiceChannel(guildID, channelID snowflake.ID, mute, deaf bool) error {
	return c.JoinVoiceChannelContext(context.Background(), guildID, channelID, mute, deaf)
}

// JoinVoiceChannelContext sends an Opcode 4 VoiceStateUpdate with the given
// context, allowing cancellation of the underlying gateway send.
func (c *Client) JoinVoiceChannelContext(ctx context.Context, guildID, channelID snowflake.ID, mute, deaf bool) error {
	payloadData := map[string]interface{}{
		"guild_id":  guildID.String(),
		"self_mute": mute,
		"self_deaf": deaf,
	}
	if channelID != 0 {
		payloadData["channel_id"] = channelID.String()
	} else {
		payloadData["channel_id"] = nil
	}
	b, err := json.Marshal(payloadData)
	if err != nil {
		return err
	}
	return c.Send(ctx, GatewayPayload{Op: OpcodeVoiceStateUpdate, Data: b})
}

// Send sends a GatewayPayload to the gateway, enforcing payload size (4096 bytes) and rate limit (120/60s).
func (c *Client) Send(ctx context.Context, payload GatewayPayload) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if c.getConn() == nil {
		return errors.New("gateway: connection is nil")
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if len(b) > 4096 {
		return fmt.Errorf("gateway: payload exceeds 4096 bytes limit")
	}

	for {
		c.sendMu.Lock()
		now := time.Now()
		oldest := c.sendTimes[c.sendTimeIdx]
		var waitDuration time.Duration
		if !oldest.IsZero() && now.Sub(oldest) < time.Minute {
			waitDuration = time.Minute - now.Sub(oldest)
		}
		if waitDuration <= 0 {
			c.sendTimes[c.sendTimeIdx] = now
			c.sendTimeIdx = (c.sendTimeIdx + 1) % 120
			c.sendMu.Unlock()
			break
		}
		c.sendMu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(waitDuration):
		}
	}

	conn := c.getConn()
	if conn == nil {
		return errors.New("gateway: connection is nil")
	}
	return conn.Write(b)
}
