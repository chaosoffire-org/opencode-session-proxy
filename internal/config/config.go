// Package config defines proxy configuration values, environment overrides,
// and validation.
//
// The CLI binds flags directly to Values. Precedence is defaults < environment
// < flags: ApplyEnv only fills fields whose flag was not changed. Invalid
// values are startup errors: falling back to a default would hide a typo that
// only shows up in production.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/chaosoffire-org/opencode-session-proxy/internal/resolve"
)

const (
	// DefaultListenAddr is the listen address used when LISTEN_ADDR is unset.
	DefaultListenAddr = ":8080"
	// DefaultSessionHeader is the primary session header.
	DefaultSessionHeader = "x-opencode-session"
	// DefaultOpenCodeUserAgent replaces an unsupported or empty User-Agent
	// when the proxy derives a session.
	DefaultOpenCodeUserAgent = "opencode/1.19.6"
	// DefaultOpenCodeClient is sent as x-opencode-client when non-empty.
	DefaultOpenCodeClient = "cli"
	// DefaultMaxBodyBytes is the maximum body buffered for derivation.
	DefaultMaxBodyBytes = int64(32 << 20)
	// DefaultUpstreamResponseHeaderTimeout bounds upstream response headers.
	DefaultUpstreamResponseHeaderTimeout = 10 * time.Minute
	// DefaultShutdownTimeout bounds graceful shutdown.
	DefaultShutdownTimeout = 10 * time.Second

	maxBodyBytesLimit = int64(1 << 30)
)

var defaultSupportedUserAgentPrefixes = []string{
	"opencode/",
	"openclaw/",
	"claude-cli/",
	"claude-code/",
	"codex/",
	"codex_cli_rs/",
	"hermes/",
	"hermes-agent/",
	"pi/",
	"pi-coding-agent/",
	"zcode/",
	"jcode/",
	"kilo/",
	"kilocode/",
	"mimo/",
}

// DefaultSupportedUserAgentPrefixes returns a copy of the built-in allowlist.
func DefaultSupportedUserAgentPrefixes() []string {
	return append([]string(nil), defaultSupportedUserAgentPrefixes...)
}

// Values holds raw configuration before validation. Flags bind to these
// fields directly; ApplyEnv then fills the fields whose flag was not changed.
type Values struct {
	ListenAddr                    string
	Upstream                      string
	SessionHeader                 string
	SessionSource                 string
	OpenCodeUserAgent             string
	OpenCodeClient                string
	SupportedUserAgents           string
	MaxBodyBytes                  int64
	UpstreamResponseHeaderTimeout time.Duration
	ShutdownTimeout               time.Duration
}

// Config is the validated runtime configuration.
type Config struct {
	ListenAddr                    string
	Upstream                      *url.URL
	SessionHeader                 string
	SessionMode                   resolve.Mode
	OpenCodeUserAgent             string
	OpenCodeClient                string
	SupportedUserAgentPrefixes    []string
	MaxBodyBytes                  int64
	UpstreamResponseHeaderTimeout time.Duration
	ShutdownTimeout               time.Duration
}

// BaseDefaults returns the built-in default values.
func BaseDefaults() Values {
	return Values{
		ListenAddr:                    DefaultListenAddr,
		SessionHeader:                 DefaultSessionHeader,
		SessionSource:                 resolve.ModeAuto.String(),
		OpenCodeUserAgent:             DefaultOpenCodeUserAgent,
		OpenCodeClient:                DefaultOpenCodeClient,
		SupportedUserAgents:           strings.Join(defaultSupportedUserAgentPrefixes, ","),
		MaxBodyBytes:                  DefaultMaxBodyBytes,
		UpstreamResponseHeaderTimeout: DefaultUpstreamResponseHeaderTimeout,
		ShutdownTimeout:               DefaultShutdownTimeout,
	}
}

