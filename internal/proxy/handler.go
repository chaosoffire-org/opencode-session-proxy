// Package proxy serves the HTTP reverse proxy. It owns header policy, body
// buffering, routing, User-Agent policy, health endpoints, and request
// logging; it delegates all session policy to resolve and all formatting to
// session.
package proxy

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"strings"
	"sync/atomic"
	"time"

	"github.com/chaosoffire-org/opencode-session-proxy/internal/config"
	"github.com/chaosoffire-org/opencode-session-proxy/internal/resolve"
	"github.com/chaosoffire-org/opencode-session-proxy/internal/session"
)

const (
	canonicalSessionHeader = "x-opencode-session"
	sourcePassthrough      = resolve.Source("passthrough")

	// statusClientClosedRequest is the conventional non-standard status used
	// in logs when the client disconnects before a response is written.
	statusClientClosedRequest = 499
)

// Options tunes a Handler. Every field is optional.
type Options struct {
	// Logger receives structured request and startup logs. nil uses
	// slog.Default.
	Logger *slog.Logger
	// Transport is the upstream transport. nil uses newUpstreamTransport.
	Transport http.RoundTripper
	// Draining is set while the server is shutting down. It makes /-/ready
	// return 503. nil means never draining.
	Draining *atomic.Bool
}

// Handler is the proxy HTTP handler.
type Handler struct {
	cfg       config.Config
	logger    *slog.Logger
	proxy     *httputil.ReverseProxy
	transport http.RoundTripper
	draining  *atomic.Bool
}

var _ http.Handler = (*Handler)(nil)

// New builds the proxy handler for a validated configuration.
func New(cfg config.Config, opts Options) *Handler {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	transport := opts.Transport
	if transport == nil {
		transport = newUpstreamTransport(cfg.UpstreamResponseHeaderTimeout)
	}

	h := &Handler{
		cfg:       cfg,
		logger:    logger,
		transport: transport,
		draining:  opts.Draining,
	}

	target := *cfg.Upstream
	h.proxy = &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(&target)
			// ReverseProxy strips unparsable query parameters before Rewrite.
			// The validated upstream base has no query, so restore the client's
			// raw query exactly instead of merging.
			pr.Out.URL.RawQuery = pr.In.URL.RawQuery
			pr.Out.URL.ForceQuery = pr.In.URL.ForceQuery
			pr.Out.Host = target.Host
			pr.SetXForwarded()
			if id, ok := sessionIDFromContext(pr.In.Context()); ok {
				injectSessionHeaders(pr.Out.Header, cfg.SessionHeader, id)
			}
		},
		Transport:     transport,
		FlushInterval: -1,
		ErrorLog:      slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
		ErrorHandler:  h.handleUpstreamError,
	}
	return h
}

// CloseIdleConnections closes idle upstream connections when the transport
// supports it.
func (h *Handler) CloseIdleConnections() {
	if closer, ok := h.transport.(interface{ CloseIdleConnections() }); ok {
		closer.CloseIdleConnections()
	}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if isHealthPath(r.URL.Path) {
		h.serveHealth(w, r)
		return
	}

	start := time.Now()
	ctx := context.WithValue(r.Context(), requestIDKey{}, newRequestID())
	ctx = context.WithValue(ctx, requestPathKey{}, r.URL.Path)
	r = r.WithContext(ctx)
	sw := &statusWriter{ResponseWriter: w}

	if isPassthroughPath(r.URL.Path) {
		// An absent User-Agent would otherwise become Go's default
		// fingerprint; an explicit empty value suppresses it.
		if _, ok := r.Header["User-Agent"]; !ok {
			r.Header["User-Agent"] = []string{""}
		}
		h.proxy.ServeHTTP(sw, r)
		h.logRequest(r, sw, time.Since(start), sourcePassthrough, "")
		return
	}

	clientID, _ := clientSessionID(r.Header, h.cfg.SessionHeader)
	decision := resolve.Decide(h.cfg.SessionMode, clientID, func() ([]byte, bool) {
		return bufferRequestBody(r, h.cfg.MaxBodyBytes)
	})

	switch {
	case decision.Source == resolve.SourceClient:
		// Never rewrite a client header. Only make sure the canonical header
		// carries the client's value, since the gateway ignores the aliases.
		if strings.TrimSpace(r.Header.Get(canonicalSessionHeader)) == "" {
			r.Header.Set(canonicalSessionHeader, string(decision.ID))
		}
	case decision.Inject:
		r = r.WithContext(withSessionID(r.Context(), decision.ID))
	}

	if decision.NormalizeUserAgent && !h.isSupportedUserAgent(r.Header.Get("User-Agent")) {
		r.Header.Set("User-Agent", h.cfg.OpenCodeUserAgent)
		if h.cfg.OpenCodeClient != "" {
			r.Header.Set("x-opencode-client", h.cfg.OpenCodeClient)
		}
	}

	h.proxy.ServeHTTP(sw, r)
	h.logRequest(r, sw, time.Since(start), decision.Source, decision.ID)
}

func (h *Handler) isSupportedUserAgent(userAgent string) bool {
	userAgent = strings.ToLower(strings.TrimSpace(userAgent))
	if userAgent == "" {
		return false
	}
	for _, prefix := range h.cfg.SupportedUserAgentPrefixes {
		if strings.HasPrefix(userAgent, prefix) {
			return true
		}
	}
	return false
}

