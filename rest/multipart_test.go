package rest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestMultipartCAPTCHAError(t *testing.T) {
	const errBody = `{"captcha_key":["captcha-required"],"captcha_sitekey":"site-key","captcha_service":"hcaptcha","message":"captcha required"}`

	for _, form := range []bool{false, true} {
		t.Run(fmt.Sprintf("form=%v", form), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				io.WriteString(w, errBody)
			}))
			defer server.Close()

			c := New("token", nil, &testHTTPClient{})
			c.BaseURL = server.URL
			files := []File{FileFromBytes("a.txt", []byte("test"))}
			var err error
			if form {
				err = c.RequestMultipartForm(context.Background(), "POST", "/test", nil, files, nil)
			} else {
				err = c.RequestMultipart(context.Background(), "POST", "/test", nil, files, nil)
			}
			if err == nil {
				t.Fatal("expected error")
			}
			var captchaErr *CaptchaError
			if !errors.As(err, &captchaErr) {
				t.Fatalf("expected *CaptchaError, got %T: %v", err, err)
			}
			if captchaErr.HTTPStatus != http.StatusBadRequest {
				t.Errorf("HTTPStatus = %d, want 400", captchaErr.HTTPStatus)
			}
			if captchaErr.CaptchaSitekey != "site-key" {
				t.Errorf("CaptchaSitekey = %q, want site-key", captchaErr.CaptchaSitekey)
			}
			if captchaErr.CaptchaService != "hcaptcha" {
				t.Errorf("CaptchaService = %q, want hcaptcha", captchaErr.CaptchaService)
			}
		})
	}
}

func TestMultipartPreservesContentTypeAndEscapesFilename(t *testing.T) {
	// filepath.Base (used by the multipart parser) strips backslash paths on
	// Windows, so this filename exercises quote escaping without depending on
	// platform path semantics.
	const filename = `quote"and;semi.png`

	for _, form := range []bool{false, true} {
		t.Run(fmt.Sprintf("form=%v", form), func(t *testing.T) {
			var gotType, gotName, gotContent string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := r.ParseMultipartForm(1 << 20); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				fh := r.MultipartForm.File["files[0]"][0]
				gotType = fh.Header.Get("Content-Type")
				gotName = fh.Filename
				file, err := fh.Open()
				if err != nil {
					t.Error(err)
					return
				}
				defer file.Close()
				content, err := io.ReadAll(file)
				if err != nil {
					t.Error(err)
					return
				}
				gotContent = string(content)
				w.WriteHeader(http.StatusNoContent)
			}))
			defer server.Close()

			c := New("token", nil, &testHTTPClient{})
			c.BaseURL = server.URL
			file := FileFromBytes(filename, []byte("img"))
			file.ContentType = "image/png"
			var err error
			if form {
				err = c.RequestMultipartForm(context.Background(), "POST", "/test", nil, []File{file}, nil)
			} else {
				err = c.RequestMultipart(context.Background(), "POST", "/test", nil, []File{file}, nil)
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if gotType != "image/png" {
				t.Errorf("part Content-Type = %q, want image/png", gotType)
			}
			if gotName != filename {
				t.Errorf("part filename = %q, want %q", gotName, filename)
			}
			if gotContent != "img" {
				t.Errorf("part content = %q, want img", gotContent)
			}
		})
	}
}

func TestEscapeFormParam(t *testing.T) {
	got := escapeFormParam("a\\b\"c\r\nd")
	want := `a\\b\"cd`
	if got != want {
		t.Errorf("escapeFormParam = %q, want %q", got, want)
	}
}

func TestMultipartDefaultContentType(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
			return
		}
		fh := r.MultipartForm.File["files[0]"][0]
		if got := fh.Header.Get("Content-Type"); got != "application/octet-stream" {
			t.Errorf("part Content-Type = %q, want application/octet-stream", got)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	c := New("token", nil, &testHTTPClient{})
	c.BaseURL = server.URL
	if err := c.RequestMultipart(context.Background(), "POST", "/test", nil, []File{FileFromBytes("a.bin", []byte("x"))}, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestMultipartReusableFiles(t *testing.T) {
	for _, form := range []bool{false, true} {
		t.Run(fmt.Sprintf("form=%v", form), func(t *testing.T) {
			var mu sync.Mutex
			var got []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := r.ParseMultipartForm(1 << 20); err != nil {
					t.Error(err)
					return
				}
				f, _, err := r.FormFile("files[0]")
				if err != nil {
					t.Error(err)
					return
				}
				defer f.Close()
				content, err := io.ReadAll(f)
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				got = append(got, string(content))
				mu.Unlock()
				w.WriteHeader(http.StatusNoContent)
			}))
			defer server.Close()

			dir := t.TempDir()
			path := filepath.Join(dir, "from-path.txt")
			if err := os.WriteFile(path, []byte("world"), 0o600); err != nil {
				t.Fatal(err)
			}
			pathFile, err := FileFromPath(path)
			if err != nil {
				t.Fatal(err)
			}
			bytesFile := FileFromBytes("reuse.txt", []byte("hello"))

			c := New("token", nil, &testHTTPClient{})
			c.BaseURL = server.URL
			// The same File values are used for every request; their content
			// must not be consumed by the first upload.
			for i := 0; i < 2; i++ {
				for _, file := range []File{bytesFile, pathFile} {
					if form {
						err = c.RequestMultipartForm(context.Background(), "POST", "/test", nil, []File{file}, nil)
					} else {
						err = c.RequestMultipart(context.Background(), "POST", "/test", nil, []File{file}, nil)
					}
					if err != nil {
						t.Fatalf("upload %d unexpected error: %v", i, err)
					}
				}
			}

			want := []string{"hello", "world", "hello", "world"}
			if len(got) != len(want) {
				t.Fatalf("got %d uploads, want %d", len(got), len(want))
			}
			for i := range want {
				if got[i] != want[i] {
					t.Errorf("upload %d content = %q, want %q", i, got[i], want[i])
				}
			}
		})
	}
}

