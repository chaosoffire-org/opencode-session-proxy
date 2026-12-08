package proxy

import (
	"bufio"
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/chaosoffire-org/opencode-session-proxy/internal/resolve"
	"github.com/chaosoffire-org/opencode-session-proxy/internal/session"
)

var (
	requestIDPattern   = regexp.MustCompile(`^[0-9a-f]{32}$`)
	sessionHashPattern = regexp.MustCompile(`^[0-9a-f]{8}$`)
)

func bufferLogger() (*bytes.Buffer, *slog.Logger) {
	var buf bytes.Buffer
	return &buf, slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

func logEntries(t *testing.T, logs string) []map[string]any {
	t.Helper()
	var entries []map[string]any
	scanner := bufio.NewScanner(strings.NewReader(logs))
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal(line, &entry); err != nil {
			t.Fatalf("invalid log line %q: %v", line, err)
		}
		entries = append(entries, entry)
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan logs: %v", err)
	}
	return entries
}

func findLogEntry(t *testing.T, entries []map[string]any, message string) map[string]any {
	t.Helper()
	for _, entry := range entries {
		if entry["msg"] == message {
			return entry
		}
	}
	t.Fatalf("no log entry with msg %q in %v", message, entries)
	return nil
}

func TestRequestLogFields(t *testing.T) {
	upstream, _ := newCapturingUpstream(t)
	logs, logger := bufferLogger()
	handler := New(testConfig(t, upstream.URL, resolve.ModeAuto), Options{Logger: logger})

	doRequest(t, handler, `{"model":"gpt-4o","messages":[{"role":"system","content":"You are a coding agent."},{"role":"user","content":"Fix the failing test."}]}`, nil)

	entries := logEntries(t, logs.String())
	entry := findLogEntry(t, entries, "request")

	requestID, _ := entry["request_id"].(string)
	if !requestIDPattern.MatchString(requestID) {
		t.Fatalf("request_id = %q, want 32 lowercase hex", requestID)
	}
	if got := entry["method"]; got != "POST" {
		t.Fatalf("method = %v", got)
	}
	if got := entry["path"]; got != "/v1/chat/completions" {
		t.Fatalf("path = %v", got)
	}
	if got := entry["status"]; got != float64(http.StatusOK) {
		t.Fatalf("status = %v", got)
	}
	if bytesCount, ok := entry["bytes"].(float64); !ok || bytesCount <= 0 {
		t.Fatalf("bytes = %v", entry["bytes"])
	}
	if _, ok := entry["duration_ms"].(float64); !ok {
		t.Fatalf("duration_ms = %v", entry["duration_ms"])
	}
	if got := entry["session_source"]; got != string(resolve.SourceDerived) {
		t.Fatalf("session_source = %v", got)
	}
	if got := entry["session_id"]; got != "ses_452e7da8bfca1JwFxu9eME0XF1" {
		t.Fatalf("session_id = %v", got)
	}
	if _, ok := entry["query"]; ok {
		t.Fatalf("log contains a query field: %v", entry)
	}
}

func TestClientSessionLogRedaction(t *testing.T) {
	upstream, _ := newCapturingUpstream(t)
	logs, logger := bufferLogger()
	handler := New(testConfig(t, upstream.URL, resolve.ModeAuto), Options{Logger: logger})

	const (
		clientSession = "super-secret-client-session"
		authSecret    = "Bearer auth-secret-value"
		apiKey        = "api-secret-value"
		querySecret   = "query-secret-value"
		bodyMarker    = "body-secret-marker"
		userAgent     = "curl/8.18.0"
	)
	doRequestToPath(t, handler, "/v1/chat/completions?token="+querySecret,
		`{"messages":[{"role":"user","content":"`+bodyMarker+`"}]}`,
		map[string]string{
			"X-Session-Id":  clientSession,
			"Authorization": authSecret,
			"x-api-key":     apiKey,
			"User-Agent":    userAgent,
		})

	raw := logs.String()
	for _, secret := range []string{clientSession, authSecret, apiKey, querySecret, bodyMarker, userAgent} {
		if strings.Contains(raw, secret) {
			t.Fatalf("log leaked %q:\n%s", secret, raw)
		}
	}

	entry := findLogEntry(t, logEntries(t, raw), "request")
	if got := entry["session_source"]; got != string(resolve.SourceClient) {
		t.Fatalf("session_source = %v", got)
	}
	if _, ok := entry["session_id"]; ok {
		t.Fatalf("client session value was logged: %v", entry)
	}
	hash, ok := entry["session_id_hash"].(string)
	if !ok || !sessionHashPattern.MatchString(hash) {
		t.Fatalf("session_id_hash = %v, want 8 hex characters", entry["session_id_hash"])
	}
}

