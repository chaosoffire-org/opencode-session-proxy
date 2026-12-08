package config

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/chaosoffire-org/opencode-session-proxy/internal/resolve"
)

func noEnv(string) (string, bool) { return "", false }

func envMap(values map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		value, ok := values[key]
		return value, ok
	}
}

func mustLoad(t *testing.T, args []string, lookupEnv func(string) (string, bool)) Config {
	t.Helper()
	cfg, err := Load(args, lookupEnv)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return cfg
}

func TestLoadDefaults(t *testing.T) {
	cfg := mustLoad(t, []string{"-upstream", "https://opencode.ai/inference/go"}, noEnv)

	if cfg.ListenAddr != DefaultListenAddr {
		t.Fatalf("ListenAddr = %q", cfg.ListenAddr)
	}
	if got := cfg.Upstream.String(); got != "https://opencode.ai/inference/go" {
		t.Fatalf("Upstream = %q", got)
	}
	if cfg.SessionHeader != DefaultSessionHeader {
		t.Fatalf("SessionHeader = %q", cfg.SessionHeader)
	}
	if cfg.SessionMode != resolve.ModeAuto {
		t.Fatalf("SessionMode = %v", cfg.SessionMode)
	}
	if cfg.OpenCodeUserAgent != DefaultOpenCodeUserAgent {
		t.Fatalf("OpenCodeUserAgent = %q", cfg.OpenCodeUserAgent)
	}
	if cfg.OpenCodeClient != DefaultOpenCodeClient {
		t.Fatalf("OpenCodeClient = %q", cfg.OpenCodeClient)
	}
	if cfg.MaxBodyBytes != DefaultMaxBodyBytes {
		t.Fatalf("MaxBodyBytes = %d", cfg.MaxBodyBytes)
	}
	if cfg.UpstreamResponseHeaderTimeout != DefaultUpstreamResponseHeaderTimeout {
		t.Fatalf("UpstreamResponseHeaderTimeout = %s", cfg.UpstreamResponseHeaderTimeout)
	}
	if cfg.ShutdownTimeout != DefaultShutdownTimeout {
		t.Fatalf("ShutdownTimeout = %s", cfg.ShutdownTimeout)
	}
	wantPrefixes := DefaultSupportedUserAgentPrefixes()
	if strings.Join(cfg.SupportedUserAgentPrefixes, ",") != strings.Join(wantPrefixes, ",") {
		t.Fatalf("SupportedUserAgentPrefixes = %v, want %v", cfg.SupportedUserAgentPrefixes, wantPrefixes)
	}
}

func TestDefaultPrefixesAreACopy(t *testing.T) {
	first := DefaultSupportedUserAgentPrefixes()
	first[0] = "mutated/"
	second := DefaultSupportedUserAgentPrefixes()
	if second[0] == "mutated/" {
		t.Fatal("DefaultSupportedUserAgentPrefixes returned shared storage")
	}
}

func TestLoadEnvAndFlagPrecedence(t *testing.T) {
	env := map[string]string{
		"LISTEN_ADDR":                      "127.0.0.1:9999",
		"UPSTREAM":                         "https://env.example/base/",
		"SESSION_SOURCE":                   "auto",
		"SESSION_HEADER":                   "x-custom-session",
		"OPENCODE_USER_AGENT":              "opencode/9.9.9",
		"OPENCODE_CLIENT":                  "env-client",
		"SUPPORTED_USER_AGENT_PREFIXES":    "alpha/, beta/",
		"MAX_BODY_BYTES":                   "1024",
		"UPSTREAM_RESPONSE_HEADER_TIMEOUT": "90s",
		"SHUTDOWN_TIMEOUT":                 "3s",
	}
	cfg := mustLoad(t, []string{
		"-upstream", "https://flag.example",
		"-listen", "127.0.0.1:7777",
		"-session-source", "client",
		"-opencode-client", "flag-client",
		"-supported-user-agents", "gamma/",
	}, envMap(env))

	if got := cfg.Upstream.String(); got != "https://flag.example" {
		t.Fatalf("Upstream = %q", got)
	}
	if cfg.ListenAddr != "127.0.0.1:7777" {
		t.Fatalf("ListenAddr = %q", cfg.ListenAddr)
	}
	if cfg.SessionMode != resolve.ModeClient {
		t.Fatalf("SessionMode = %v", cfg.SessionMode)
	}
	if cfg.SessionHeader != "x-custom-session" {
		t.Fatalf("SessionHeader = %q", cfg.SessionHeader)
	}
	if cfg.OpenCodeUserAgent != "opencode/9.9.9" {
		t.Fatalf("OpenCodeUserAgent = %q", cfg.OpenCodeUserAgent)
	}
	if cfg.OpenCodeClient != "flag-client" {
		t.Fatalf("OpenCodeClient = %q", cfg.OpenCodeClient)
	}
	if got := strings.Join(cfg.SupportedUserAgentPrefixes, ","); got != "gamma/" {
		t.Fatalf("SupportedUserAgentPrefixes = %q", got)
	}
	if cfg.MaxBodyBytes != 1024 {
		t.Fatalf("MaxBodyBytes = %d", cfg.MaxBodyBytes)
	}
	if cfg.UpstreamResponseHeaderTimeout != 90*time.Second {
		t.Fatalf("UpstreamResponseHeaderTimeout = %s", cfg.UpstreamResponseHeaderTimeout)
	}
	if cfg.ShutdownTimeout != 3*time.Second {
		t.Fatalf("ShutdownTimeout = %s", cfg.ShutdownTimeout)
	}
}