// ApplyEnv applies environment values only where the corresponding flag was
// not changed. Explicitly empty values keep their documented meaning:
// upstream, session-header, opencode-client, and supported-user-agents
// preserve the empty value; the rest keep the built-in default.
func ApplyEnv(values *Values, changedFlags map[string]bool, lookupEnv func(string) (string, bool)) error {
	if values == nil {
		return errors.New("config values must not be nil")
	}
	if lookupEnv == nil {
		lookupEnv = func(string) (string, bool) { return "", false }
	}

	applyString := func(flagName, envName string, target *string, emptyUsesDefault bool) {
		if changedFlags[flagName] {
			return
		}
		value, ok := lookupEnv(envName)
		if !ok {
			return
		}
		value = strings.TrimSpace(value)
		if value == "" && emptyUsesDefault {
			return
		}
		*target = value
	}

	applyString("listen", "LISTEN_ADDR", &values.ListenAddr, true)
	applyString("upstream", "UPSTREAM", &values.Upstream, false)
	applyString("session-header", "SESSION_HEADER", &values.SessionHeader, false)
	applyString("session-source", "SESSION_SOURCE", &values.SessionSource, true)
	applyString("opencode-user-agent", "OPENCODE_USER_AGENT", &values.OpenCodeUserAgent, true)
	applyString("opencode-client", "OPENCODE_CLIENT", &values.OpenCodeClient, false)
	applyString("supported-user-agents", "SUPPORTED_USER_AGENT_PREFIXES", &values.SupportedUserAgents, false)

	if !changedFlags["max-body-bytes"] {
		if value, ok := lookupEnv("MAX_BODY_BYTES"); ok && strings.TrimSpace(value) != "" {
			parsed, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
			if err != nil {
				return fmt.Errorf("max body bytes must be an integer (MAX_BODY_BYTES): %w", err)
			}
			values.MaxBodyBytes = parsed
		}
	}
	if !changedFlags["upstream-response-header-timeout"] {
		if value, ok := lookupEnv("UPSTREAM_RESPONSE_HEADER_TIMEOUT"); ok && strings.TrimSpace(value) != "" {
			parsed, err := time.ParseDuration(strings.TrimSpace(value))
			if err != nil {
				return fmt.Errorf("upstream response header timeout must be a duration (UPSTREAM_RESPONSE_HEADER_TIMEOUT): %w", err)
			}
			values.UpstreamResponseHeaderTimeout = parsed
		}
	}
	if !changedFlags["shutdown-timeout"] {
		if value, ok := lookupEnv("SHUTDOWN_TIMEOUT"); ok && strings.TrimSpace(value) != "" {
			parsed, err := time.ParseDuration(strings.TrimSpace(value))
			if err != nil {
				return fmt.Errorf("shutdown timeout must be a duration (SHUTDOWN_TIMEOUT): %w", err)
			}
			values.ShutdownTimeout = parsed
		}
	}
	return nil
}

// Validate checks the raw values and returns the runtime configuration.
func (values Values) Validate() (Config, error) {
	listenAddr := strings.TrimSpace(values.ListenAddr)
	if err := validateListenAddr(listenAddr); err != nil {
		return Config{}, err
	}

	upstream, err := parseUpstream(values.Upstream)
	if err != nil {
		return Config{}, err
	}

	sessionHeader := strings.TrimSpace(values.SessionHeader)
	if sessionHeader == "" {
		return Config{}, errors.New("session header must not be empty (SESSION_HEADER)")
	}
	if !validHeaderName(sessionHeader) {
		return Config{}, fmt.Errorf("session header must be a valid HTTP token (SESSION_HEADER), got %q", sessionHeader)
	}
	if isDeniedHeader(sessionHeader) {
		return Config{}, fmt.Errorf("session header must not be a restricted header (SESSION_HEADER): %s", strings.ToLower(sessionHeader))
	}

	mode, err := resolve.ParseMode(values.SessionSource)
	if err != nil {
		return Config{}, fmt.Errorf("%w (SESSION_SOURCE)", err)
	}

	openCodeUA := strings.TrimSpace(values.OpenCodeUserAgent)
	if openCodeUA == "" {
		return Config{}, errors.New("opencode user agent must not be empty (OPENCODE_USER_AGENT)")
	}
	if values.MaxBodyBytes <= 0 || values.MaxBodyBytes > maxBodyBytesLimit {
		return Config{}, errors.New("max body bytes must be greater than zero and at most 1 GiB (MAX_BODY_BYTES)")
	}
	if values.UpstreamResponseHeaderTimeout <= 0 {
		return Config{}, errors.New("upstream response header timeout must be greater than zero (UPSTREAM_RESPONSE_HEADER_TIMEOUT)")
	}
	if values.ShutdownTimeout <= 0 {
		return Config{}, errors.New("shutdown timeout must be greater than zero (SHUTDOWN_TIMEOUT)")
	}

	return Config{
		ListenAddr:                    listenAddr,
		Upstream:                      upstream,
		SessionHeader:                 sessionHeader,
		SessionMode:                   mode,
		OpenCodeUserAgent:             openCodeUA,
		OpenCodeClient:                strings.TrimSpace(values.OpenCodeClient),
		SupportedUserAgentPrefixes:    splitCSV(values.SupportedUserAgents),
		MaxBodyBytes:                  values.MaxBodyBytes,
		UpstreamResponseHeaderTimeout: values.UpstreamResponseHeaderTimeout,
		ShutdownTimeout:               values.ShutdownTimeout,
	}, nil
}

