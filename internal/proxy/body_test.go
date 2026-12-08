package proxy

import (
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type trackingBody struct {
	reader *strings.Reader
	reads  int
	closed int
}

func (b *trackingBody) Read(p []byte) (int, error) {
	b.reads++
	return b.reader.Read(p)
}

func (b *trackingBody) Close() error {
	b.closed++
	return nil
}

type failingBody struct {
	data   []byte
	sent   bool
	closed int
}

func (b *failingBody) Read(p []byte) (int, error) {
	if !b.sent {
		b.sent = true
		copy(p, b.data)
		return len(b.data), errors.New("read failed")
	}
	return 0, io.EOF
}

func (b *failingBody) Close() error {
	b.closed++
	return nil
}

func requestWithBody(body io.ReadCloser, contentLength int64) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.Body = body
	req.ContentLength = contentLength
	return req
}

func TestBufferRequestBodyAbsent(t *testing.T) {
	for name, req := range map[string]*http.Request{
		"nil":         {Body: nil, ContentLength: 0},
		"no body":     requestWithBody(http.NoBody, 0),
		"zero length": requestWithBody(&trackingBody{reader: strings.NewReader("")}, 0),
	} {
		t.Run(name, func(t *testing.T) {
			if body, ok := bufferRequestBody(req, 10); ok || body != nil {
				t.Fatalf("bufferRequestBody = %q, %v; want nil, false", body, ok)
			}
		})
	}
}

func TestBufferRequestBodyEncoded(t *testing.T) {
	original := &trackingBody{reader: strings.NewReader("encoded")}
	req := requestWithBody(original, 7)
	req.Header.Set("Content-Encoding", "gzip")

	if body, ok := bufferRequestBody(req, 10); ok || body != nil {
		t.Fatalf("bufferRequestBody = %q, %v; want nil, false", body, ok)
	}
	if req.Body != original {
		t.Fatal("encoded body was replaced")
	}
	if original.reads != 0 || original.closed != 0 {
		t.Fatalf("encoded body was touched: reads=%d closed=%d", original.reads, original.closed)
	}
}

func TestBufferRequestBodyIdentityEncoding(t *testing.T) {
	original := &trackingBody{reader: strings.NewReader("hello")}
	req := requestWithBody(original, 5)
	req.Header.Set("Content-Encoding", "identity")

	body, ok := bufferRequestBody(req, 10)
	if !ok || string(body) != "hello" {
		t.Fatalf("bufferRequestBody = %q, %v", body, ok)
	}
}

func TestBufferRequestBodyKnownOversized(t *testing.T) {
	original := &trackingBody{reader: strings.NewReader(strings.Repeat("x", 100))}
	req := requestWithBody(original, 100)

	if body, ok := bufferRequestBody(req, 10); ok || body != nil {
		t.Fatalf("bufferRequestBody = %q, %v; want nil, false", body, ok)
	}
	if req.Body != original {
		t.Fatal("known-oversized body was replaced")
	}
	if original.reads != 0 {
		t.Fatalf("known-oversized body was read %d times", original.reads)
	}
	if got, err := io.ReadAll(req.Body); err != nil || len(got) != 100 {
		t.Fatalf("body read = %d bytes, err = %v", len(got), err)
	}
}

func TestBufferRequestBodySuccess(t *testing.T) {
	original := &trackingBody{reader: strings.NewReader("hello")}
	req := requestWithBody(original, 5)

	body, ok := bufferRequestBody(req, 10)
	if !ok || string(body) != "hello" {
		t.Fatalf("bufferRequestBody = %q, %v", body, ok)
	}
	if original.closed != 1 {
		t.Fatalf("original closed %d times, want 1", original.closed)
	}
	if req.ContentLength != 5 {
		t.Fatalf("ContentLength = %d", req.ContentLength)
	}
	got, err := io.ReadAll(req.Body)
	if err != nil || string(got) != "hello" {
		t.Fatalf("replacement body = %q, err = %v", got, err)
	}
}

func TestBufferRequestBodyChunkedOversized(t *testing.T) {
	const size = 100
	original := &trackingBody{reader: strings.NewReader(strings.Repeat("x", size))}
	req := requestWithBody(original, -1)

	if body, ok := bufferRequestBody(req, 10); ok || body != nil {
		t.Fatalf("bufferRequestBody = %q, %v; want nil, false", body, ok)
	}
	if req.Body == original {
		t.Fatal("oversized body was not restored")
	}
	got, err := io.ReadAll(req.Body)
	if err != nil || len(got) != size {
		t.Fatalf("restored body = %d bytes, err = %v; want %d", len(got), err, size)
	}
	if err := req.Body.Close(); err != nil {
		t.Fatalf("close restored body: %v", err)
	}
	if err := req.Body.Close(); err != nil {
		t.Fatalf("close restored body twice: %v", err)
	}
	if original.closed != 1 {
		t.Fatalf("original closed %d times, want 1", original.closed)
	}
}

func TestBufferRequestBodyReadError(t *testing.T) {
	original := &failingBody{data: []byte("abc")}
	req := requestWithBody(original, -1)

	if body, ok := bufferRequestBody(req, 10); ok || body != nil {
		t.Fatalf("bufferRequestBody = %q, %v; want nil, false", body, ok)
	}
	got, err := io.ReadAll(req.Body)
	if err != nil {
		t.Fatalf("read restored body: %v", err)
	}
	if string(got) != "abc" {
		t.Fatalf("restored body = %q, want abc", got)
	}
	if err := req.Body.Close(); err != nil {
		t.Fatalf("close restored body: %v", err)
	}
	if err := req.Body.Close(); err != nil {
		t.Fatalf("close restored body twice: %v", err)
	}
	if original.closed != 1 {
		t.Fatalf("original closed %d times, want 1", original.closed)
	}
}

func TestBufferRequestBodyLimitOverflowGuard(t *testing.T) {
	for _, limit := range []int64{math.MaxInt64, math.MaxInt64 - 1} {
		original := &trackingBody{reader: strings.NewReader("hi")}
		req := requestWithBody(original, 2)
		body, ok := bufferRequestBody(req, limit)
		if !ok || string(body) != "hi" {
			t.Fatalf("limit %d: bufferRequestBody = %q, %v", limit, body, ok)
		}
	}
}

func TestRestoredBodyClosesOriginalOnce(t *testing.T) {
	original := &trackingBody{reader: strings.NewReader("rest")}
	restored := newRestoredBody([]byte("pre-"), original)

	got, err := io.ReadAll(restored)
	if err != nil || string(got) != "pre-rest" {
		t.Fatalf("read = %q, err = %v", got, err)
	}
	if err := restored.Close(); err != nil {
		t.Fatalf("first close: %v", err)
	}
	if err := restored.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
	if original.closed != 1 {
		t.Fatalf("original closed %d times, want 1", original.closed)
	}
}
