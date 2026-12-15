package http

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDefaultClient_Do_Success(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "test-agent" {
			t.Errorf("expected User-Agent 'test-agent', got '%s'", r.Header.Get("User-Agent"))
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	}))
	defer ts.Close()

	client := NewClient("test-agent")
	req, _ := http.NewRequest(http.MethodGet, ts.URL, nil)

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected status 200, got %d", resp.StatusCode)
	}
}

func TestDefaultClient_Do_ExistingUserAgent(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "custom-agent" {
			t.Errorf("expected User-Agent 'custom-agent', got '%s'", r.Header.Get("User-Agent"))
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	client := NewClient("test-agent")
	req, _ := http.NewRequest(http.MethodGet, ts.URL, nil)
	req.Header.Set("User-Agent", "custom-agent")

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	resp.Body.Close()
}

func TestDefaultClient_Do_Retry_502(t *testing.T) {
	attempts := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if attempts <= 3 {
			w.WriteHeader(http.StatusBadGateway) // 502
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	client := NewClient("test-agent")
	req, _ := http.NewRequest(http.MethodGet, ts.URL, nil)

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer resp.Body.Close()

	if attempts != 4 {
		t.Errorf("expected 4 attempts, got %d", attempts)
	}
	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected status 200, got %d", resp.StatusCode)
	}
}

func TestDefaultClient_Do_NoRetry_404(t *testing.T) {
	attempts := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		w.WriteHeader(http.StatusNotFound) // 404
	}))
	defer ts.Close()

	client := NewClient("test-agent")
	req, _ := http.NewRequest(http.MethodGet, ts.URL, nil)

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer resp.Body.Close()

	if attempts != 1 {
		t.Errorf("expected 1 attempt, got %d", attempts)
	}
}

func TestDefaultClient_Do_NoRetrier(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway) // 502
	}))
	defer ts.Close()

	client := NewClient("test-agent")
	client.Retrier = nil // Remove retrier completely

	req, _ := http.NewRequest(http.MethodGet, ts.URL, nil)

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadGateway {
		t.Errorf("expected status 502, got %d", resp.StatusCode)
	}
}

func TestDefaultClient_Get(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	client := NewClient("test-agent")
	resp, err := client.Get(ts.URL)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer resp.Body.Close()
}

func TestDefaultClient_Get_InvalidURL(t *testing.T) {
	client := NewClient("test-agent")
	_, err := client.Get(":\x00invalid")
	if err == nil {
		t.Error("expected error for invalid URL")
	}
}

func TestDefaultClient_Post(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("expected Content-Type application/json, got %s", r.Header.Get("Content-Type"))
		}
		body, _ := io.ReadAll(r.Body)
		if string(body) != "test" {
			t.Errorf("expected body 'test', got '%s'", string(body))
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	client := NewClient("test-agent")
	resp, err := client.Post(ts.URL, "application/json", strings.NewReader("test"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer resp.Body.Close()
}

func TestDefaultClient_Post_InvalidURL(t *testing.T) {
	client := NewClient("test-agent")
	_, err := client.Post(":\x00invalid", "application/json", nil)
	if err == nil {
		t.Error("expected error for invalid URL")
	}
}

func TestDefaultClient_Do_NoBodyRetry(t *testing.T) {
	attempts := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		w.WriteHeader(http.StatusBadGateway) // 502
		w.Write([]byte("bad gateway"))
	}))
	defer ts.Close()

	client := NewClient("test-agent")

	// PUT is idempotent, so only the missing GetBody prevents a retry.
	req, _ := http.NewRequest(http.MethodPut, ts.URL, strings.NewReader("test"))
	req.GetBody = nil // Ensure GetBody is nil to simulate non-reusable body

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer resp.Body.Close()

	if attempts != 1 {
		t.Errorf("expected 1 attempt, got %d", attempts)
	}
	// The response must still be open and readable, never a closed response
	// returned as if it were usable.
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("response body was not readable: %v", err)
	}
	if string(body) != "bad gateway" {
		t.Errorf("expected body 'bad gateway', got %q", body)
	}
}

type errReader struct{}

func (errReader) Read(p []byte) (n int, err error) {
	return 0, errors.New("read error")
}
func (errReader) Close() error { return nil }

func TestDefaultClient_Do_GetBodyError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer ts.Close()

	client := NewClient("test-agent")

	// PUT is idempotent so the retry path attempts to reconstruct the body.
	req, _ := http.NewRequest(http.MethodPut, ts.URL, errReader{})
	req.GetBody = func() (io.ReadCloser, error) {
		return nil, errors.New("get body error")
	}

	resp, err := client.Do(req)
	if err == nil || err.Error() != "get body error" {
		t.Errorf("expected 'get body error', got: %v", err)
	}
	if resp != nil {
		t.Errorf("expected nil response with replay error, got %v", resp)
	}
}

