package http

import (
	"crypto/tls"
	"io"
	"net/http"
	"strconv"
	"time"
)

// Client interface defines the methods for an HTTP client.
type Client interface {
	Do(req *http.Request) (*http.Response, error)
	Get(url string) (*http.Response, error)
	Post(url, contentType string, body io.Reader) (*http.Response, error)
}

// DefaultClient is the default HTTP client implementation.
type DefaultClient struct {
	HTTPClient *http.Client
	UserAgent  string
	Retrier    Retrier

	// RetryNonIdempotent allows automatic retries of requests that are not
	// idempotent (for example POST or PATCH) and that do not carry an
	// Idempotency-Key or X-Idempotency-Key header. It is false by default
	// because retrying such a request after a 5xx response or a dropped
	// connection can duplicate its side effects. Requests with a body are
	// still only retried when the body can be reconstructed via GetBody.
	RetryNonIdempotent bool
}

// NewClient creates a new DefaultClient with the specified User-Agent.
func NewClient(userAgent string) *DefaultClient {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// Discord REST requests go to a single host. The default
	// MaxIdleConnsPerHost of 2 is too low for concurrent REST calls and
	// causes connection churn.
	transport.MaxIdleConnsPerHost = 32
	// Enforce TLS 1.2 as the minimum for a library handling auth tokens.
	transport.TLSClientConfig.MinVersion = tls.VersionTLS12
	return &DefaultClient{
		HTTPClient: &http.Client{
			Transport: &Transport{
				Base: transport,
			},
			// Default timeout for REST requests. Callers can override this
			// by providing their own http.Client via rest.New.
			Timeout: 30 * time.Second,
		},
		UserAgent: userAgent,
		Retrier:   NewDefaultRetrier(3),
	}
}

// isIdempotentMethod reports whether method is safe to retry by default.
func isIdempotentMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace, http.MethodPut, http.MethodDelete:
		return true
	}
	return false
}

// Do executes an HTTP request, adding the User-Agent and handling retries
// automatically. Automatic retries only apply to idempotent requests (or
// requests carrying an Idempotency-Key/X-Idempotency-Key header, or any
// request when RetryNonIdempotent is set), and only when the request body can
// be replayed. A custom Retrier still controls which responses and errors are
// retried and how long to wait.
func (c *DefaultClient) Do(req *http.Request) (*http.Response, error) {
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}

	var resp *http.Response
	var err error

	maxRetries := 0
	if c.Retrier != nil {
		maxRetries = c.Retrier.MaxRetries()
	}

	retryAllowed := c.RetryNonIdempotent ||
		isIdempotentMethod(req.Method) ||
		req.Header.Get("Idempotency-Key") != "" ||
		req.Header.Get("X-Idempotency-Key") != ""
	// A body that cannot be reconstructed cannot be replayed. Decide before
	// sending anything so the first response is never consumed and closed
	// only to be returned as if it were still usable.
	hasBody := req.Body != nil
	if hasBody && req.GetBody == nil {
		retryAllowed = false
	}

	for attempt := 0; attempt <= maxRetries; attempt++ {
		// Attempt to reconstruct the body if we're retrying.
		if attempt > 0 && hasBody {
			req.Body, err = req.GetBody()
			if err != nil {
				// The previous response has already been closed; do not
				// hand it back alongside the error.
				return nil, err
			}
		}

		resp, err = c.HTTPClient.Do(req)

		if !retryAllowed || c.Retrier == nil || attempt >= maxRetries || !c.Retrier.ShouldRetry(resp, err) {
			break
		}

		// Consume and close the response before retrying so the connection
		// can be reused. It is never returned after being closed.
		if resp != nil && resp.Body != nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
		delay := c.Retrier.Backoff(attempt)
		if resp != nil {
			if retryAfter, parseErr := strconv.ParseFloat(resp.Header.Get("Retry-After"), 64); parseErr == nil && retryAfter > 0 {
				delay = time.Duration(retryAfter * float64(time.Second))
			}
		}
		if err := req.Context().Err(); err != nil {
			return nil, err
		}
		if delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-timer.C:
			case <-req.Context().Done():
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				return nil, req.Context().Err()
			}
		}
	}

	return resp, err
}

// Get issues a GET to the specified URL.
func (c *DefaultClient) Get(url string) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	return c.Do(req)
}

// Post issues a POST to the specified URL.
func (c *DefaultClient) Post(url, contentType string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodPost, url, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", contentType)
	return c.Do(req)
}
