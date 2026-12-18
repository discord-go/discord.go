package rest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"

	"github.com/discord-go/discord.go/json"
	"github.com/discord-go/discord.go/messages"
)

// File represents a file attachment to be uploaded.
//
// Files created with FileFromBytes or FileFromPath keep their contents in
// memory and can be reused across requests and retries. A File constructed
// manually with only Reader set is one-shot: the request consumes the Reader,
// so later requests see no data. Construct a fresh File (or use FileFromBytes)
// for each upload in that case.
type File struct {
	Name        string
	ContentType string
	Reader      io.Reader

	// data holds the content of Files created by FileFromBytes/FileFromPath so
	// they remain reusable after Reader has been consumed.
	data []byte
}

// FileFromPath loads a local file into an upload that can be reused safely for
// retries and multipart interaction responses. Files larger than
// DefaultMaxFileSize are rejected with ErrFileTooLarge instead of being read
// fully into memory.
func FileFromPath(path string) (File, error) {
	f, err := os.Open(path)
	if err != nil {
		return File{}, err
	}
	defer f.Close()
	if info, statErr := f.Stat(); statErr == nil && info.Mode().IsRegular() && info.Size() > DefaultMaxFileSize {
		return File{}, fmt.Errorf("%w: file %q is %d bytes, maximum is %d bytes", ErrFileTooLarge, path, info.Size(), DefaultMaxFileSize)
	}
	content, err := io.ReadAll(io.LimitReader(f, DefaultMaxFileSize+1))
	if err != nil {
		return File{}, err
	}
	if int64(len(content)) > DefaultMaxFileSize {
		return File{}, fmt.Errorf("%w: file %q exceeds maximum of %d bytes", ErrFileTooLarge, path, DefaultMaxFileSize)
	}
	file := FileFromBytes(filepath.Base(path), content)
	file.ContentType = mime.TypeByExtension(filepath.Ext(path))
	return file, nil
}

// FileFromBytes creates an in-memory upload. The returned File can be reused
// across requests and retries.
func FileFromBytes(name string, content []byte) File {
	return File{Name: name, Reader: bytes.NewReader(content), data: content}
}

// AttachmentMetadata returns the attachment descriptors required in the JSON
// payload for the supplied multipart files. Discord matches them to the
// uploaded files by index, so the descriptors use AttachmentParams rather
// than the response-only Attachment object.
func AttachmentMetadata(files []File) []messages.AttachmentParams {
	attachments := make([]messages.AttachmentParams, 0, len(files))
	for index, file := range files {
		attachments = append(attachments, messages.NewAttachmentParams(index, file.Name))
	}
	return attachments
}

// Max attachment sizes by premium tier. Discord raised the default (no
// boost) upload limit from 8 MiB to 20 MiB.
const (
	MaxAttachmentSizeNone  = 20 * 1024 * 1024
	MaxAttachmentSizeTier1 = 25 * 1024 * 1024
	MaxAttachmentSizeTier2 = 50 * 1024 * 1024
	MaxAttachmentSizeTier3 = 100 * 1024 * 1024
)

// ValidateFilesSize checks if the total size of each file is within the limit for the given tier.
func ValidateFilesSize(fileContents [][]byte, premiumTier int) error {
	maxSize := MaxAttachmentSizeNone
	switch premiumTier {
	case 1:
		maxSize = MaxAttachmentSizeTier1
	case 2:
		maxSize = MaxAttachmentSizeTier2
	case 3:
		maxSize = MaxAttachmentSizeTier3
	}

	for i, content := range fileContents {
		if len(content) > maxSize {
			return fmt.Errorf("file %d exceeds maximum attachment size of %d bytes for premium tier %d", i, maxSize, premiumTier)
		}
	}
	return nil
}

// MaxFilesPerRequest is the maximum number of files Discord accepts in a
// single message or multipart request.
const MaxFilesPerRequest = 10

// DefaultMaxFileSize is the default cap on the size of each uploaded file,
// enforced while reading the file content. It matches Discord's largest
// (tier 3) attachment limit; callers that know the guild's premium tier can
// lower Client.MaxFileSize accordingly.
const DefaultMaxFileSize int64 = MaxAttachmentSizeTier3

var (
	// ErrTooManyFiles is returned when a multipart request includes more than
	// MaxFilesPerRequest files.
	ErrTooManyFiles = errors.New("rest: too many files in multipart request")
	// ErrFileTooLarge is returned when a file exceeds the client's per-file
	// size limit while it is being read.
	ErrFileTooLarge = errors.New("rest: file exceeds maximum upload size")
)

func (c *Client) maxFileSize() int64 {
	if c != nil && c.MaxFileSize > 0 {
		return c.MaxFileSize
	}
	return DefaultMaxFileSize
}