func TestDefaultClient_Do_NetworkError(t *testing.T) {
	client := NewClient("test-agent")
	// Port 0 should immediately fail on most platforms
	req, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:0", nil)

	_, err := client.Do(req)
	if err == nil {
		t.Error("expected network error")
	}
}

func TestDefaultClient_Do_429PassesThrough(t *testing.T) {
	var attempts atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte("rate limited"))
	}))
	defer ts.Close()

	client := NewClient("test-agent")
	req, _ := http.NewRequest(http.MethodGet, ts.URL, nil)

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer resp.Body.Close()

	if got := attempts.Load(); got != 1 {
		t.Fatalf("expected 1 attempt (no HTTP-level 429 retry), got %d", got)
	}
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Errorf("expected status 429, got %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if string(body) != "rate limited" {
		t.Errorf("expected body 'rate limited', got %q", body)
	}
}

func TestDefaultClient_Do_DoesNotRetryNonIdempotent(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodPatch} {
		t.Run(method, func(t *testing.T) {
			var attempts atomic.Int32
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				attempts.Add(1)
				w.WriteHeader(http.StatusBadGateway)
				w.Write([]byte("bad gateway"))
			}))
			defer ts.Close()

			client := NewClient("test-agent")
			req, _ := http.NewRequest(method, ts.URL, strings.NewReader("payload"))

			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			defer resp.Body.Close()

			if got := attempts.Load(); got != 1 {
				t.Fatalf("expected 1 attempt for %s, got %d", method, got)
			}
			if resp.StatusCode != http.StatusBadGateway {
				t.Errorf("expected status 502, got %d", resp.StatusCode)
			}
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("response body was not readable: %v", err)
			}
			if string(body) != "bad gateway" {
				t.Errorf("expected body 'bad gateway', got %q", body)
			}
		})
	}
}

func TestDefaultClient_Do_RetryNonIdempotentOptIn(t *testing.T) {
	var attempts atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if attempts.Add(1) == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	client := NewClient("test-agent")
	client.RetryNonIdempotent = true
	req, _ := http.NewRequest(http.MethodPost, ts.URL, strings.NewReader("payload"))

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer resp.Body.Close()

	if got := attempts.Load(); got != 2 {
		t.Fatalf("expected 2 attempts with RetryNonIdempotent, got %d", got)
	}
	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected status 200, got %d", resp.StatusCode)
	}
}

func TestDefaultClient_Do_RetriesWithIdempotencyKey(t *testing.T) {
	for _, header := range []string{"Idempotency-Key", "X-Idempotency-Key"} {
		t.Run(header, func(t *testing.T) {
			var attempts atomic.Int32
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if attempts.Add(1) == 1 {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				w.WriteHeader(http.StatusOK)
			}))
			defer ts.Close()

			client := NewClient("test-agent")
			req, _ := http.NewRequest(http.MethodPost, ts.URL, strings.NewReader("payload"))
			req.Header.Set(header, "abc")

			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			defer resp.Body.Close()

			if got := attempts.Load(); got != 2 {
				t.Fatalf("expected 2 attempts with %s, got %d", header, got)
			}
			if resp.StatusCode != http.StatusOK {
				t.Errorf("expected status 200, got %d", resp.StatusCode)
			}
		})
	}
}

func TestDefaultClient_Do_IdempotentBodyReplayed(t *testing.T) {
	var attempts atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if string(body) != "payload" {
			t.Errorf("attempt %d body = %q, want %q", attempts.Load()+1, body, "payload")
		}
		if attempts.Add(1) == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	client := NewClient("test-agent")
	req, _ := http.NewRequest(http.MethodPut, ts.URL, strings.NewReader("payload"))

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer resp.Body.Close()

	if got := attempts.Load(); got != 2 {
		t.Fatalf("expected 2 attempts, got %d", got)
	}
	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected status 200, got %d", resp.StatusCode)
	}
}

type fixedRetrier struct {
	maxRetries int
	backoff    time.Duration
}

func (r fixedRetrier) ShouldRetry(resp *http.Response, err error) bool {
	return err == nil && resp != nil && resp.StatusCode >= 500
}

func (r fixedRetrier) Backoff(int) time.Duration { return r.backoff }

func (r fixedRetrier) MaxRetries() int { return r.maxRetries }

func TestDefaultClient_Do_ContextCancellationDuringBackoff(t *testing.T) {
	requested := make(chan struct{}, 1)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case requested <- struct{}{}:
		default:
		}
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer ts.Close()

	client := NewClient("test-agent")
	client.Retrier = fixedRetrier{maxRetries: 3, backoff: 10 * time.Second}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL, nil)

	done := make(chan error, 1)
	go func() {
		_, err := client.Do(req)
		done <- err
	}()

	select {
	case <-requested:
	case <-time.After(5 * time.Second):
		t.Fatal("server did not receive request")
	}
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Do did not return after context cancellation")
	}
}