func TestLoadFlagOverridesEmptyEnv(t *testing.T) {
	env := map[string]string{"UPSTREAM": "https://example.com", "OPENCODE_CLIENT": ""}
	cfg := mustLoad(t, []string{"-opencode-client", "flag-client"}, envMap(env))
	if cfg.OpenCodeClient != "flag-client" {
		t.Fatalf("OpenCodeClient = %q", cfg.OpenCodeClient)
	}
}

func TestLoadOpenCodeClientEmptySemantics(t *testing.T) {
	t.Run("unset uses default", func(t *testing.T) {
		cfg := mustLoad(t, []string{"-upstream", "https://example.com"}, noEnv)
		if cfg.OpenCodeClient != DefaultOpenCodeClient {
			t.Fatalf("OpenCodeClient = %q", cfg.OpenCodeClient)
		}
	})
	t.Run("explicitly empty disables", func(t *testing.T) {
		cfg := mustLoad(t, []string{"-upstream", "https://example.com"}, envMap(map[string]string{"OPENCODE_CLIENT": ""}))
		if cfg.OpenCodeClient != "" {
			t.Fatalf("OpenCodeClient = %q, want empty", cfg.OpenCodeClient)
		}
	})
	t.Run("flag empty disables", func(t *testing.T) {
		cfg := mustLoad(t, []string{"-upstream", "https://example.com", "-opencode-client", ""}, noEnv)
		if cfg.OpenCodeClient != "" {
			t.Fatalf("OpenCodeClient = %q, want empty", cfg.OpenCodeClient)
		}
	})
}

func TestLoadSupportedUserAgentEmptySemantics(t *testing.T) {
	t.Run("unset uses defaults", func(t *testing.T) {
		cfg := mustLoad(t, []string{"-upstream", "https://example.com"}, noEnv)
		if len(cfg.SupportedUserAgentPrefixes) != len(DefaultSupportedUserAgentPrefixes()) {
			t.Fatalf("prefixes = %v", cfg.SupportedUserAgentPrefixes)
		}
	})
	t.Run("explicitly empty disables all", func(t *testing.T) {
		cfg := mustLoad(t, []string{"-upstream", "https://example.com"}, envMap(map[string]string{"SUPPORTED_USER_AGENT_PREFIXES": ""}))
		if len(cfg.SupportedUserAgentPrefixes) != 0 {
			t.Fatalf("prefixes = %v, want none", cfg.SupportedUserAgentPrefixes)
		}
	})
	t.Run("flag empty disables all", func(t *testing.T) {
		cfg := mustLoad(t, []string{"-upstream", "https://example.com", "-supported-user-agents", ""}, noEnv)
		if len(cfg.SupportedUserAgentPrefixes) != 0 {
			t.Fatalf("prefixes = %v, want none", cfg.SupportedUserAgentPrefixes)
		}
	})
	t.Run("csv normalization", func(t *testing.T) {
		cfg := mustLoad(t, []string{"-upstream", "https://example.com", "-supported-user-agents", " Alpha/ , beta/ ,, "}, noEnv)
		if got := strings.Join(cfg.SupportedUserAgentPrefixes, ","); got != "alpha/,beta/" {
			t.Fatalf("prefixes = %q", got)
		}
	})
}

