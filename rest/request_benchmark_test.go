package rest

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

// BenchmarkRequestNoContent measures local request overhead for an HTTP 204
// with http.NoBody. The mock limiter does not enforce Discord rate limits and
// the mock HTTP client performs no network I/O.
func BenchmarkRequestNoContent(b *testing.B) {
	limiter := &mockLimiter{WaitFunc: func(context.Context, string) error { return nil }}
	response := &http.Response{StatusCode: http.StatusNoContent, Header: make(http.Header), Body: http.NoBody}
	client := New("benchmark", limiter, &mockHTTPClient{DoFunc: func(*http.Request) (*http.Response, error) {
		return response, nil
	}})
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := client.Request(ctx, http.MethodDelete, "/channels/1/messages/2", nil, nil); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkMultipartRetry measures the cost of replaying a 1 MiB upload
// after one rate limit response, without network or disk I/O.
func BenchmarkMultipartRetry(b *testing.B) {
	limiter := &mockLimiter{WaitFunc: func(context.Context, string) error { return nil }}
	attempt := 0
	client := New("benchmark", limiter, &mockHTTPClient{DoFunc: func(req *http.Request) (*http.Response, error) {
		req.Body.Close()
		attempt++
		if attempt%2 == 1 {
			return &http.Response{StatusCode: http.StatusTooManyRequests, Body: io.NopCloser(strings.NewReader(`{"retry_after":0.000000001}`))}, nil
		}
		return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
	}})
	files := []File{FileFromBytes("upload.bin", make([]byte, 1<<20))}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := client.RequestMultipart(context.Background(), http.MethodPost, "/channels/1/messages", nil, files, nil); err != nil {
			b.Fatal(err)
		}
	}
}
