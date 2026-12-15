package rest

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	dohttp "github.com/discord-go/discord.go/http"
	"github.com/discord-go/discord.go/ratelimit"
)

func TestRequest_DefaultMaxRetriesBounds429(t *testing.T) {
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.Header().Set("X-RateLimit-Bucket", "test-bucket")
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, `{"retry_after":0.001}`)
	}))
	defer server.Close()

	c := New("token", nil, &testHTTPClient{})
	c.BaseURL = server.URL
	if c.MaxRetries != DefaultMaxRetries {
		t.Fatalf("New MaxRetries = %d, want DefaultMaxRetries (%d)", c.MaxRetries, DefaultMaxRetries)
	}

	err := c.Request(context.Background(), "GET", "/test", nil, nil)
	if err == nil {
		t.Fatal("expected RateLimitError")
	}
	var rle *RateLimitError
	if !errors.As(err, &rle) {
		t.Fatalf("expected *RateLimitError, got %T: %v", err, err)
	}
	if rle.Retries != DefaultMaxRetries {
		t.Errorf("Retries = %d, want %d", rle.Retries, DefaultMaxRetries)
	}
	if got := attempts.Load(); got != int32(DefaultMaxRetries+1) {
		t.Errorf("attempts = %d, want %d", got, DefaultMaxRetries+1)
	}
}

func TestRequest_429WithDefaultHTTPClient(t *testing.T) {
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		w.Header().Set("X-RateLimit-Bucket", "test-bucket")
		if n == 1 {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"retry_after":0.001}`)
			return
		}
		w.Header().Set("X-RateLimit-Remaining", "4")
		w.Header().Set("X-RateLimit-Reset-After", "1")
		w.WriteHeader(http.StatusOK)
		io.WriteString(w, `{"ok":true}`)
	}))
	defer server.Close()

	limiter := ratelimit.NewLimiter(ratelimit.NewMemoryStore())
	c := New("token", limiter, dohttp.NewClient("test-agent"))
	c.BaseURL = server.URL

	var v struct {
		OK bool `json:"ok"`
	}
	if err := c.Request(context.Background(), "GET", "/test", nil, &v); err != nil {
		t.Fatalf("request failed: %v", err)
	}
	if !v.OK {
		t.Error("expected ok=true after REST 429 retry")
	}
	if got := attempts.Load(); got != 2 {
		t.Errorf("attempts = %d, want 2", got)
	}
	state, ok := c.BucketState("/test")
	if !ok {
		t.Fatal("expected rate-limit bucket state to be recorded")
	}
	if state.Remaining != 4 {
		t.Errorf("bucket remaining = %d, want 4", state.Remaining)
	}
}

func TestMultipart429WithDefaultHTTPClient(t *testing.T) {
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			w.Header().Set("X-RateLimit-Bucket", "test-bucket")
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"retry_after":0.001}`)
			return
		}
		w.Header().Set("X-RateLimit-Bucket", "test-bucket")
		w.Header().Set("X-RateLimit-Remaining", "3")
		w.Header().Set("X-RateLimit-Reset-After", "1")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	limiter := ratelimit.NewLimiter(ratelimit.NewMemoryStore())
	c := New("token", limiter, dohttp.NewClient("test-agent"))
	c.BaseURL = server.URL

	files := []File{FileFromBytes("a.txt", []byte("test"))}
	if err := c.RequestMultipart(context.Background(), "POST", "/test", nil, files, nil); err != nil {
		t.Fatalf("multipart request failed: %v", err)
	}
	if got := attempts.Load(); got != 2 {
		t.Errorf("attempts = %d, want 2", got)
	}
	state, ok := c.BucketState("/test")
	if !ok {
		t.Fatal("expected rate-limit bucket state to be recorded")
	}
	if state.Remaining != 3 {
		t.Errorf("bucket remaining = %d, want 3", state.Remaining)
	}
}