func TestLoadSessionHeaderEmptySemantics(t *testing.T) {
	t.Run("unset uses default", func(t *testing.T) {
		cfg := mustLoad(t, []string{"-upstream", "https://example.com"}, noEnv)
		if cfg.SessionHeader != DefaultSessionHeader {
			t.Fatalf("SessionHeader = %q", cfg.SessionHeader)
		}
	})
	t.Run("explicitly empty is an error", func(t *testing.T) {
		_, err := Load([]string{"-upstream", "https://example.com"}, envMap(map[string]string{"SESSION_HEADER": ""}))
		if err == nil {
			t.Fatal("expected an error")
		}
	})
}

func TestLoadSessionSourceEmptyEnvIsAuto(t *testing.T) {
	cfg := mustLoad(t, []string{"-upstream", "https://example.com"}, envMap(map[string]string{"SESSION_SOURCE": ""}))
	if cfg.SessionMode != resolve.ModeAuto {
		t.Fatalf("SessionMode = %v", cfg.SessionMode)
	}
}

func TestLoadSessionSource(t *testing.T) {
	for _, value := range []string{"auto", "AUTO", "Client"} {
		if _, err := Load([]string{"-upstream", "https://example.com", "-session-source", value}, noEnv); err != nil {
			t.Fatalf("Load(%q): %v", value, err)
		}
	}
	for _, value := range []string{"prompt", "header", "header-only", "magic", ""} {
		_, err := Load([]string{"-upstream", "https://example.com", "-session-source", value}, noEnv)
		if err == nil {
			t.Fatalf("Load(%q) expected an error", value)
		}
		if !strings.Contains(err.Error(), "SESSION_SOURCE") {
			t.Fatalf("error %q does not name SESSION_SOURCE", err)
		}
	}
}

func TestLoadRejectsDeniedSessionHeaders(t *testing.T) {
	denied := []string{
		"Authorization", "Proxy-Authorization", "Cookie", "Set-Cookie", "Host",
		"Content-Length", "Transfer-Encoding", "Connection", "Upgrade", "TE",
		"Trailer", "Keep-Alive", "Proxy-Connection", "X-Forwarded-For",
		"X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-IP", "User-Agent",
		"x-api-key", "AUTHORIZATION",
	}
	for _, header := range denied {
		_, err := Load([]string{"-upstream", "https://example.com", "-session-header", header}, noEnv)
		if err == nil {
			t.Fatalf("session header %q was accepted", header)
		}
		if !strings.Contains(err.Error(), "restricted") {
			t.Fatalf("error for %q = %q, want a restricted-header error", header, err)
		}
	}
	cfg := mustLoad(t, []string{"-upstream", "https://example.com", "-session-header", "x_custom.session"}, noEnv)
	if cfg.SessionHeader != "x_custom.session" {
		t.Fatalf("SessionHeader = %q", cfg.SessionHeader)
	}
}

func TestLoadRejectsInvalidSessionHeaderTokens(t *testing.T) {
	for _, header := range []string{"bad header", "x:y", "héader", "x/y", ""} {
		if _, err := Load([]string{"-upstream", "https://example.com", "-session-header", header}, noEnv); err == nil {
			t.Fatalf("session header %q was accepted", header)
		}
	}
}

func TestLoadUpstreamValidation(t *testing.T) {
	cases := []struct {
		name     string
		upstream string
		wantErr  string
	}{
		{"missing", "", "upstream is required"},
		{"relative", "example.com/path", "upstream"},
		{"bad scheme", "ftp://example.com", "scheme"},
		{"missing host", "https://", "host"},
		{"userinfo", "https://user:pass@example.com", "userinfo"},
		{"query", "https://example.com?x=1", "query"},
		{"empty query", "https://example.com?", "query"},
		{"fragment", "https://example.com/#x", "fragment"},
		{"bare fragment", "https://example.com/#", "fragment"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load([]string{"-upstream", tc.upstream}, noEnv)
			if err == nil {
				t.Fatalf("upstream %q was accepted", tc.upstream)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %q, want it to contain %q", err, tc.wantErr)
			}
		})
	}
}

func TestLoadUpstreamStripsTrailingSlash(t *testing.T) {
	cases := map[string]string{
		"https://example.com/":                "",
		"https://example.com//":               "",
		"https://example.com/inference/go/":   "/inference/go",
		"https://example.com/inference/go///": "/inference/go",
		"https://example.com/inference/go":    "/inference/go",
		"http://example.com:8080/base/path/":  "/base/path",
		"http://example.com:8080/base/path//": "/base/path",
	}
	for input, wantPath := range cases {
		cfg := mustLoad(t, []string{"-upstream", input}, noEnv)
		if cfg.Upstream.Path != wantPath {
			t.Fatalf("upstream %q path = %q, want %q", input, cfg.Upstream.Path, wantPath)
		}
	}
}

