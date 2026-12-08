// Package config loads and validates proxy configuration from environment
// variables and command-line flags.
//
// Environment variables are read first and flags override them. Invalid
// values are startup errors: falling back to a default would hide a typo that
// only shows up in production.
package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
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

// ErrHelp is returned by Load for -h and --help. The caller should print
// usage and exit successfully.
var ErrHelp = errors.New("help requested")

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

// Load parses flags over built-in defaults, then applies environment values
// only to flags that were not set. Precedence is defaults < environment <
// flags. lookupEnv reports presence separately so an explicitly empty value
// can mean something different from an unset one.
func Load(args []string, lookupEnv func(string) (string, bool)) (Config, error) {
	values := baseDefaults()
	fs := newFlagSet(&values)
	fs.SetOutput(io.Discard)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return Config{}, ErrHelp
		}
		return Config{}, fmt.Errorf("invalid flags: %w", err)
	}
	if fs.NArg() != 0 {
		return Config{}, fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}

	// Flags are parsed before typed environment values: -h must succeed even
	// with a broken environment, and a valid flag must win over an invalid
	// environment value it replaces.
	setFlags := make(map[string]struct{})
	fs.Visit(func(f *flag.Flag) { setFlags[f.Name] = struct{}{} })
	if err := applyEnv(&values, setFlags, lookupEnv); err != nil {
		return Config{}, err
	}
	return values.validate()
}

// WriteUsage writes human-readable usage, including flag defaults.
func WriteUsage(w io.Writer) {
	values := baseDefaults()
	fs := newFlagSet(&values)
	fs.SetOutput(w)
	fmt.Fprintln(w, "usage: opencode-session-proxy [flags]")
	fmt.Fprintln(w)
	fs.PrintDefaults()
}

type flagValues struct {
	listen          string
	upstream        string
	sessionHeader   string
	sessionSource   string
	openCodeUA      string
	openCodeClient  string
	supportedUAs    string
	maxBodyBytes    int64
	responseTimeout time.Duration
	shutdownTimeout time.Duration
}

func baseDefaults() flagValues {
	return flagValues{
		listen:          DefaultListenAddr,
		sessionHeader:   DefaultSessionHeader,
		sessionSource:   resolve.ModeAuto.String(),
		openCodeUA:      DefaultOpenCodeUserAgent,
		openCodeClient:  DefaultOpenCodeClient,
		supportedUAs:    strings.Join(defaultSupportedUserAgentPrefixes, ","),
		maxBodyBytes:    DefaultMaxBodyBytes,
		responseTimeout: DefaultUpstreamResponseHeaderTimeout,
		shutdownTimeout: DefaultShutdownTimeout,
	}
}

