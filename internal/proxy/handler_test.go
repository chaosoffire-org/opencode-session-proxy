package proxy

import (
	"bufio"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chaosoffire-org/opencode-session-proxy/internal/config"
	"github.com/chaosoffire-org/opencode-session-proxy/internal/resolve"
	"github.com/chaosoffire-org/opencode-session-proxy/internal/session"
)

func TestProxyAddsDerivedSessionAndUserAgent(t *testing.T) {
	upstream, capture := newCapturingUpstream(t)
	handler := newTestHandler(t, upstream.URL, resolve.ModeAuto)

	body := `{"model":"deepseek-v4.1-flash","messages":[{"role":"system","content":"sys"},{"role":"user","content":"hello"}]}`
	rec := doRequest(t, handler, body, nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	requests := capture.snapshot()
	if len(requests) != 1 {
		t.Fatalf("upstream calls = %d", len(requests))
	}

	sessionID := requests[0].header.Get("X-Opencode-Session")
	if !sessionIDPattern.MatchString(sessionID) {
		t.Fatalf("session header = %q", sessionID)
	}
	for _, name := range []string{"X-Opencode-Session-Id", "X-Session-Id", "X-Session-Affinity"} {
		if got := requests[0].header.Get(name); got != sessionID {
			t.Fatalf("%s = %q, want %q", name, got, sessionID)
		}
	}
	if got := requests[0].header.Get("User-Agent"); got != config.DefaultOpenCodeUserAgent {
		t.Fatalf("User-Agent = %q, want %q", got, config.DefaultOpenCodeUserAgent)
	}
	if got := requests[0].header.Get("X-Opencode-Client"); got != config.DefaultOpenCodeClient {
		t.Fatalf("X-Opencode-Client = %q, want %q", got, config.DefaultOpenCodeClient)
	}
	if got := string(requests[0].body); got != body {
		t.Fatalf("body changed:\n got: %s\nwant: %s", got, body)
	}
}

func TestProxyJoinsUpstreamPathAndKeepsQuery(t *testing.T) {
	upstream, capture := newCapturingUpstream(t)
	handler := newTestHandler(t, upstream.URL+"/inference/go", resolve.ModeAuto)

	rec := doRequestToPath(t, handler, "/openai/v1/chat/completions?foo=bar&baz=1", `{"messages":[{"role":"user","content":"hello"}]}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}

	requests := capture.snapshot()
	if len(requests) != 1 {
		t.Fatalf("upstream calls = %d", len(requests))
	}
	if got, want := requests[0].path, "/inference/go/openai/v1/chat/completions"; got != want {
		t.Fatalf("upstream path = %q, want %q", got, want)
	}
	if got, want := requests[0].rawQuery, "foo=bar&baz=1"; got != want {
		t.Fatalf("upstream query = %q, want %q", got, want)
	}
}

func TestProxyPreservesRawQueryExactly(t *testing.T) {
	cases := []struct {
		name       string
		rawQuery   string
		forceQuery bool
	}{
		{"semicolon", "a=1;b=2", false},
		{"invalid percent", "x=%zz", false},
		{"empty force query", "", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			upstream, capture := newCapturingUpstream(t)
			handler := newTestHandler(t, upstream.URL, resolve.ModeAuto)

			body := `{"messages":[{"role":"user","content":"hello"}]}`
			req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.URL.RawQuery = tc.rawQuery
			req.URL.ForceQuery = tc.forceQuery

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d", rec.Code)
			}
			requests := capture.snapshot()
			if len(requests) != 1 {
				t.Fatalf("upstream calls = %d", len(requests))
			}
			if got := requests[0].rawQuery; got != tc.rawQuery {
				t.Fatalf("upstream RawQuery = %q, want %q", got, tc.rawQuery)
			}
			if got := requests[0].forceQuery; got != tc.forceQuery {
				t.Fatalf("upstream ForceQuery = %v, want %v", got, tc.forceQuery)
			}
		})
	}
}

func TestSessionHeaderNames(t *testing.T) {
	cases := []struct {
		name    string
		primary string
		want    string
	}{
		{
			name:    "default dedupes canonical",
			primary: config.DefaultSessionHeader,
			want:    "x-opencode-session|x-opencode-session-id|X-Session-Id|X-Session-Affinity",
		},
		{
			name:    "custom primary first",
			primary: "X-Custom-Session",
			want:    "X-Custom-Session|x-opencode-session|x-opencode-session-id|X-Session-Id|X-Session-Affinity",
		},
		{
			name:    "case-insensitive dedupe",
			primary: "X-OPENCODE-SESSION",
			want:    "X-OPENCODE-SESSION|x-opencode-session-id|X-Session-Id|X-Session-Affinity",
		},
		{
			name:    "empty primary skipped",
			primary: "",
			want:    "x-opencode-session|x-opencode-session-id|X-Session-Id|X-Session-Affinity",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := strings.Join(sessionHeaderNames(tc.primary), "|"); got != tc.want {
				t.Fatalf("sessionHeaderNames(%q) = %q, want %q", tc.primary, got, tc.want)
			}
		})
	}
}

func TestProxySessionStableAcrossTurns(t *testing.T) {
	upstream, capture := newCapturingUpstream(t)
	handler := newTestHandler(t, upstream.URL, resolve.ModeAuto)

	firstBody := `{"messages":[{"role":"system","content":"sys"},{"role":"user","content":"hello"}]}`
	secondBody := `{"messages":[{"role":"system","content":"sys"},{"role":"user","content":"hello"},{"role":"assistant","content":"hi"},{"role":"user","content":"again"}]}`

	doRequest(t, handler, firstBody, nil)
	doRequest(t, handler, secondBody, nil)

	requests := capture.snapshot()
	if len(requests) != 2 {
		t.Fatalf("upstream calls = %d", len(requests))
	}
	first := requests[0].header.Get("X-Opencode-Session")
	second := requests[1].header.Get("X-Opencode-Session")
	if first == "" || first != second {
		t.Fatalf("session ids differ: %q != %q", first, second)
	}
}

func TestProxySessionChangesWithPrompt(t *testing.T) {
	upstream, capture := newCapturingUpstream(t)
	handler := newTestHandler(t, upstream.URL, resolve.ModeAuto)

	doRequest(t, handler, `{"messages":[{"role":"user","content":"hello"}]}`, nil)
	doRequest(t, handler, `{"messages":[{"role":"user","content":"goodbye"}]}`, nil)

	requests := capture.snapshot()
	if len(requests) != 2 {
		t.Fatalf("upstream calls = %d", len(requests))
	}
	if requests[0].header.Get("X-Opencode-Session") == requests[1].header.Get("X-Opencode-Session") {
		t.Fatal("different prompts produced the same session id")
	}
}

func TestProxyAutoModeUsesClientSession(t *testing.T) {
	upstream, capture := newCapturingUpstream(t)
	handler := newTestHandler(t, upstream.URL, resolve.ModeAuto)
	clientSession := testSessionID("a")

	rec := doRequest(t, handler, `{"messages":[{"role":"user","content":"hello"}]}`, map[string]string{
		"X-Session-Id": clientSession,
		"User-Agent":   "claude-cli/2.0.0",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}

	requests := capture.snapshot()
	if len(requests) != 1 {
		t.Fatalf("upstream calls = %d", len(requests))
	}
	if got := requests[0].header.Get("X-Opencode-Session"); got != clientSession {
		t.Fatalf("session = %q, want %q", got, clientSession)
	}
	if got := requests[0].header.Get("User-Agent"); got != "claude-cli/2.0.0" {
		t.Fatalf("User-Agent = %q, want claude-cli/2.0.0", got)
	}
	if got := requests[0].header.Get("X-Opencode-Client"); got != "" {
		t.Fatalf("X-Opencode-Client = %q, want empty for supported client", got)
	}
}

func TestProxyPreservesClientSession(t *testing.T) {
	upstream, capture := newCapturingUpstream(t)
	handler := newTestHandler(t, upstream.URL, resolve.ModeAuto)
	clientSession := "not-a-ses-shaped-client-id"
	body := `{"messages":[{"role":"user","content":"hello"}]}`

	doRequest(t, handler, body, map[string]string{
		"X-Session-Id": clientSession,
	})

	requests := capture.snapshot()
	if len(requests) != 1 {
		t.Fatalf("upstream calls = %d", len(requests))
	}
	req := requests[0]
	if got := req.header.Get("X-Session-Id"); got != clientSession {
		t.Fatalf("X-Session-Id = %q, want %q", got, clientSession)
	}
	if got := req.header.Get("X-Opencode-Session"); got != clientSession {
		t.Fatalf("X-Opencode-Session = %q, want %q", got, clientSession)
	}
	if got := string(req.body); got != body {
		t.Fatalf("body changed: %s", got)
	}
}

func TestProxyClientSessionSkipsBodyParsing(t *testing.T) {
	upstream, capture := newCapturingUpstream(t)
	cfg := testConfig(t, upstream.URL, resolve.ModeAuto)
	cfg.MaxBodyBytes = 1
	handler := newTestHandlerWithConfig(t, cfg)
	clientSession := "native-session-id"

	body := `{"messages":[{"role":"user","content":"this body is larger than one byte"}]}`
	doRequest(t, handler, body, map[string]string{
		"X-Session-Id": clientSession,
	})

	requests := capture.snapshot()
	if len(requests) != 1 {
		t.Fatalf("upstream calls = %d", len(requests))
	}
	if got := requests[0].header.Get("X-Opencode-Session"); got != clientSession {
		t.Fatalf("session = %q, want %q", got, clientSession)
	}
	if got := string(requests[0].body); got != body {
		t.Fatalf("body changed: %s", got)
	}
}

func TestProxyClientSessionPreservesUserAgent(t *testing.T) {
	upstream, capture := newCapturingUpstream(t)
	handler := newTestHandler(t, upstream.URL, resolve.ModeAuto)

	doRequest(t, handler, `{"messages":[{"role":"user","content":"hello"}]}`, map[string]string{
		"X-Session-Id": "native-session-id",
		"User-Agent":   "curl/8.18.0",
	})

	requests := capture.snapshot()
	if len(requests) != 1 {
		t.Fatalf("upstream calls = %d", len(requests))
	}
	if got := requests[0].header.Get("User-Agent"); got != "curl/8.18.0" {
		t.Fatalf("User-Agent = %q, want curl/8.18.0", got)
	}
}

func TestProxyClientModeUsesFixedFallback(t *testing.T) {
	upstream, capture := newCapturingUpstream(t)
	handler := newTestHandler(t, upstream.URL, resolve.ModeClient)

	body := `{"messages":[{"role":"user","content":"hello"}]}`
	doRequest(t, handler, body, nil)

	requests := capture.snapshot()
	if len(requests) != 1 {
		t.Fatalf("upstream calls = %d", len(requests))
	}
	got := requests[0].header.Get("X-Opencode-Session")
	if got != string(session.FallbackID) {
		t.Fatalf("session = %q, want %q", got, session.FallbackID)
	}
}

func TestProxyClientModeUsesClientSession(t *testing.T) {
	upstream, capture := newCapturingUpstream(t)
	handler := newTestHandler(t, upstream.URL, resolve.ModeClient)
	clientSession := testSessionID("c")

	doRequest(t, handler, `{"messages":[{"role":"user","content":"hello"}]}`, map[string]string{
		"X-Session-Id": clientSession,
	})

	requests := capture.snapshot()
	if len(requests) != 1 {
		t.Fatalf("upstream calls = %d", len(requests))
	}
	if got := requests[0].header.Get("X-Opencode-Session"); got != clientSession {
		t.Fatalf("session = %q, want %q", got, clientSession)
	}
}

func TestProxyRewritesUnsupportedUserAgent(t *testing.T) {
	upstream, capture := newCapturingUpstream(t)
	handler := newTestHandler(t, upstream.URL, resolve.ModeAuto)

	doRequest(t, handler, `{"messages":[{"role":"user","content":"hello"}]}`, map[string]string{
		"User-Agent": "curl/8.18.0",
	})

	requests := capture.snapshot()
	if len(requests) != 1 {
		t.Fatalf("upstream calls = %d", len(requests))
	}
	if got := requests[0].header.Get("User-Agent"); got != config.DefaultOpenCodeUserAgent {
		t.Fatalf("User-Agent = %q, want %q", got, config.DefaultOpenCodeUserAgent)
	}
	if got := requests[0].header.Get("X-Opencode-Client"); got != config.DefaultOpenCodeClient {
		t.Fatalf("X-Opencode-Client = %q, want %q", got, config.DefaultOpenCodeClient)
	}
}

func TestProxyPreservesSupportedUserAgent(t *testing.T) {
	upstream, capture := newCapturingUpstream(t)
	handler := newTestHandler(t, upstream.URL, resolve.ModeAuto)

	doRequest(t, handler, `{"messages":[{"role":"user","content":"hello"}]}`, map[string]string{
		"User-Agent": "codex_cli_rs/0.50.0",
	})

	requests := capture.snapshot()
	if len(requests) != 1 {
		t.Fatalf("upstream calls = %d", len(requests))
	}
	if got := requests[0].header.Get("User-Agent"); got != "codex_cli_rs/0.50.0" {
		t.Fatalf("User-Agent = %q, want codex_cli_rs/0.50.0", got)
	}
	if got := requests[0].header.Get("X-Opencode-Client"); got != "" {
		t.Fatalf("X-Opencode-Client = %q, want empty for supported client", got)
	}
}

func TestProxyPassthroughRoutes(t *testing.T) {
	cases := []struct {
		path string
		body string
	}{
		{"/openai/v1/embeddings", `{"model":"text-embedding-3-small","input":["hello"]}`},
		{"/openai/v1/embedding", `{"model":"text-embedding-3-small","input":["hello"]}`},
		{"/openai/v1/decisions", `{"model":"jev-1.14","state":"x","questions":{}}`},
		{"/api/decision", `{"model":"jev-1.14","state":"x","questions":{}}`},
		{"/systemone/v1/systemone", `{"model":"jev-1.14","state":"x","questions":{}}`},
		{"/v1/models/text-embedding-004:embedContent", `{"content":{"parts":[{"text":"hello"}]}}`},
		{"/v1/models/text-embedding-004:batchEmbedContents", `{"requests":[]}`},
	}

	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			upstream, capture := newCapturingUpstream(t)
			handler := newTestHandler(t, upstream.URL, resolve.ModeAuto)

			rec := doRequestToPath(t, handler, tc.path, tc.body, map[string]string{
				"User-Agent": "curl/8.18.0",
			})
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d", rec.Code)
			}

			requests := capture.snapshot()
			if len(requests) != 1 {
				t.Fatalf("upstream calls = %d", len(requests))
			}
			req := requests[0]
			for _, name := range []string{
				"X-Opencode-Session",
				"X-Opencode-Session-Id",
				"X-Session-Id",
				"X-Session-Affinity",
				"X-Opencode-Client",
			} {
				if got := req.header.Get(name); got != "" {
					t.Fatalf("%s = %q, want empty for passthrough", name, got)
				}
			}
			if got := req.header.Get("User-Agent"); got != "curl/8.18.0" {
				t.Fatalf("User-Agent = %q, want curl/8.18.0", got)
			}
			if got := string(req.body); got != tc.body {
				t.Fatalf("body changed:\n got: %s\nwant: %s", got, tc.body)
			}
		})
	}
}

func TestProxyPassthroughDoesNotAddUserAgent(t *testing.T) {
	upstream, capture := newCapturingUpstream(t)
	handler := newTestHandler(t, upstream.URL, resolve.ModeAuto)

	rec := doRequestToPath(t, handler, "/openai/v1/embeddings", `{"model":"text-embedding-3-small","input":["hello"]}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}

	requests := capture.snapshot()
	if len(requests) != 1 {
		t.Fatalf("upstream calls = %d", len(requests))
	}
	if got := requests[0].header.Get("User-Agent"); got != "" {
		t.Fatalf("User-Agent = %q, want empty for passthrough", got)
	}
}

func TestProxyPassthroughIsCaseSensitive(t *testing.T) {
	paths := []string{
		"/openai/v1/EMBEDDINGS",
		"/SYSTEMONE",
		"/v1/DECISIONS",
		"/v1/models/text-embedding-004:EmbedContent",
	}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			upstream, capture := newCapturingUpstream(t)
			handler := newTestHandler(t, upstream.URL, resolve.ModeAuto)

			doRequestToPath(t, handler, path, `{"messages":[{"role":"user","content":"hello"}]}`, nil)

			requests := capture.snapshot()
			if len(requests) != 1 {
				t.Fatalf("upstream calls = %d", len(requests))
			}
			if got := requests[0].header.Get("X-Opencode-Session"); !sessionIDPattern.MatchString(got) {
				t.Fatalf("session = %q, want a session for uppercase path %q", got, path)
			}
		})
	}
}