func TestLoadListenAddrValidation(t *testing.T) {
	valid := []string{":8080", ":0", "127.0.0.1:9999", "localhost:8080", "[::1]:8080", "[::]:0"}
	for _, addr := range valid {
		if _, err := Load([]string{"-upstream", "https://example.com", "-listen", addr}, noEnv); err != nil {
			t.Fatalf("listen address %q rejected: %v", addr, err)
		}
	}
	invalid := []string{"", "nope", ":http", ":65536", ":-1", "127.0.0.1", ": 8080"}
	for _, addr := range invalid {
		_, err := Load([]string{"-upstream", "https://example.com", "-listen", addr}, noEnv)
		if err == nil {
			t.Fatalf("listen address %q was accepted", addr)
		}
		if !strings.Contains(err.Error(), "listen address") {
			t.Fatalf("error = %q, want a listen-address error", err)
		}
	}
}

func TestLoadMaxBodyBytesValidation(t *testing.T) {
	valid := []string{"1", "33554432", "1073741824"}
	for _, value := range valid {
		if _, err := Load([]string{"-upstream", "https://example.com", "-max-body-bytes", value}, noEnv); err != nil {
			t.Fatalf("-max-body-bytes %s rejected: %v", value, err)
		}
	}
	invalid := []string{"0", "-1", "1073741825", "nope"}
	for _, value := range invalid {
		_, err := Load([]string{"-upstream", "https://example.com", "-max-body-bytes", value}, noEnv)
		if err == nil {
			t.Fatalf("-max-body-bytes %s was accepted", value)
		}
		if !strings.Contains(err.Error(), "max-body-bytes") && !strings.Contains(err.Error(), "MAX_BODY_BYTES") {
			t.Fatalf("error = %q, want it to name max body bytes", err)
		}
	}
	if _, err := Load(nil, envMap(map[string]string{"UPSTREAM": "https://example.com", "MAX_BODY_BYTES": "nope"})); err == nil {
		t.Fatal("invalid env MAX_BODY_BYTES was accepted")
	}
}

func TestLoadTimeoutValidation(t *testing.T) {
	for _, flag := range []string{"-upstream-response-header-timeout", "-shutdown-timeout"} {
		for _, value := range []string{"0s", "-1s", "soon"} {
			if _, err := Load([]string{"-upstream", "https://example.com", flag, value}, noEnv); err == nil {
				t.Fatalf("%s %s was accepted", flag, value)
			}
		}
	}
	cfg := mustLoad(t, []string{
		"-upstream", "https://example.com",
		"-upstream-response-header-timeout", "2m",
		"-shutdown-timeout", "5s",
	}, noEnv)
	if cfg.UpstreamResponseHeaderTimeout != 2*time.Minute || cfg.ShutdownTimeout != 5*time.Second {
		t.Fatalf("timeouts = %s, %s", cfg.UpstreamResponseHeaderTimeout, cfg.ShutdownTimeout)
	}
	for _, envKey := range []string{"UPSTREAM_RESPONSE_HEADER_TIMEOUT", "SHUTDOWN_TIMEOUT"} {
		_, err := Load(nil, envMap(map[string]string{"UPSTREAM": "https://example.com", envKey: "soon"}))
		if err == nil {
			t.Fatalf("invalid env %s was accepted", envKey)
		}
		if !strings.Contains(err.Error(), envKey) {
			t.Fatalf("error = %q, want it to name %s", err, envKey)
		}
	}
}

func TestLoadOpenCodeUserAgent(t *testing.T) {
	for _, value := range []string{"", "   "} {
		_, err := Load([]string{"-upstream", "https://example.com", "-opencode-user-agent", value}, noEnv)
		if err == nil {
			t.Fatalf("empty user agent %q was accepted", value)
		}
	}
	if _, err := Load([]string{"-upstream", "https://example.com"}, envMap(map[string]string{"OPENCODE_USER_AGENT": ""})); err != nil {
		t.Fatalf("empty env OPENCODE_USER_AGENT should use the default: %v", err)
	}
	cfg := mustLoad(t, []string{"-upstream", "https://example.com", "-opencode-user-agent", " custom/1.0 "}, noEnv)
	if cfg.OpenCodeUserAgent != "custom/1.0" {
		t.Fatalf("OpenCodeUserAgent = %q", cfg.OpenCodeUserAgent)
	}
}

