package rest

import (
	"sync"
	"time"

	"github.com/discord-go/discord.go/http"
	"github.com/discord-go/discord.go/ratelimit"
)

// Client is a Discord REST API client.
type Client struct {
	token      string
	AuthMode   AuthMode
	HTTPClient http.Client
	Limiter    ratelimit.Limiter
	BaseURL    string

	// MaxRetries caps how many times a request is retried after a 429
	// response. New sets it to DefaultMaxRetries so a permanently
	// rate-limited route still returns a *RateLimitError. A positive value
	// bounds the total number of retries; an explicit zero (or negative)
	// disables the cap and retries until the request succeeds or its context
	// is done (the historical behavior for callers constructing a Client
	// directly).
	MaxRetries int

	// MaxFileSize caps the size in bytes of each file uploaded with a
	// multipart request. It is enforced while reading the file, so an
	// oversized stream is not buffered in full. Zero (or a negative value)
	// uses DefaultMaxFileSize. New sets it to DefaultMaxFileSize.
	MaxFileSize int64

	invalidMu         sync.Mutex
	invalidTimestamps [9500]time.Time
	invalidIdx        int
}

// DefaultMaxRetries is the retry cap applied by New to Client.MaxRetries. It
// bounds the 429 retry loop so a sustained rate limit cannot spin forever when
// the request context is context.Background().
const DefaultMaxRetries = 5

// AuthMode controls the authorization header used by REST requests.
type AuthMode string

const (
	AuthBot    AuthMode = "Bot"
	AuthBearer AuthMode = "Bearer"
	AuthNone   AuthMode = ""
)

// New creates a new REST client.
func New(token string, limiter ratelimit.Limiter, httpClient http.Client) *Client {
	if httpClient == nil {
		httpClient = http.NewClient("DiscordBot (https://github.com/discord-go, " + http.Version + ")")
	}
	if limiter == nil {
		limiter = ratelimit.NewLimiter(ratelimit.NewMemoryStore())
	}
	return &Client{
		token:       token,
		AuthMode:    AuthBot,
		HTTPClient:  httpClient,
		Limiter:     limiter,
		BaseURL:     "https://discord.com/api/v10",
		MaxRetries:  DefaultMaxRetries,
		MaxFileSize: DefaultMaxFileSize,
	}
}

// SetToken sets the authentication token. The token is stored unexported
// and is only accessible via the internal request path. Treat the token
// as a secret: do not log it or commit it to version control.
func (c *Client) SetToken(token string) {
	c.token = token
}

// SetBearerToken configures OAuth2 bearer authentication.
func (c *Client) SetBearerToken(token string) {
	c.token = token
	c.AuthMode = AuthBearer
}

// SetBotToken configures bot-token authentication.
func (c *Client) SetBotToken(token string) {
	c.token = token
	c.AuthMode = AuthBot
}

// BucketState returns the current rate limit state for a route bucket, if
// the client's limiter tracks it. The bucket key is the same route path used
// internally (the request path without its query string). If multiple HTTP
// methods use the same path, it reports the most recently updated method.
func (c *Client) BucketState(bucket string) (ratelimit.BucketState, bool) {
	if c == nil || c.Limiter == nil {
		return ratelimit.BucketState{}, false
	}
	if sr, ok := c.Limiter.(ratelimit.StateReader); ok {
		return sr.State(bucket)
	}
	return ratelimit.BucketState{}, false
}