func TestMultipartFileCountLimit(t *testing.T) {
	for _, form := range []bool{false, true} {
		t.Run(fmt.Sprintf("form=%v", form), func(t *testing.T) {
			requests := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				w.WriteHeader(http.StatusNoContent)
			}))
			defer server.Close()

			c := New("token", nil, &testHTTPClient{})
			c.BaseURL = server.URL

			tooMany := make([]File, MaxFilesPerRequest+1)
			for i := range tooMany {
				tooMany[i] = FileFromBytes(fmt.Sprintf("%d.txt", i), []byte("x"))
			}
			var err error
			if form {
				err = c.RequestMultipartForm(context.Background(), "POST", "/test", nil, tooMany, nil)
			} else {
				err = c.RequestMultipart(context.Background(), "POST", "/test", nil, tooMany, nil)
			}
			if !errors.Is(err, ErrTooManyFiles) {
				t.Fatalf("expected ErrTooManyFiles, got %v", err)
			}
			if requests != 0 {
				t.Fatalf("oversized file list sent %d requests, want 0", requests)
			}

			if form {
				err = c.RequestMultipartForm(context.Background(), "POST", "/test", nil, tooMany[:MaxFilesPerRequest], nil)
			} else {
				err = c.RequestMultipart(context.Background(), "POST", "/test", nil, tooMany[:MaxFilesPerRequest], nil)
			}
			if err != nil {
				t.Fatalf("max file count rejected: %v", err)
			}
			if requests != 1 {
				t.Fatalf("requests = %d, want 1", requests)
			}
		})
	}
}

type countingReader struct {
	remaining int
	read      int
}

func (r *countingReader) Read(p []byte) (int, error) {
	if r.remaining <= 0 {
		return 0, io.EOF
	}
	if len(p) > r.remaining {
		p = p[:r.remaining]
	}
	for i := range p {
		p[i] = 'x'
	}
	r.remaining -= len(p)
	r.read += len(p)
	return len(p), nil
}

func TestMultipartFileSizeLimit(t *testing.T) {
	for _, form := range []bool{false, true} {
		t.Run(fmt.Sprintf("form=%v", form), func(t *testing.T) {
			requests := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				w.WriteHeader(http.StatusNoContent)
			}))
			defer server.Close()

			c := New("token", nil, &testHTTPClient{})
			c.BaseURL = server.URL
			c.MaxFileSize = 8

			upload := func(files []File) error {
				if form {
					return c.RequestMultipartForm(context.Background(), "POST", "/test", nil, files, nil)
				}
				return c.RequestMultipart(context.Background(), "POST", "/test", nil, files, nil)
			}

			if err := upload([]File{FileFromBytes("big.txt", bytes.Repeat([]byte("x"), 9))}); !errors.Is(err, ErrFileTooLarge) {
				t.Fatalf("expected ErrFileTooLarge for 9-byte file, got %v", err)
			}
			if requests != 0 {
				t.Fatalf("oversized file sent %d requests, want 0", requests)
			}

			if err := upload([]File{FileFromBytes("ok.txt", bytes.Repeat([]byte("x"), 8))}); err != nil {
				t.Fatalf("exactly-at-limit file rejected: %v", err)
			}
			if requests != 1 {
				t.Fatalf("requests = %d, want 1", requests)
			}

			// A streaming Reader must be cut off at the limit instead of being
			// buffered completely.
			reader := &countingReader{remaining: 1 << 30}
			if err := upload([]File{{Name: "stream.bin", Reader: reader}}); !errors.Is(err, ErrFileTooLarge) {
				t.Fatalf("expected ErrFileTooLarge for streamed file, got %v", err)
			}
			if reader.read > 9 {
				t.Errorf("read %d bytes from oversized stream, want at most limit+1 (9)", reader.read)
			}
			if requests != 1 {
				t.Fatalf("oversized stream sent %d requests, want 1", requests)
			}
		})
	}
}