func TestProxyNonSegmentDecisionPathGetsSession(t *testing.T) {
	upstream, capture := newCapturingUpstream(t)
	handler := newTestHandler(t, upstream.URL, resolve.ModeAuto)

	doRequestToPath(t, handler, "/v1/decisionXYZ", `{"messages":[{"role":"user","content":"hello"}]}`, nil)

	requests := capture.snapshot()
	if len(requests) != 1 {
		t.Fatalf("upstream calls = %d", len(requests))
	}
	if got := requests[0].header.Get("X-Opencode-Session"); !sessionIDPattern.MatchString(got) {
		t.Fatalf("session = %q, want a session for a non-passthrough path", got)
	}
}

func TestProxyDoesNotHashOversizedBody(t *testing.T) {
	upstream, capture := newCapturingUpstream(t)
	cfg := testConfig(t, upstream.URL, resolve.ModeAuto)
	cfg.MaxBodyBytes = 16
	handler := newTestHandlerWithConfig(t, cfg)

	body := `{"messages":[{"role":"user","content":"` + strings.Repeat("x", 64) + `"}]}`
	rec := doRequest(t, handler, body, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}

	requests := capture.snapshot()
	if len(requests) != 1 {
		t.Fatalf("upstream calls = %d", len(requests))
	}
	if got := string(requests[0].body); got != body {
		t.Fatalf("body changed:\n got: %s\nwant: %s", got, body)
	}
	if got := requests[0].header.Get("X-Opencode-Session"); got != string(session.FallbackID) {
		t.Fatalf("session = %q, want %q", got, session.FallbackID)
	}
}

