package rest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	dohttp "github.com/discord-go/discord.go/http"
	"github.com/discord-go/discord.go/ratelimit"
)

func TestMultipartRetryReplaysEncodedBody(t *testing.T) {
	const route = "/interactions/123/private-token/callback"
	const path = route + "?with_response=true"
	limiter := &mockLimiter{WaitFunc: func(_ context.Context, bucket string) error {
		if bucket != route {
			t.Fatalf("limiter got %q, want original route", bucket)
		}
		return nil
	}}
	var firstBody []byte
	var firstType string
	attempts := 0
	client := New("bot-token", limiter, &mockHTTPClient{DoFunc: func(req *http.Request) (*http.Response, error) {
		attempts++
		defer req.Body.Close()
		if req.URL.RequestURI() != "/api/v10"+path || req.Header.Get("Authorization") != "" {
			t.Fatal("callback route changed or got an authorization header")
		}
		body, err := io.ReadAll(req.Body)
		if err != nil {
			t.Fatal(err)
		}
		if attempts == 1 {
			firstBody, firstType = body, req.Header.Get("Content-Type")
			if !bytes.Contains(body, []byte("file contents")) || !bytes.Contains(body, []byte(`{"type":4}`)) {
				t.Fatal("missing file or payload")
			}
			return &http.Response{StatusCode: http.StatusTooManyRequests, Body: io.NopCloser(strings.NewReader(`{"retry_after":0.001}`))}, nil
		}
		if firstType != req.Header.Get("Content-Type") || !bytes.Equal(firstBody, body) {
			t.Fatal("multipart body or boundary changed on retry")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"id":"ok"}`))}, nil
	}})
	files := []File{{Name: "file.txt", Reader: strings.NewReader("file contents")}}
	var result struct{ ID string }
	if err := client.RequestMultipartNoAuth(context.Background(), "POST", path, map[string]int{"type": 4}, files, &result); err != nil {
		t.Fatal(err)
	}
	if attempts != 2 || result.ID != "ok" {
		t.Fatalf("got %d attempts and result %+v", attempts, result)
	}
}

func TestRequestRedactsTokenRoutes(t *testing.T) {
	for _, route := range []string{"/webhooks/123/private-token", "/webhooks/123/private-token/messages/@original", "/interactions/123/private-token/callback"} {
		t.Run(route, func(t *testing.T) {
			limiter := &mockLimiter{WaitFunc: func(_ context.Context, bucket string) error {
				if bucket != route {
					t.Fatal("incorrect limiter key")
				}
				return nil
			}}
			transport := &mockHTTPClient{DoFunc: func(req *http.Request) (*http.Response, error) {
				return nil, &url.Error{Op: "Post", URL: req.URL.String(), Err: context.DeadlineExceeded}
			}}
			client := New("", limiter, transport)
			client.MaxRetries = 1
			path := route + "?wait=true"
			err := client.RequestNoAuth(context.Background(), "POST", path, nil, nil)
			var requestErr *url.Error
			if !errors.As(err, &requestErr) || !errors.Is(err, context.DeadlineExceeded) || !requestErr.Timeout() {
				t.Fatalf("lost transport error: %v", err)
			}
			if strings.Contains(err.Error(), "private-token") || strings.Contains(requestErr.URL, "private-token") {
				t.Fatal("transport error included token")
			}
			transport.DoFunc = func(req *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusTooManyRequests, Body: io.NopCloser(strings.NewReader(`{"retry_after":0.001}`))}, nil
			}
			err = client.RequestNoAuth(context.Background(), "POST", path, nil, nil)
			var limited *RateLimitError
			if !errors.As(err, &limited) || limited.Retries != 1 || !strings.HasSuffix(limited.Bucket, "/123/[redacted]") || strings.Contains(err.Error(), "private-token") {
				t.Fatalf("unexpected rate limit error: %v", err)
			}
		})
	}
}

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
