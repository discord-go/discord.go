package rest

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/discord-go/discord.go/ratelimit"
)

func TestUnknownRouteAllowsOneDiscoveryRequest(t *testing.T) {
	var calls atomic.Int32
	started := make(chan struct{})
	finish := make(chan struct{})
	c := New("token", nil, &mockHTTPClient{DoFunc: func(*http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-finish
		}
		return &http.Response{StatusCode: 204, Header: http.Header{
			"X-Ratelimit-Bucket": {"bucket"}, "X-Ratelimit-Remaining": {"0"},
			"X-Ratelimit-Reset-After": {"1"},
		}, Body: io.NopCloser(strings.NewReader(""))}, nil
	}})
	first := make(chan error, 1)
	go func() { first <- c.Request(context.Background(), "GET", "/channels/1/messages", nil, nil) }()
	<-started
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := c.Request(ctx, "GET", "/channels/1/messages", nil, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiting request: %v", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("sent %d requests before discovery completed", got)
	}
	close(finish)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
}

func TestOutOfOrderResponsesDoNotReopenRoute(t *testing.T) {
	var calls atomic.Int32
	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	c := New("token", nil, &mockHTTPClient{DoFunc: func(*http.Request) (*http.Response, error) {
		remaining := "0"
		switch calls.Add(1) {
		case 1:
			remaining = "2"
		case 2:
			close(firstStarted)
			<-releaseFirst
			remaining = "1"
		}
		return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody, Header: http.Header{
			"X-Ratelimit-Bucket": {"bucket"}, "X-Ratelimit-Remaining": {remaining},
			"X-Ratelimit-Reset-After": {"2"},
		}}, nil
	}})
	path := "/channels/1/messages"
	if err := c.Request(context.Background(), "GET", path, nil, nil); err != nil {
		t.Fatal(err)
	}
	first := make(chan error, 1)
	go func() { first <- c.Request(context.Background(), "GET", path, nil, nil) }()
	<-firstStarted
	secondCtx, stopSecond := context.WithTimeout(context.Background(), time.Second)
	err := c.Request(secondCtx, "GET", path, nil, nil)
	stopSecond()
	if err != nil {
		close(releaseFirst)
		<-first
		t.Fatal(err)
	}
	close(releaseFirst)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := c.Request(ctx, "GET", path, nil, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("stale response reopened the route: %v", err)
	}
	if got := calls.Load(); got != 3 {
		t.Fatalf("sent %d requests, want 3", got)
	}
}

func TestProbeReleasedOnTransportFailure(t *testing.T) {
	var calls atomic.Int32
	c := New("token", nil, &mockHTTPClient{DoFunc: func(*http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			return nil, errors.New("connection failed")
		}
		return &http.Response{StatusCode: 204, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(""))}, nil
	}})
	if err := c.Request(context.Background(), "GET", "/test", nil, nil); err == nil {
		t.Fatal("expected transport error")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := c.Request(ctx, "GET", "/test", nil, nil); err != nil {
		t.Fatal(err)
	}
}

func TestNoBodyResponseStillUpdatesRateLimits(t *testing.T) {
	var calls atomic.Int32
	c := New("token", nil, &mockHTTPClient{DoFunc: func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody, Header: http.Header{
			"X-Ratelimit-Bucket": {"bucket"}, "X-Ratelimit-Remaining": {"0"},
			"X-Ratelimit-Reset-After": {"2"},
		}}, nil
	}})
	if err := c.Request(context.Background(), "DELETE", "/channels/1/messages/2", nil, nil); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	if err := c.Request(ctx, "DELETE", "/channels/1/messages/2", nil, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("next request ignored the rate limit: %v", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("sent %d requests; expected only one", got)
	}
}

func TestNoBodyResponseReadMatchesReadAll(t *testing.T) {
	got, err := readResponseBody(http.NoBody)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("empty body = %v, error = %v", got, err)
	}
}

func TestExpiredBucketAllowsOneProbe(t *testing.T) {
	l := ratelimit.NewLimiter(nil)
	route := l.(ratelimit.RouteLimiter)
	reserver := l.(ratelimit.RouteReserver)
	route.UpdateRoute("GET", "/test", ratelimit.Info{Bucket: "b", Reset: time.Now().Add(-time.Second)})
	release, err := reserver.AcquireRoute(context.Background(), "GET", "/test")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
			defer cancel()
			if done, err := reserver.AcquireRoute(ctx, "GET", "/test"); !errors.Is(err, context.DeadlineExceeded) {
				if done != nil {
					done()
				}
				t.Errorf("waiting for probe: %v", err)
			}
		}()
	}
	wg.Wait()
}

type failingUpdateLimiter struct{ err error }

func (l *failingUpdateLimiter) Wait(context.Context, string) error { return nil }
func (l *failingUpdateLimiter) Update(string, ratelimit.Info)      {}
func (l *failingUpdateLimiter) UpdateRouteContext(context.Context, string, string, ratelimit.Info) error {
	return l.err
}

func TestResponseUpdateErrorIsReturned(t *testing.T) {
	backendErr := errors.New("coordination unavailable")
	client := New("token", &failingUpdateLimiter{err: backendErr}, &mockHTTPClient{DoFunc: func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 204, Header: http.Header{"X-Ratelimit-Remaining": {"2"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
	}})
	if err := client.Request(context.Background(), "POST", "/test", nil, nil); !errors.Is(err, backendErr) {
		t.Fatalf("got %v, want backend error", err)
	}
}
