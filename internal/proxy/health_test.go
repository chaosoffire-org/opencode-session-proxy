package proxy

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/chaosoffire-org/opencode-session-proxy/internal/resolve"
)

func TestProxyHealthEndpoints(t *testing.T) {
	upstream, capture := newCapturingUpstream(t)
	handler := newTestHandler(t, upstream.URL, resolve.ModeAuto)

	for _, path := range []string{"/-/healthz", "/-/ready", "/healthz"} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(method, path, nil))

			if rec.Code != http.StatusOK {
				t.Fatalf("%s %s status = %d", method, path, rec.Code)
			}
			if got := rec.Header().Get("Cache-Control"); got != "no-store" {
				t.Fatalf("%s %s Cache-Control = %q", method, path, got)
			}
			if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/plain") {
				t.Fatalf("%s %s Content-Type = %q", method, path, got)
			}
			if method == http.MethodHead {
				if rec.Body.Len() != 0 {
					t.Fatalf("%s %s body = %q, want empty", method, path, rec.Body.String())
				}
			} else if got := rec.Body.String(); got != "ok\n" {
				t.Fatalf("%s %s body = %q, want ok", method, path, got)
			}
		}
	}

	if got := len(capture.snapshot()); got != 0 {
		t.Fatalf("upstream calls = %d", got)
	}
}

func TestProxyHealthMethodNotAllowed(t *testing.T) {
	upstream, capture := newCapturingUpstream(t)
	handler := newTestHandler(t, upstream.URL, resolve.ModeAuto)

	for _, path := range []string{"/-/healthz", "/-/ready", "/healthz"} {
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(method, path, nil))

			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("%s %s status = %d, want %d", method, path, rec.Code, http.StatusMethodNotAllowed)
			}
			if got := rec.Header().Get("Allow"); got != "GET, HEAD" {
				t.Fatalf("%s %s Allow = %q", method, path, got)
			}
			if got := rec.Header().Get("Cache-Control"); got != "no-store" {
				t.Fatalf("%s %s Cache-Control = %q", method, path, got)
			}
			if got := rec.Body.String(); got != "method not allowed\n" {
				t.Fatalf("%s %s body = %q", method, path, got)
			}
		}
	}

	if got := len(capture.snapshot()); got != 0 {
		t.Fatalf("upstream calls = %d", got)
	}
}

func TestProxyReadinessDrain(t *testing.T) {
	var draining atomic.Bool
	cfg := testConfig(t, "http://127.0.0.1:1", resolve.ModeAuto)
	handler := New(cfg, Options{
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Draining: &draining,
	})

	check := func(path string, wantStatus int, wantBody string) {
		t.Helper()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != wantStatus {
			t.Fatalf("%s status = %d, want %d", path, rec.Code, wantStatus)
		}
		if got := rec.Body.String(); got != wantBody {
			t.Fatalf("%s body = %q, want %q", path, got, wantBody)
		}
	}

	check("/-/healthz", http.StatusOK, "ok\n")
	check("/-/ready", http.StatusOK, "ok\n")
	check("/healthz", http.StatusOK, "ok\n")

	draining.Store(true)
	check("/-/healthz", http.StatusOK, "ok\n")
	check("/-/ready", http.StatusServiceUnavailable, "not ready\n")
	check("/healthz", http.StatusOK, "ok\n")

	draining.Store(false)
	check("/-/ready", http.StatusOK, "ok\n")
}

func TestProxyHealthDoesNotUseTransport(t *testing.T) {
	var calls atomic.Int64
	cfg := testConfig(t, "http://127.0.0.1:1", resolve.ModeAuto)
	handler := New(cfg, Options{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			calls.Add(1)
			return nil, io.ErrUnexpectedEOF
		}),
	})

	for _, path := range []string{"/-/healthz", "/-/ready", "/healthz"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d", path, rec.Code)
		}
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("transport calls = %d, want 0", got)
	}
}