// applyEnv applies environment values only where the corresponding flag was
// not set. Explicitly empty values keep their documented meaning: upstream,
// session-header, opencode-client, and supported-user-agents preserve the
// empty value; the rest keep the built-in default.
func applyEnv(values *flagValues, setFlags map[string]struct{}, lookupEnv func(string) (string, bool)) error {
	applyString := func(flagName, envName string, target *string, emptyUsesDefault bool) {
		if _, set := setFlags[flagName]; set {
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

	applyString("listen", "LISTEN_ADDR", &values.listen, true)
	applyString("upstream", "UPSTREAM", &values.upstream, false)
	applyString("session-header", "SESSION_HEADER", &values.sessionHeader, false)
	applyString("session-source", "SESSION_SOURCE", &values.sessionSource, true)
	applyString("opencode-user-agent", "OPENCODE_USER_AGENT", &values.openCodeUA, true)
	applyString("opencode-client", "OPENCODE_CLIENT", &values.openCodeClient, false)
	applyString("supported-user-agents", "SUPPORTED_USER_AGENT_PREFIXES", &values.supportedUAs, false)

	if _, set := setFlags["max-body-bytes"]; !set {
		if value, ok := lookupEnv("MAX_BODY_BYTES"); ok && strings.TrimSpace(value) != "" {
			parsed, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
			if err != nil {
				return fmt.Errorf("max body bytes must be an integer (MAX_BODY_BYTES): %w", err)
			}
			values.maxBodyBytes = parsed
		}
	}
	if _, set := setFlags["upstream-response-header-timeout"]; !set {
		if value, ok := lookupEnv("UPSTREAM_RESPONSE_HEADER_TIMEOUT"); ok && strings.TrimSpace(value) != "" {
			parsed, err := time.ParseDuration(strings.TrimSpace(value))
			if err != nil {
				return fmt.Errorf("upstream response header timeout must be a duration (UPSTREAM_RESPONSE_HEADER_TIMEOUT): %w", err)
			}
			values.responseTimeout = parsed
		}
	}
	if _, set := setFlags["shutdown-timeout"]; !set {
		if value, ok := lookupEnv("SHUTDOWN_TIMEOUT"); ok && strings.TrimSpace(value) != "" {
			parsed, err := time.ParseDuration(strings.TrimSpace(value))
			if err != nil {
				return fmt.Errorf("shutdown timeout must be a duration (SHUTDOWN_TIMEOUT): %w", err)
			}
			values.shutdownTimeout = parsed
		}
	}
	return nil
}

func newFlagSet(values *flagValues) *flag.FlagSet {
	fs := flag.NewFlagSet("opencode-session-proxy", flag.ContinueOnError)
	fs.StringVar(&values.listen, "listen", values.listen, "listen address (env LISTEN_ADDR)")
	fs.StringVar(&values.upstream, "upstream", values.upstream, "upstream base URL (env UPSTREAM; required)")
	fs.StringVar(&values.sessionHeader, "session-header", values.sessionHeader, "primary session header (env SESSION_HEADER)")
	fs.StringVar(&values.sessionSource, "session-source", values.sessionSource, "session source: auto or client (env SESSION_SOURCE)")
	fs.StringVar(&values.openCodeUA, "opencode-user-agent", values.openCodeUA, "User-Agent used when deriving a session (env OPENCODE_USER_AGENT)")
	fs.StringVar(&values.openCodeClient, "opencode-client", values.openCodeClient, "x-opencode-client value; empty disables it (env OPENCODE_CLIENT)")
	fs.StringVar(&values.supportedUAs, "supported-user-agents", values.supportedUAs, "comma-separated User-Agent prefixes to preserve (env SUPPORTED_USER_AGENT_PREFIXES)")
	fs.Int64Var(&values.maxBodyBytes, "max-body-bytes", values.maxBodyBytes, "maximum request body bytes buffered for derivation (env MAX_BODY_BYTES)")
	fs.DurationVar(&values.responseTimeout, "upstream-response-header-timeout", values.responseTimeout, "upstream response header timeout (env UPSTREAM_RESPONSE_HEADER_TIMEOUT)")
	fs.DurationVar(&values.shutdownTimeout, "shutdown-timeout", values.shutdownTimeout, "graceful shutdown timeout (env SHUTDOWN_TIMEOUT)")
	return fs
}

func (values flagValues) validate() (Config, error) {
	listenAddr := strings.TrimSpace(values.listen)
	if err := validateListenAddr(listenAddr); err != nil {
		return Config{}, err
	}

	upstream, err := parseUpstream(values.upstream)
	if err != nil {
		return Config{}, err
	}

	sessionHeader := strings.TrimSpace(values.sessionHeader)
	if sessionHeader == "" {
		return Config{}, errors.New("session header must not be empty (SESSION_HEADER)")
	}
	if !validHeaderName(sessionHeader) {
		return Config{}, fmt.Errorf("session header must be a valid HTTP token (SESSION_HEADER), got %q", sessionHeader)
	}
	if isDeniedHeader(sessionHeader) {
		return Config{}, fmt.Errorf("session header must not be a restricted header (SESSION_HEADER): %s", strings.ToLower(sessionHeader))
	}

	mode, err := resolve.ParseMode(values.sessionSource)
	if err != nil {
		return Config{}, fmt.Errorf("%w (SESSION_SOURCE)", err)
	}

	openCodeUA := strings.TrimSpace(values.openCodeUA)
	if openCodeUA == "" {
		return Config{}, errors.New("opencode user agent must not be empty (OPENCODE_USER_AGENT)")
	}
	if values.maxBodyBytes <= 0 || values.maxBodyBytes > maxBodyBytesLimit {
		return Config{}, errors.New("max body bytes must be greater than zero and at most 1 GiB (MAX_BODY_BYTES)")
	}
	if values.responseTimeout <= 0 {
		return Config{}, errors.New("upstream response header timeout must be greater than zero (UPSTREAM_RESPONSE_HEADER_TIMEOUT)")
	}
	if values.shutdownTimeout <= 0 {
		return Config{}, errors.New("shutdown timeout must be greater than zero (SHUTDOWN_TIMEOUT)")
	}

	return Config{
		ListenAddr:                    listenAddr,
		Upstream:                      upstream,
		SessionHeader:                 sessionHeader,
		SessionMode:                   mode,
		OpenCodeUserAgent:             openCodeUA,
		OpenCodeClient:                strings.TrimSpace(values.openCodeClient),
		SupportedUserAgentPrefixes:    splitCSV(values.supportedUAs),
		MaxBodyBytes:                  values.maxBodyBytes,
		UpstreamResponseHeaderTimeout: values.responseTimeout,
		ShutdownTimeout:               values.shutdownTimeout,
	}, nil
}

func validateListenAddr(addr string) error {
	if addr == "" {
		return errors.New("listen address must not be empty (LISTEN_ADDR)")
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("listen address must be host:port (LISTEN_ADDR), got %q", addr)
	}
	if !IsNumericPort(port) {
		return fmt.Errorf("listen address must have a numeric port (LISTEN_ADDR), got %q", addr)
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
		return nil, errors.New("upstream is required (set UPSTREAM or -upstream)")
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