func TestProxyDoesNotHashEncodedBody(t *testing.T) {
	upstream, capture := newCapturingUpstream(t)
	handler := newTestHandler(t, upstream.URL, resolve.ModeAuto)

	body := "\x1f\x8bencoded-not-json"
	rec := doRequest(t, handler, body, map[string]string{
		"Content-Encoding": "gzip",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}

	requests := capture.snapshot()
	if len(requests) != 1 {
		t.Fatalf("upstream calls = %d", len(requests))
	}
	if got := string(requests[0].body); got != body {
		t.Fatalf("body changed:\n got: %q\nwant: %q", got, body)
	}
	if got := requests[0].header.Get("X-Opencode-Session"); got != string(session.FallbackID) {
		t.Fatalf("session = %q, want %q", got, session.FallbackID)
	}
}

func TestProxySetsXForwardedFor(t *testing.T) {
	upstream, capture := newCapturingUpstream(t)
	handler := newTestHandler(t, upstream.URL, resolve.ModeAuto)

	doRequest(t, handler, `{"messages":[{"role":"user","content":"hello"}]}`, nil)

	requests := capture.snapshot()
	if len(requests) != 1 {
		t.Fatalf("upstream calls = %d", len(requests))
	}
	if got := requests[0].header.Get("X-Forwarded-For"); got == "" {
		t.Fatal("X-Forwarded-For is empty")
	}
}

func TestProxyPreservesAuthHeadersAndBodyAcrossFormats(t *testing.T) {
	cases := []struct {
		name string
		path string
		body string
	}{
		{
			name: "openai-chat-completions",
			path: "/v1/chat/completions",
			body: `{"model":"gpt-4o","messages":[{"role":"system","content":"sys"},{"role":"user","content":"hello"}]}`,
		},
		{
			name: "openai-responses",
			path: "/v1/responses",
			body: `{"model":"gpt-5","instructions":"sys","input":"hello"}`,
		},
		{
			name: "anthropic-messages",
			path: "/v1/messages",
			body: `{"model":"claude-sonnet-4-5","max_tokens":1024,"system":"sys","messages":[{"role":"user","content":"hello"}]}`,
		},
		{
			name: "gemini",
			path: "/v1beta/models/gemini-4-argon:generateContent",
			body: `{"systemInstruction":{"parts":[{"text":"sys"}]},"contents":[{"role":"user","parts":[{"text":"hello"}]}]}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			upstream, capture := newCapturingUpstream(t)
			handler := newTestHandler(t, upstream.URL, resolve.ModeAuto)

			rec := doRequestToPath(t, handler, tc.path, tc.body, map[string]string{
				"Authorization": "Bearer test",
				"x-api-key":     "test-key",
			})
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
			}

			requests := capture.snapshot()
			if len(requests) != 1 {
				t.Fatalf("upstream calls = %d", len(requests))
			}
			req := requests[0]
			if got := req.header.Get("X-Opencode-Session"); !sessionIDPattern.MatchString(got) {
				t.Fatalf("session = %q", got)
			}
			if got := string(req.body); got != tc.body {
				t.Fatalf("body changed:\n got: %s\nwant: %s", got, tc.body)
			}
			if got := req.header.Get("Authorization"); got != "Bearer test" {
				t.Fatalf("Authorization = %q", got)
			}
			if got := req.header.Get("x-api-key"); got != "test-key" {
				t.Fatalf("x-api-key = %q", got)
			}
		})
	}
}

func TestProxyUnknownBodyUsesFixedFallback(t *testing.T) {
	upstream, capture := newCapturingUpstream(t)
	handler := newTestHandler(t, upstream.URL, resolve.ModeAuto)

	body := `{"foo":"bar"}`
	doRequest(t, handler, body, map[string]string{"User-Agent": "curl/8.18.0"})

	requests := capture.snapshot()
	if len(requests) != 1 {
		t.Fatalf("upstream calls = %d", len(requests))
	}
	req := requests[0]
	if got := req.header.Get("X-Opencode-Session"); got != string(session.FallbackID) {
		t.Fatalf("session = %q, want %q", got, session.FallbackID)
	}
	if got := req.header.Get("User-Agent"); got != "curl/8.18.0" {
		t.Fatalf("User-Agent = %q, want curl/8.18.0", got)
	}
	if got := req.header.Get("X-Opencode-Client"); got != "" {
		t.Fatalf("X-Opencode-Client = %q, want empty for fallback", got)
	}
	if got := string(req.body); got != body {
		t.Fatalf("body changed: %s", got)
	}
}

func TestProxyFixedFallbackIsStable(t *testing.T) {
	upstream, capture := newCapturingUpstream(t)
	handler := newTestHandler(t, upstream.URL, resolve.ModeAuto)

	doRequest(t, handler, `{"first":"unknown"}`, nil)
	doRequest(t, handler, `{"second":"unknown"}`, nil)

	requests := capture.snapshot()
	if len(requests) != 2 {
		t.Fatalf("upstream calls = %d", len(requests))
	}
	first := requests[0].header.Get("X-Opencode-Session")
	second := requests[1].header.Get("X-Opencode-Session")
	if first != string(session.FallbackID) || second != string(session.FallbackID) {
		t.Fatalf("sessions = %q, %q, want %q", first, second, session.FallbackID)
	}
}

func TestProxyServerSideResponsesUsesFixedFallback(t *testing.T) {
	upstream, capture := newCapturingUpstream(t)
	handler := newTestHandler(t, upstream.URL, resolve.ModeAuto)

	doRequestToPath(t, handler, "/openai/v1/responses",
		`{"model":"gpt-6","input":"hi","previous_response_id":"resp_x"}`, nil)

	requests := capture.snapshot()
	if len(requests) != 1 {
		t.Fatalf("upstream calls = %d", len(requests))
	}
	if got := requests[0].header.Get("X-Opencode-Session"); got != string(session.FallbackID) {
		t.Fatalf("session = %q, want %q", got, session.FallbackID)
	}
}

func TestProxyEmptySessionHeaderIsTreatedAsMissing(t *testing.T) {
	upstream, capture := newCapturingUpstream(t)
	handler := newTestHandler(t, upstream.URL, resolve.ModeAuto)

	doRequest(t, handler, `{"messages":[{"role":"user","content":"hello"}]}`, map[string]string{
		"x-opencode-session": "",
	})

	requests := capture.snapshot()
	if len(requests) != 1 {
		t.Fatalf("upstream calls = %d", len(requests))
	}
	got := requests[0].header.Get("X-Opencode-Session")
	if got == "" {
		t.Fatal("session header is empty")
	}
	if got == string(session.FallbackID) {
		t.Fatalf("session = %q, want a derived session", got)
	}
}

func TestProxyCanonicalSessionFilledFromAliases(t *testing.T) {
	cases := []string{
		"x-opencode-session-id",
		"X-Session-Id",
		"X-Session-Affinity",
	}
	for _, alias := range cases {
		t.Run(alias, func(t *testing.T) {
			upstream, capture := newCapturingUpstream(t)
			handler := newTestHandler(t, upstream.URL, resolve.ModeAuto)
			clientSession := "native-session-id"

			doRequest(t, handler, `{"messages":[{"role":"user","content":"hello"}]}`, map[string]string{
				alias:        clientSession,
				"User-Agent": "curl/8.18.0",
			})

			requests := capture.snapshot()
			if len(requests) != 1 {
				t.Fatalf("upstream calls = %d", len(requests))
			}
			req := requests[0]
			if got := req.header.Get("X-Opencode-Session"); got != clientSession {
				t.Fatalf("X-Opencode-Session = %q, want %q", got, clientSession)
			}
			if got := req.header.Get(alias); got != clientSession {
				t.Fatalf("%s = %q, want %q", alias, got, clientSession)
			}
			for _, other := range []string{"x-opencode-session-id", "X-Session-Id", "X-Session-Affinity"} {
				if strings.EqualFold(other, alias) {
					continue
				}
				if got := req.header.Get(other); got != "" {
					t.Fatalf("%s = %q, want untouched/empty", other, got)
				}
			}
			if got := req.header.Get("User-Agent"); got != "curl/8.18.0" {
				t.Fatalf("User-Agent = %q, want unchanged client UA", got)
			}
		})
	}
}

func TestProxyConfiguredPrimaryHeader(t *testing.T) {
	t.Run("client session", func(t *testing.T) {
		upstream, capture := newCapturingUpstream(t)
		cfg := testConfig(t, upstream.URL, resolve.ModeAuto)
		cfg.SessionHeader = "x-custom-session"
		handler := newTestHandlerWithConfig(t, cfg)

		doRequest(t, handler, `{"messages":[{"role":"user","content":"hello"}]}`, map[string]string{
			"x-custom-session": "client-value",
		})

		requests := capture.snapshot()
		if len(requests) != 1 {
			t.Fatalf("upstream calls = %d", len(requests))
		}
		req := requests[0]
		if got := req.header.Get("X-Opencode-Session"); got != "client-value" {
			t.Fatalf("X-Opencode-Session = %q", got)
		}
		if got := req.header.Get("x-custom-session"); got != "client-value" {
			t.Fatalf("x-custom-session = %q", got)
		}
	})

	t.Run("derived session", func(t *testing.T) {
		upstream, capture := newCapturingUpstream(t)
		cfg := testConfig(t, upstream.URL, resolve.ModeAuto)
		cfg.SessionHeader = "x-custom-session"
		handler := newTestHandlerWithConfig(t, cfg)

		doRequest(t, handler, `{"messages":[{"role":"user","content":"hello"}]}`, nil)

		requests := capture.snapshot()
		if len(requests) != 1 {
			t.Fatalf("upstream calls = %d", len(requests))
		}
		req := requests[0]
		id := req.header.Get("X-Opencode-Session")
		if !sessionIDPattern.MatchString(id) {
			t.Fatalf("X-Opencode-Session = %q", id)
		}
		if got := req.header.Get("x-custom-session"); got != id {
			t.Fatalf("x-custom-session = %q, want %q", got, id)
		}
	})
}

func TestProxyHeaderInjectionDeduplicates(t *testing.T) {
	upstream, capture := newCapturingUpstream(t)
	cfg := testConfig(t, upstream.URL, resolve.ModeAuto)
	cfg.SessionHeader = "X-Opencode-Session"
	handler := newTestHandlerWithConfig(t, cfg)

	doRequest(t, handler, `{"messages":[{"role":"user","content":"hello"}]}`, nil)

	requests := capture.snapshot()
	if len(requests) != 1 {
		t.Fatalf("upstream calls = %d", len(requests))
	}
	values := requests[0].header.Values("X-Opencode-Session")
	if len(values) != 1 {
		t.Fatalf("X-Opencode-Session values = %v, want exactly one", values)
	}
}

func TestProxyGeminiSessionStableAcrossTurns(t *testing.T) {
	upstream, capture := newCapturingUpstream(t)
	handler := newTestHandler(t, upstream.URL, resolve.ModeAuto)

	firstBody := `{"systemInstruction":{"parts":[{"text":"sys"}]},"contents":[{"role":"user","parts":[{"text":"hello"}]}]}`
	secondBody := `{"systemInstruction":{"parts":[{"text":"sys"}]},"contents":[{"role":"user","parts":[{"text":"hello"}]},{"role":"model","parts":[{"text":"hi"}]},{"role":"user","parts":[{"text":"again"}]}]}`

	doRequestToPath(t, handler, "/google/v1beta/models/gemini-4-argon:generateContent", firstBody, nil)
	doRequestToPath(t, handler, "/google/v1beta/models/gemini-4-argon:generateContent", secondBody, nil)

	requests := capture.snapshot()
	if len(requests) != 2 {
		t.Fatalf("upstream calls = %d", len(requests))
	}
	first := requests[0].header.Get("X-Opencode-Session")
	second := requests[1].header.Get("X-Opencode-Session")
	if first == "" || first != second {
		t.Fatalf("Gemini session ids differ: %q != %q", first, second)
	}
	if first == string(session.FallbackID) {
		t.Fatalf("Gemini session = %q, want a derived session", first)
	}
}

func TestProxyGoldenIDs(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "chat",
			body: `{"model":"gpt-4o","messages":[{"role":"system","content":"You are a coding agent."},{"role":"user","content":"Fix the failing test."}]}`,
			want: "ses_452e7da8bfca1JwFxu9eME0XF1",
		},
		{
			name: "chat turn 2",
			body: `{"model":"gpt-4o","messages":[{"role":"system","content":"You are a coding agent."},{"role":"user","content":"Fix the failing test."},{"role":"assistant","content":"Working."},{"role":"user","content":"Continue."}]}`,
			want: "ses_452e7da8bfca1JwFxu9eME0XF1",
		},
		{
			name: "anthropic",
			body: `{"model":"claude-sonnet-4-5","max_tokens":1024,"system":"You are a coding agent.","messages":[{"role":"user","content":"Fix the failing test."}]}`,
			want: "ses_d58082dd8b0a5uGQpL9trnQP1k",
		},
		{
			name: "responses string",
			body: `{"model":"gpt-5","instructions":"You are a coding agent.","input":"Fix the failing test."}`,
			want: "ses_4eb7c1b0b69f31DlyjmKTFTqOH",
		},
		{
			name: "responses array",
			body: `{"model":"gpt-5","instructions":"You are a coding agent.","input":[{"role":"user","content":"Fix the failing test."}]}`,
			want: "ses_4eb7c1b0b69f31DlyjmKTFTqOH",
		},
		{
			name: "gemini",
			body: `{"model":"gemini-4-argon","systemInstruction":{"parts":[{"text":"You are a coding agent."}]},"contents":[{"role":"user","parts":[{"text":"Fix the failing test."}]}]}`,
			want: "ses_fc2df7c221e65tmm2QjnoFEsiZ",
		},
		{
			name: "gemini turn 2",
			body: `{"model":"gemini-4-argon","systemInstruction":{"parts":[{"text":"You are a coding agent."}]},"contents":[{"role":"user","parts":[{"text":"Fix the failing test."}]},{"role":"model","parts":[{"text":"Working."}]},{"role":"user","parts":[{"text":"Continue."}]}]}`,
			want: "ses_fc2df7c221e65tmm2QjnoFEsiZ",
		},
		{
			name: "html and number",
			body: `{"messages":[{"role":"user","content":"<b>& 1e2"}]}`,
			want: "ses_498dc3d2abd62qhcVvuIrwtqpb",
		},
		{
			name: "fallback",
			body: `{"foo":"bar"}`,
			want: string(session.FallbackID),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			upstream, capture := newCapturingUpstream(t)
			handler := newTestHandler(t, upstream.URL, resolve.ModeAuto)

			rec := doRequest(t, handler, tc.body, nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d", rec.Code)
			}
			requests := capture.snapshot()
			if len(requests) != 1 {
				t.Fatalf("upstream calls = %d", len(requests))
			}
			if got := requests[0].header.Get("X-Opencode-Session"); got != tc.want {
				t.Fatalf("session = %q, want %q", got, tc.want)
			}
			if got := string(requests[0].body); got != tc.body {
				t.Fatalf("body changed:\n got: %s\nwant: %s", got, tc.body)
			}
		})
	}
}

func TestProxyStreamsServerSentEvents(t *testing.T) {
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseUpstream := func() {
		releaseOnce.Do(func() { close(release) })
	}
	defer releaseUpstream()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: first\n\n")
		flusher.Flush()

		select {
		case <-release:
		case <-r.Context().Done():
			return
		}

		_, _ = io.WriteString(w, "data: second\n\n")
		flusher.Flush()
	}))
	t.Cleanup(upstream.Close)

	handler := newTestHandler(t, upstream.URL, resolve.ModeAuto)
	proxyServer := httptest.NewServer(handler)
	t.Cleanup(proxyServer.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, proxyServer.URL+"/v1/chat/completions", strings.NewReader(`{"messages":[{"role":"user","content":"hello"}]}`))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "test-agent/1.0")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	defer resp.Body.Close()

	reader := bufio.NewReader(resp.Body)
	line, err := reader.ReadString('\n')
	if err != nil {
		t.Fatalf("read first chunk: %v", err)
	}
	if line != "data: first\n" {
		t.Fatalf("first chunk = %q", line)
	}

	releaseUpstream()

	rest, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read rest: %v", err)
	}
	if !strings.Contains(string(rest), "data: second") {
		t.Fatalf("second chunk missing: %q", rest)
	}
}

func TestProxyClientSessionDoesNotConsumeBody(t *testing.T) {
	const body = `{"messages":[{"role":"user","content":"do not read me"}]}`
	original := &trackingBody{reader: strings.NewReader(body)}
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	req.Body = original
	req.ContentLength = int64(len(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Session-Id", "client-session")

	cfg := testConfig(t, "http://upstream.example", resolve.ModeAuto)
	handler := New(cfg, Options{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader("ok")),
				Request:    r,
			}, nil
		}),
	})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if original.reads != 0 {
		t.Fatalf("client-session body was read %d times", original.reads)
	}
}

func TestProxyPassthroughDoesNotConsumeBody(t *testing.T) {
	const body = `{"input":["do not read me"]}`
	original := &trackingBody{reader: strings.NewReader(body)}
	req := httptest.NewRequest(http.MethodPost, "/openai/v1/embeddings", nil)
	req.Body = original
	req.ContentLength = int64(len(body))
	req.Header.Set("Content-Type", "application/json")

	cfg := testConfig(t, "http://upstream.example", resolve.ModeAuto)
	handler := New(cfg, Options{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader("ok")),
				Request:    r,
			}, nil
		}),
	})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if original.reads != 0 {
		t.Fatalf("passthrough body was read %d times", original.reads)
	}
}
