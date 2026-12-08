package proxy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/chaosoffire-org/opencode-session-proxy/internal/resolve"
)

const errorJSON = `{"error":{"type":"proxy_error","message":"upstream request failed"}}`

func errorHandlerWithTransport(t *testing.T, transport http.RoundTripper) (*Handler, *bytes.Buffer) {
	t.Helper()
	return errorHandlerWithTransportAtLevel(t, transport, slog.LevelInfo)
}

func errorHandlerWithTransportAtLevel(t *testing.T, transport http.RoundTripper, level slog.Level) (*Handler, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	cfg := testConfig(t, "http://upstream.example", resolve.ModeAuto)
	handler := New(cfg, Options{
		Logger:    slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: level})),
		Transport: transport,
	})
	return handler, &logs
}

func TestProxyReturnsBadGatewayOnUpstreamFailure(t *testing.T) {
	handler, _ := errorHandlerWithTransport(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("connection refused")
	}))

	rec := doRequest(t, handler, `{"messages":[{"role":"user","content":"hello"}]}`, nil)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadGateway)
	}
	if got := rec.Body.String(); got != errorJSON {
		t.Fatalf("body = %q, want %q", got, errorJSON)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type = %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", got)
	}
}

func TestProxyReturnsGatewayTimeoutOnTimeout(t *testing.T) {
	handler, _ := errorHandlerWithTransport(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, timeoutError{}
	}))

	rec := doRequest(t, handler, `{"messages":[{"role":"user","content":"hello"}]}`, nil)
	if rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusGatewayTimeout)
	}
	if got := rec.Body.String(); got != errorJSON {
		t.Fatalf("body = %q, want %q", got, errorJSON)
	}
}

func TestProxyReturnsGatewayTimeoutOnContextDeadline(t *testing.T) {
	handler, _ := errorHandlerWithTransport(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, context.DeadlineExceeded
	}))

	rec := doRequest(t, handler, `{"messages":[{"role":"user","content":"hello"}]}`, nil)
	if rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusGatewayTimeout)
	}
}

func TestProxyCanceledRequestWritesNothing(t *testing.T) {
	handler, logs := errorHandlerWithTransportAtLevel(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("round trip: %w", context.Canceled)
	}), slog.LevelDebug)

	rec := doRequest(t, handler, `{"messages":[{"role":"user","content":"hello"}]}`, nil)
	if rec.Body.Len() != 0 {
		t.Fatalf("body = %q, want empty", rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "" {
		t.Fatalf("Content-Type = %q, want empty", got)
	}
	if !strings.Contains(logs.String(), `"msg":"upstream request canceled"`) {
		t.Fatalf("canceled request was not debug-logged:\n%s", logs.String())
	}
	if !strings.Contains(logs.String(), `"error_type":"canceled"`) {
		t.Fatalf("log does not record the canceled error type:\n%s", logs.String())
	}
	if strings.Contains(logs.String(), `"level":"ERROR"`) {
		t.Fatalf("canceled request was logged at error level:\n%s", logs.String())
	}
	entry := findLogEntry(t, logEntries(t, logs.String()), "request")
	if got := entry["status"]; got != float64(statusClientClosedRequest) {
		t.Fatalf("logged status = %v, want %d", got, statusClientClosedRequest)
	}
}

func TestProxyDoesNotLeakUpstreamErrorText(t *testing.T) {
	const secret = "upstream-secret-error-detail"
	handler, logs := errorHandlerWithTransport(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New(secret)
	}))

	rec := doRequest(t, handler, `{"messages":[{"role":"user","content":"hello"}]}`, nil)
	if strings.Contains(rec.Body.String(), secret) {
		t.Fatalf("response leaked the upstream error: %s", rec.Body.String())
	}
	if strings.Contains(logs.String(), secret) {
		t.Fatalf("info log leaked the upstream error:\n%s", logs.String())
	}
	if !strings.Contains(logs.String(), `"error_type":"upstream"`) {
		t.Fatalf("log does not record the upstream error type:\n%s", logs.String())
	}
}