// readFileContents resolves the content of every file while enforcing the
// per-request file count and per-file size limits. Files created by
// FileFromBytes/FileFromPath use their stored content; manually constructed
// Files are read through Reader with an io.LimitReader so an oversized stream
// is never buffered in full.
func (c *Client) readFileContents(files []File) ([][]byte, error) {
	if len(files) > MaxFilesPerRequest {
		return nil, fmt.Errorf("%w: %d files, maximum is %d", ErrTooManyFiles, len(files), MaxFilesPerRequest)
	}
	limit := c.maxFileSize()
	contents := make([][]byte, len(files))
	for i, file := range files {
		if file.data != nil {
			if int64(len(file.data)) > limit {
				return nil, fmt.Errorf("%w: file %q is %d bytes, maximum is %d bytes", ErrFileTooLarge, file.Name, len(file.data), limit)
			}
			contents[i] = file.data
			continue
		}
		if file.Reader == nil {
			contents[i] = []byte{}
			continue
		}
		readLimit := limit + 1
		if readLimit <= 0 { // overflow when limit is math.MaxInt64
			readLimit = limit
		}
		content, err := io.ReadAll(io.LimitReader(file.Reader, readLimit))
		if err != nil {
			return nil, err
		}
		if int64(len(content)) > limit {
			return nil, fmt.Errorf("%w: file %q exceeds maximum of %d bytes", ErrFileTooLarge, file.Name, limit)
		}
		contents[i] = content
	}
	return contents, nil
}

var formHeaderEscaper = strings.NewReplacer("\\", "\\\\", `"`, `\"`, "\r", "", "\n", "")

// escapeFormParam makes a value safe for a quoted form-data header parameter.
func escapeFormParam(value string) string {
	return formHeaderEscaper.Replace(value)
}

// createFormFilePart adds a file part with an explicit Content-Type. Unlike
// multipart.Writer.CreateFormFile, which always sends application/octet-stream,
// it preserves File.ContentType when set.
func createFormFilePart(w *multipart.Writer, field, filename, contentType string) (io.Writer, error) {
	contentType = escapeFormParam(strings.TrimSpace(contentType))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, escapeFormParam(field), escapeFormParam(filename)))
	header.Set("Content-Type", contentType)
	return w.CreatePart(header)
}

// RequestMultipart performs an HTTP request to the Discord API using multipart/form-data.
// It sends the provided payload JSON as `payload_json` and attaches the provided files.
func (c *Client) RequestMultipart(ctx context.Context, method, path string, payload any, files []File, v any) error {
	return c.requestMultipart(ctx, method, path, payload, files, v, true)
}

// RequestMultipartNoAuth performs a multipart request without an Authorization
// header. Discord interaction webhook callbacks use the interaction token in
// the URL and do not require bot-token authorization.
func (c *Client) RequestMultipartNoAuth(ctx context.Context, method, path string, payload any, files []File, v any) error {
	return c.requestMultipart(ctx, method, path, payload, files, v, false)
}

// RequestMultipartForm sends ordinary multipart form fields plus one or more
// files. This is used by Discord endpoints such as sticker creation that do not
// accept payload_json.
func (c *Client) RequestMultipartForm(ctx context.Context, method, path string, fields map[string]string, files []File, v any) error {
	return c.requestMultipartForm(ctx, method, path, fields, "files[0]", files, v, true)
}

func (c *Client) RequestMultipartFormNamedFile(ctx context.Context, method, path string, fields map[string]string, fileField string, files []File, v any) error {
	return c.requestMultipartForm(ctx, method, path, fields, fileField, files, v, true)
}

func (c *Client) requestMultipartForm(ctx context.Context, method, path string, fields map[string]string, fileField string, files []File, v any, authenticate bool) error {
	contents, err := c.readFileContents(files)
	if err != nil {
		return err
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for key, value := range fields {
		if err := writer.WriteField(key, value); err != nil {
			return err
		}
	}
	for index, file := range files {
		field := fileField
		if len(files) > 1 {
			field = fmt.Sprintf("files[%d]", index)
		}
		part, err := createFormFilePart(writer, field, file.Name, file.ContentType)
		if err != nil {
			return err
		}
		if _, err := part.Write(contents[index]); err != nil {
			return err
		}
	}
	if err := writer.Close(); err != nil {
		return err
	}
	return c.sendRequest(ctx, method, path, body.Bytes(), writer.FormDataContentType(), authenticate, jsonDecoder(v))
}

func (c *Client) requestMultipart(ctx context.Context, method, path string, payload any, files []File, v any, authenticate bool) error {
	var fields map[string]string
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		fields = map[string]string{"payload_json": string(data)}
	}
	return c.requestMultipartForm(ctx, method, path, fields, "files[0]", files, v, authenticate)
}