func validateListenAddr(addr string) error {
	if addr == "" {
		return errors.New("listen address must not be empty (LISTEN_ADDR or --listen)")
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("listen address must be host:port (LISTEN_ADDR or --listen), got %q", addr)
	}
	if !IsNumericPort(port) {
		return fmt.Errorf("listen address must have a numeric port (LISTEN_ADDR or --listen), got %q", addr)
	}
	return nil
}

// IsNumericPort reports whether port is a decimal TCP port in 0..65535.
func IsNumericPort(port string) bool {
	if port == "" {
		return false
	}
	for _, r := range port {
		if r < '0' || r > '9' {
			return false
		}
	}
	n, err := strconv.Atoi(port)
	if err != nil || n > 65535 {
		return false
	}
	return true
}

func parseUpstream(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("upstream is required (set UPSTREAM or --upstream)")
	}
	target, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("upstream must be a valid URL (UPSTREAM): %w", err)
	}
	if target.Scheme != "http" && target.Scheme != "https" {
		return nil, fmt.Errorf("upstream scheme must be http or https (UPSTREAM), got %q", target.Scheme)
	}
	if target.Host == "" {
		return nil, errors.New("upstream host is required (UPSTREAM)")
	}
	if target.User != nil {
		return nil, errors.New("upstream must not contain userinfo (UPSTREAM)")
	}
	if target.RawQuery != "" || target.ForceQuery {
		return nil, errors.New("upstream must not contain a query (UPSTREAM)")
	}
	if target.Fragment != "" || target.RawFragment != "" || strings.Contains(raw, "#") {
		return nil, errors.New("upstream must not contain a fragment (UPSTREAM)")
	}
	target.Path = strings.TrimRight(target.Path, "/")
	return target, nil
}

func splitCSV(value string) []string {
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.ToLower(strings.TrimSpace(part))
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func validHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		if r > 127 {
			return false
		}
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case strings.ContainsRune("!#$%&'*+-.^_`|~", r):
		default:
			return false
		}
	}
	return true
}

var deniedSessionHeaders = map[string]struct{}{
	"authorization":       {},
	"proxy-authorization": {},
	"cookie":              {},
	"set-cookie":          {},
	"host":                {},
	"content-length":      {},
	"transfer-encoding":   {},
	"connection":          {},
	"upgrade":             {},
	"te":                  {},
	"trailer":             {},
	"keep-alive":          {},
	"proxy-connection":    {},
	"x-forwarded-for":     {},
	"x-forwarded-host":    {},
	"x-forwarded-proto":   {},
	"x-real-ip":           {},
	"user-agent":          {},
	"x-api-key":           {},
}

func isDeniedHeader(name string) bool {
	_, denied := deniedSessionHeaders[strings.ToLower(name)]
	return denied
}
