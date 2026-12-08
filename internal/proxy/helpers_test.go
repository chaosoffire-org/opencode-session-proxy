package proxy

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/chaosoffire-org/opencode-session-proxy/internal/config"
	"github.com/chaosoffire-org/opencode-session-proxy/internal/resolve"
)

var sessionIDPattern = regexp.MustCompile(`^ses_[0-9a-f]{12}[0-9A-Za-z]{14}$`)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type timeoutError struct{}

func (timeoutError) Error() string   { return "i/o timeout" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }

type capturedRequest struct {
	path       string
	rawQuery   string
	forceQuery bool
	header     http.Header
	body       []byte
}

type upstreamCapture struct {
	mu       sync.Mutex
	requests []capturedRequest
}

func (c *upstreamCapture) snapshot() []capturedRequest {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]capturedRequest, len(c.requests))
	copy(out, c.requests)
	return out
}

func newCapturingUpstream(t *testing.T) (*httptest.Server, *upstreamCapture) {
	t.Helper()

	capture := &upstreamCapture{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		capture.mu.Lock()
		capture.requests = append(capture.requests, capturedRequest{
			path:       r.URL.Path,
			rawQuery:   r.URL.RawQuery,
			forceQuery: r.URL.ForceQuery,
			header:     r.Header.Clone(),
			body:       body,
		})
		capture.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(server.Close)
	return server, capture
}

func testConfig(t *testing.T, upstream string, mode resolve.Mode) config.Config {
	t.Helper()

	target, err := url.Parse(upstream)
	if err != nil {
		t.Fatalf("parse upstream: %v", err)
	}
	return config.Config{
		ListenAddr:                    ":0",
		Upstream:                      target,
		SessionHeader:                 config.DefaultSessionHeader,
		SessionMode:                   mode,
		OpenCodeUserAgent:             config.DefaultOpenCodeUserAgent,
		OpenCodeClient:                config.DefaultOpenCodeClient,
		SupportedUserAgentPrefixes:    config.DefaultSupportedUserAgentPrefixes(),
		MaxBodyBytes:                  config.DefaultMaxBodyBytes,
		UpstreamResponseHeaderTimeout: config.DefaultUpstreamResponseHeaderTimeout,
		ShutdownTimeout:               config.DefaultShutdownTimeout,
	}
}

func newTestHandler(t *testing.T, upstream string, mode resolve.Mode) *Handler {
	t.Helper()
	return New(testConfig(t, upstream, mode), Options{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
}

func newTestHandlerWithConfig(t *testing.T, cfg config.Config) *Handler {
	t.Helper()
	return New(cfg, Options{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
}

func doRequest(t *testing.T, handler http.Handler, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	return doRequestToPath(t, handler, "/v1/chat/completions", body, headers)
}

func doRequestToPath(t *testing.T, handler http.Handler, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for key, value := range headers {
		req.Header.Set(key, value)
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func testSessionID(fill string) string {
	return "ses_" + strings.Repeat(fill, 12) + strings.Repeat("B", 14)
}
