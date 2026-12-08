package proxy

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStatusWriterRecordsStatusAndBytes(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &statusWriter{ResponseWriter: rec}

	if got := w.Status(); got != http.StatusOK {
		t.Fatalf("initial Status() = %d", got)
	}
	w.WriteHeader(http.StatusCreated)
	if _, err := w.Write([]byte("hello")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if got := w.Status(); got != http.StatusCreated {
		t.Fatalf("Status() = %d, want 201", got)
	}
	if got := w.Bytes(); got != 5 {
		t.Fatalf("Bytes() = %d, want 5", got)
	}
	if rec.Code != http.StatusCreated {
		t.Fatalf("underlying status = %d", rec.Code)
	}
}

func TestStatusWriterImplicitOK(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &statusWriter{ResponseWriter: rec}
	if _, err := w.Write([]byte("x")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if got := w.Status(); got != http.StatusOK {
		t.Fatalf("Status() = %d", got)
	}
	if got := rec.Code; got != http.StatusOK {
		t.Fatalf("underlying status = %d", got)
	}
}

func TestStatusWriterInformationalResponses(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &statusWriter{ResponseWriter: rec}

	w.WriteHeader(http.StatusEarlyHints)
	if got := w.Status(); got != http.StatusOK {
		t.Fatalf("1xx overwrote the status: %d", got)
	}
	w.WriteHeader(http.StatusOK)
	w.WriteHeader(http.StatusInternalServerError)
	if got := w.Status(); got != http.StatusOK {
		t.Fatalf("final Status() = %d, want 200", got)
	}
}

func TestStatusWriterSwitchingProtocols(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &statusWriter{ResponseWriter: rec}
	w.WriteHeader(http.StatusSwitchingProtocols)
	if got := w.Status(); got != http.StatusSwitchingProtocols {
		t.Fatalf("Status() = %d, want 101", got)
	}
}

func TestStatusWriterReadFrom(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &statusWriter{ResponseWriter: rec}
	n, err := w.ReadFrom(strings.NewReader("hello"))
	if err != nil {
		t.Fatalf("ReadFrom: %v", err)
	}
	if n != 5 || w.Bytes() != 5 {
		t.Fatalf("ReadFrom = %d, Bytes = %d", n, w.Bytes())
	}
	if got := w.Status(); got != http.StatusOK {
		t.Fatalf("Status() = %d", got)
	}
	if got := rec.Body.String(); got != "hello" {
		t.Fatalf("body = %q", got)
	}
}

type readerFromRecorder struct {
	*httptest.ResponseRecorder
}

func (r *readerFromRecorder) ReadFrom(src io.Reader) (int64, error) {
	return io.Copy(r.ResponseRecorder.Body, src)
}

func TestStatusWriterReadFromUsesUnderlyingReaderFrom(t *testing.T) {
	rec := &readerFromRecorder{ResponseRecorder: httptest.NewRecorder()}
	w := &statusWriter{ResponseWriter: rec}
	n, err := w.ReadFrom(strings.NewReader("hello"))
	if err != nil {
		t.Fatalf("ReadFrom: %v", err)
	}
	if n != 5 || w.Bytes() != 5 {
		t.Fatalf("ReadFrom = %d, Bytes = %d", n, w.Bytes())
	}
	if got := rec.Body.String(); got != "hello" {
		t.Fatalf("body = %q", got)
	}
}

func TestStatusWriterFlush(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &statusWriter{ResponseWriter: rec}
	w.Flush()
	if !rec.Flushed {
		t.Fatal("Flush did not reach the underlying writer")
	}
}

func TestStatusWriterPushUnsupported(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &statusWriter{ResponseWriter: rec}
	if err := w.Push("/x", nil); err != http.ErrNotSupported {
		t.Fatalf("Push error = %v", err)
	}
}

func TestStatusWriterHijackUnsupported(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &statusWriter{ResponseWriter: rec}
	if _, _, err := w.Hijack(); err != http.ErrNotSupported {
		t.Fatalf("Hijack error = %v", err)
	}
}

type hijackRecorder struct {
	*httptest.ResponseRecorder
}

func (h *hijackRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return nil, nil, nil
}

func TestStatusWriterHijackRecords101(t *testing.T) {
	rec := &hijackRecorder{ResponseRecorder: httptest.NewRecorder()}
	w := &statusWriter{ResponseWriter: rec}
	if _, _, err := w.Hijack(); err != nil {
		t.Fatalf("Hijack: %v", err)
	}
	if got := w.Status(); got != http.StatusSwitchingProtocols {
		t.Fatalf("Status() = %d, want 101", got)
	}
}

func TestStatusWriterUnwrap(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &statusWriter{ResponseWriter: rec}
	if got := w.Unwrap(); got != rec {
		t.Fatalf("Unwrap() = %v, want the recorder", got)
	}
}

func TestStatusWriterMarkStatus(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &statusWriter{ResponseWriter: rec}
	w.markStatus(statusClientClosedRequest)
	if got := w.Status(); got != statusClientClosedRequest {
		t.Fatalf("Status() = %d, want %d", got, statusClientClosedRequest)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("markStatus wrote a body: %q", rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "" {
		t.Fatalf("markStatus wrote a header: %q", got)
	}

	written := &statusWriter{ResponseWriter: httptest.NewRecorder()}
	written.WriteHeader(http.StatusCreated)
	written.markStatus(statusClientClosedRequest)
	if got := written.Status(); got != http.StatusCreated {
		t.Fatalf("markStatus overwrote status %d with %d", http.StatusCreated, got)
	}
}