func (h *Handler) logRequest(r *http.Request, sw *statusWriter, duration time.Duration, source resolve.Source, id session.ID) {
	attrs := []any{
		"request_id", requestIDFromContext(r.Context()),
		"method", r.Method,
		"path", sanitizeLogValue(r.URL.Path),
		"status", sw.Status(),
		"bytes", sw.Bytes(),
		"duration_ms", duration.Milliseconds(),
		"session_source", string(source),
	}
	switch source {
	case resolve.SourceDerived, resolve.SourceFallback:
		attrs = append(attrs, "session_id", string(id))
	case resolve.SourceClient:
		attrs = append(attrs, "session_id_hash", clientSessionHash(id))
	}
	h.logger.Info("request", attrs...)
}

func (h *Handler) handleUpstreamError(w http.ResponseWriter, r *http.Request, err error) {
	requestID := requestIDFromContext(r.Context())
	path := requestPathFromContext(r.Context())
	if path == "" {
		path = r.URL.Path
	}
	errorType := "upstream"
	switch {
	case errors.Is(err, context.Canceled):
		errorType = "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		errorType = "timeout"
	default:
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			errorType = "timeout"
		}
	}

	if errorType == "canceled" {
		if sw, ok := w.(*statusWriter); ok {
			sw.markStatus(statusClientClosedRequest)
		}
		h.logger.Debug("upstream request canceled",
			"request_id", requestID,
			"method", r.Method,
			"path", sanitizeLogValue(path),
			"error_type", errorType,
			"err", sanitizeLogValue(err.Error()),
		)
		return
	}

	h.logger.Error("upstream request failed",
		"request_id", requestID,
		"method", r.Method,
		"path", sanitizeLogValue(path),
		"error_type", errorType,
	)
	h.logger.Debug("upstream request failed", "request_id", requestID, "err", sanitizeLogValue(err.Error()))

	status := http.StatusBadGateway
	if errorType == "timeout" {
		status = http.StatusGatewayTimeout
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, `{"error":{"type":"proxy_error","message":"upstream request failed"}}`)
}

func (h *Handler) serveHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusMethodNotAllowed)
		_, _ = io.WriteString(w, "method not allowed\n")
		return
	}

	status := http.StatusOK
	body := "ok\n"
	if r.URL.Path == "/-/ready" && h.isDraining() {
		status = http.StatusServiceUnavailable
		body = "not ready\n"
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, body)
	}
}

func (h *Handler) isDraining() bool {
	return h.draining != nil && h.draining.Load()
}

// clientSessionID returns the first non-empty session value among the
// configured primary header and the known aliases. Header lookup is
// case-insensitive. Any value is accepted; OpenCode does not validate shape.
func clientSessionID(header http.Header, primary string) (session.ID, bool) {
	for _, name := range sessionHeaderNames(primary) {
		if value := strings.TrimSpace(header.Get(name)); value != "" {
			return session.ID(value), true
		}
	}
	return "", false
}

// sessionHeaderNames returns the configured primary header and the known
// aliases in order, deduplicated case-insensitively.
func sessionHeaderNames(primary string) []string {
	names := []string{
		primary,
		canonicalSessionHeader,
		"x-opencode-session-id",
		"X-Session-Id",
		"X-Session-Affinity",
	}
	seen := make(map[string]struct{}, len(names))
	out := make([]string, 0, len(names))
	for _, name := range names {
		key := strings.ToLower(strings.TrimSpace(name))
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, name)
	}
	return out
}

// injectSessionHeaders sets the derived or fallback ID on every header the
// gateway reads, deduplicating names case-insensitively.
func injectSessionHeaders(header http.Header, primary string, id session.ID) {
	for _, name := range sessionHeaderNames(primary) {
		header.Set(name, string(id))
	}
}

// isPassthroughPath reports whether OpenCode does not need a session header
// for this route. HTTP paths are case-sensitive, and matching is
// segment-aware so an unrelated path that merely contains a name is not
// bypassed.
func isPassthroughPath(path string) bool {
	switch {
	case strings.HasSuffix(path, "/embedding"), strings.HasSuffix(path, "/embeddings"):
		return true
	case strings.Contains(path, ":embedContent"), strings.Contains(path, ":batchEmbedContents"):
		return true
	case hasPathSegment(path, "systemone"),
		hasPathSegment(path, "decision"),
		hasPathSegment(path, "decisions"):
		return true
	}
	return false
}

func hasPathSegment(path, segment string) bool {
	switch {
	case path == "/"+segment:
		return true
	case strings.HasPrefix(path, "/"+segment+"/"):
		return true
	case strings.Contains(path, "/"+segment+"/"):
		return true
	default:
		return strings.HasSuffix(path, "/"+segment)
	}
}

func isHealthPath(path string) bool {
	switch path {
	case "/-/healthz", "/-/ready", "/healthz":
		return true
	}
	return false
}

type (
	requestIDKey   struct{}
	requestPathKey struct{}
)

func requestIDFromContext(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

func requestPathFromContext(ctx context.Context) string {
	path, _ := ctx.Value(requestPathKey{}).(string)
	return path
}

var fallbackRequestID atomic.Uint64

// newRequestID returns 16 crypto-random bytes as 32 hex characters, falling
// back to a timestamp and counter if the system random source fails.
func newRequestID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err == nil {
		return hex.EncodeToString(b[:])
	}
	n := fallbackRequestID.Add(1)
	return fmt.Sprintf("%016x%016x", uint64(time.Now().UnixNano()), n)
}

func clientSessionHash(id session.ID) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:4])
}

func sanitizeLogValue(value string) string {
	const max = 512
	var b strings.Builder
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
		if b.Len() >= max {
			break
		}
	}
	return b.String()
}

type sessionIDKey struct{}

func withSessionID(ctx context.Context, id session.ID) context.Context {
	return context.WithValue(ctx, sessionIDKey{}, id)
}

func sessionIDFromContext(ctx context.Context) (session.ID, bool) {
	id, ok := ctx.Value(sessionIDKey{}).(session.ID)
	return id, ok
}