func TestFallbackLogRedaction(t *testing.T) {
	upstream, _ := newCapturingUpstream(t)
	logs, logger := bufferLogger()
	handler := New(testConfig(t, upstream.URL, resolve.ModeAuto), Options{Logger: logger})

	const bodyMarker = "fallback-body-secret"
	doRequest(t, handler, `{"unknown":"`+bodyMarker+`"}`, map[string]string{
		"User-Agent":    "curl/8.18.0",
		"Authorization": "Bearer fallback-auth-secret",
	})

	raw := logs.String()
	for _, secret := range []string{bodyMarker, "fallback-auth-secret", "curl/8.18.0"} {
		if strings.Contains(raw, secret) {
			t.Fatalf("log leaked %q:\n%s", secret, raw)
		}
	}

	entry := findLogEntry(t, logEntries(t, raw), "request")
	if got := entry["session_source"]; got != string(resolve.SourceFallback) {
		t.Fatalf("session_source = %v", got)
	}
	if got := entry["session_id"]; got != string(session.FallbackID) {
		t.Fatalf("session_id = %v", got)
	}
}

func TestPassthroughLogSource(t *testing.T) {
	upstream, _ := newCapturingUpstream(t)
	logs, logger := bufferLogger()
	handler := New(testConfig(t, upstream.URL, resolve.ModeAuto), Options{Logger: logger})

	doRequestToPath(t, handler, "/openai/v1/embeddings", `{"input":["hello"]}`, nil)

	entry := findLogEntry(t, logEntries(t, logs.String()), "request")
	if got := entry["session_source"]; got != "passthrough" {
		t.Fatalf("session_source = %v", got)
	}
	if _, ok := entry["session_id"]; ok {
		t.Fatalf("passthrough logged a session_id: %v", entry)
	}
	if _, ok := entry["session_id_hash"]; ok {
		t.Fatalf("passthrough logged a session_id_hash: %v", entry)
	}
}

func TestHealthRequestsAreNotLoggedAtInfo(t *testing.T) {
	upstream, _ := newCapturingUpstream(t)
	logs, logger := bufferLogger()
	handler := New(testConfig(t, upstream.URL, resolve.ModeAuto), Options{Logger: logger})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/-/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := strings.TrimSpace(logs.String()); got != "" {
		t.Fatalf("health request was logged: %s", got)
	}
}

func TestRequestIDsAreDistinct(t *testing.T) {
	upstream, _ := newCapturingUpstream(t)
	logs, logger := bufferLogger()
	handler := New(testConfig(t, upstream.URL, resolve.ModeAuto), Options{Logger: logger})

	doRequest(t, handler, `{"messages":[{"role":"user","content":"one"}]}`, nil)
	doRequest(t, handler, `{"messages":[{"role":"user","content":"two"}]}`, nil)

	entries := logEntries(t, logs.String())
	var ids []string
	for _, entry := range entries {
		if entry["msg"] == "request" {
			id, _ := entry["request_id"].(string)
			ids = append(ids, id)
		}
	}
	if len(ids) != 2 {
		t.Fatalf("request logs = %d, want 2", len(ids))
	}
	if ids[0] == ids[1] {
		t.Fatalf("request IDs are not distinct: %q", ids[0])
	}
	for _, id := range ids {
		if !requestIDPattern.MatchString(id) {
			t.Fatalf("request_id = %q", id)
		}
	}
}

func TestErrorLogFields(t *testing.T) {
	logs, logger := bufferLogger()
	cfg := testConfig(t, "http://upstream.example", resolve.ModeAuto)
	handler := New(cfg, Options{
		Logger: logger,
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, timeoutError{}
		}),
	})

	doRequestToPath(t, handler, "/v1/chat/completions?token=query-secret", `{"messages":[{"role":"user","content":"hi"}]}`, nil)

	raw := logs.String()
	if strings.Contains(raw, "query-secret") {
		t.Fatalf("error log leaked the query string:\n%s", raw)
	}
	entry := findLogEntry(t, logEntries(t, raw), "upstream request failed")
	if id, _ := entry["request_id"].(string); !requestIDPattern.MatchString(id) {
		t.Fatalf("request_id = %v", entry["request_id"])
	}
	if got := entry["path"]; got != "/v1/chat/completions" {
		t.Fatalf("path = %v", got)
	}
	if got := entry["error_type"]; got != "timeout" {
		t.Fatalf("error_type = %v", got)
	}
	if _, ok := entry["err"]; ok {
		t.Fatalf("error detail was logged at info: %v", entry)
	}
}

func TestSanitizeLogValue(t *testing.T) {
	if got := sanitizeLogValue("a\x00b\nc\x7fd"); got != "abcd" {
		t.Fatalf("sanitizeLogValue = %q", got)
	}
	long := strings.Repeat("x", 2000)
	if got := sanitizeLogValue(long); len(got) > 520 {
		t.Fatalf("sanitizeLogValue did not truncate: %d bytes", len(got))
	}
}