func TestLoadUnexpectedArguments(t *testing.T) {
	_, err := Load([]string{"-upstream", "https://example.com", "extra"}, noEnv)
	if err == nil || !strings.Contains(err.Error(), "unexpected arguments") {
		t.Fatalf("error = %v", err)
	}
}

func TestLoadHelp(t *testing.T) {
	for _, arg := range []string{"-h", "--help", "-help"} {
		_, err := Load([]string{arg}, noEnv)
		if !errors.Is(err, ErrHelp) {
			t.Fatalf("Load(%q) error = %v, want ErrHelp", arg, err)
		}
	}
}

func TestLoadHelpIgnoresInvalidTypedEnv(t *testing.T) {
	env := map[string]string{
		"MAX_BODY_BYTES":                   "nope",
		"UPSTREAM_RESPONSE_HEADER_TIMEOUT": "soon",
		"SHUTDOWN_TIMEOUT":                 "later",
	}
	for _, arg := range []string{"-h", "--help"} {
		if _, err := Load([]string{arg}, envMap(env)); !errors.Is(err, ErrHelp) {
			t.Fatalf("Load(%q) error = %v, want ErrHelp", arg, err)
		}
	}
}

func TestLoadFlagsOverrideInvalidTypedEnv(t *testing.T) {
	env := map[string]string{
		"MAX_BODY_BYTES":                   "nope",
		"UPSTREAM_RESPONSE_HEADER_TIMEOUT": "soon",
		"SHUTDOWN_TIMEOUT":                 "later",
	}
	cfg := mustLoad(t, []string{
		"-upstream", "https://example.com",
		"-max-body-bytes", "1024",
		"-upstream-response-header-timeout", "90s",
		"-shutdown-timeout", "3s",
	}, envMap(env))

	if cfg.MaxBodyBytes != 1024 {
		t.Fatalf("MaxBodyBytes = %d", cfg.MaxBodyBytes)
	}
	if cfg.UpstreamResponseHeaderTimeout != 90*time.Second {
		t.Fatalf("UpstreamResponseHeaderTimeout = %s", cfg.UpstreamResponseHeaderTimeout)
	}
	if cfg.ShutdownTimeout != 3*time.Second {
		t.Fatalf("ShutdownTimeout = %s", cfg.ShutdownTimeout)
	}
}

func TestLoadInvalidTypedEnvStillFailsWithoutFlag(t *testing.T) {
	_, err := Load([]string{
		"-upstream", "https://example.com",
		"-max-body-bytes", "1024",
	}, envMap(map[string]string{
		"MAX_BODY_BYTES":                   "nope",
		"UPSTREAM_RESPONSE_HEADER_TIMEOUT": "soon",
	}))
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(err.Error(), "UPSTREAM_RESPONSE_HEADER_TIMEOUT") {
		t.Fatalf("error = %q, want it to name UPSTREAM_RESPONSE_HEADER_TIMEOUT", err)
	}
}

func TestIsNumericPort(t *testing.T) {
	for _, port := range []string{"0", "80", "8080", "65535", "00080"} {
		if !IsNumericPort(port) {
			t.Fatalf("IsNumericPort(%q) = false", port)
		}
	}
	for _, port := range []string{"", "http", "-1", "+80", "65536", " 80", "80 ", "1e3"} {
		if IsNumericPort(port) {
			t.Fatalf("IsNumericPort(%q) = true", port)
		}
	}
}

func TestWriteUsage(t *testing.T) {
	var b strings.Builder
	WriteUsage(&b)
	out := b.String()
	for _, want := range []string{"usage: opencode-session-proxy", "-upstream", "UPSTREAM", "-session-source", "-max-body-bytes"} {
		if !strings.Contains(out, want) {
			t.Fatalf("usage is missing %q:\n%s", want, out)
		}
	}
}

func TestLoadErrorsAreLowercase(t *testing.T) {
	cases := [][]string{
		nil,
		{"-upstream", "ftp://example.com"},
		{"-upstream", "https://example.com", "-session-header", "bad header"},
		{"-upstream", "https://example.com", "-session-source", "prompt"},
		{"-upstream", "https://example.com", "-max-body-bytes", "0"},
	}
	for _, args := range cases {
		_, err := Load(args, noEnv)
		if err == nil {
			continue
		}
		message := err.Error()
		if message == "" || message[0] < 'a' || message[0] > 'z' {
			t.Fatalf("error %q does not start lowercase", message)
		}
	}
}
