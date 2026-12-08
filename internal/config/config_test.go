package config

import (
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

func validValues() Values {
	values := BaseDefaults()
	values.Upstream = "https://example.com"
	return values
}

func mustValidate(t *testing.T, values Values) Config {
	t.Helper()
	cfg, err := values.Validate()
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}
	return cfg
}

func TestBaseDefaults(t *testing.T) {
	cfg := mustValidate(t, validValues())

	if cfg.ListenAddr != DefaultListenAddr {
		t.Fatalf("ListenAddr = %q", cfg.ListenAddr)
	}
	if got := cfg.Upstream.String(); got != "https://example.com" {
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

func TestApplyEnvAndFlagPrecedence(t *testing.T) {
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

	values := BaseDefaults()
	values.Upstream = "https://flag.example"
	values.ListenAddr = "127.0.0.1:7777"
	values.SessionSource = "client"
	values.OpenCodeClient = "flag-client"
	values.SupportedUserAgents = "gamma/"
	changed := map[string]bool{
		"listen":                true,
		"upstream":              true,
		"session-source":        true,
		"opencode-client":       true,
		"supported-user-agents": true,
	}
	if err := ApplyEnv(&values, changed, envMap(env)); err != nil {
		t.Fatalf("ApplyEnv: %v", err)
	}
	cfg := mustValidate(t, values)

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

func TestApplyEnvFlagOverridesEmptyEnv(t *testing.T) {
	values := BaseDefaults()
	values.OpenCodeClient = "flag-client"
	if err := ApplyEnv(&values, map[string]bool{"opencode-client": true}, envMap(map[string]string{
		"UPSTREAM":        "https://example.com",
		"OPENCODE_CLIENT": "",
	})); err != nil {
		t.Fatalf("ApplyEnv: %v", err)
	}
	cfg := mustValidate(t, values)
	if cfg.OpenCodeClient != "flag-client" {
		t.Fatalf("OpenCodeClient = %q", cfg.OpenCodeClient)
	}
}

func TestApplyEnvOpenCodeClientEmptySemantics(t *testing.T) {
	t.Run("unset uses default", func(t *testing.T) {
		values := validValues()
		if err := ApplyEnv(&values, nil, noEnv); err != nil {
			t.Fatalf("ApplyEnv: %v", err)
		}
		cfg := mustValidate(t, values)
		if cfg.OpenCodeClient != DefaultOpenCodeClient {
			t.Fatalf("OpenCodeClient = %q", cfg.OpenCodeClient)
		}
	})
	t.Run("explicitly empty disables", func(t *testing.T) {
		values := validValues()
		if err := ApplyEnv(&values, nil, envMap(map[string]string{"OPENCODE_CLIENT": ""})); err != nil {
			t.Fatalf("ApplyEnv: %v", err)
		}
		cfg := mustValidate(t, values)
		if cfg.OpenCodeClient != "" {
			t.Fatalf("OpenCodeClient = %q, want empty", cfg.OpenCodeClient)
		}
	})
	t.Run("flag empty disables", func(t *testing.T) {
		values := validValues()
		values.OpenCodeClient = ""
		if err := ApplyEnv(&values, map[string]bool{"opencode-client": true}, noEnv); err != nil {
			t.Fatalf("ApplyEnv: %v", err)
		}
		cfg := mustValidate(t, values)
		if cfg.OpenCodeClient != "" {
			t.Fatalf("OpenCodeClient = %q, want empty", cfg.OpenCodeClient)
		}
	})
}

func TestApplyEnvSupportedUserAgentEmptySemantics(t *testing.T) {
	t.Run("unset uses defaults", func(t *testing.T) {
		values := validValues()
		if err := ApplyEnv(&values, nil, noEnv); err != nil {
			t.Fatalf("ApplyEnv: %v", err)
		}
		cfg := mustValidate(t, values)
		if len(cfg.SupportedUserAgentPrefixes) != len(DefaultSupportedUserAgentPrefixes()) {
			t.Fatalf("prefixes = %v", cfg.SupportedUserAgentPrefixes)
		}
	})
	t.Run("explicitly empty disables all", func(t *testing.T) {
		values := validValues()
		if err := ApplyEnv(&values, nil, envMap(map[string]string{"SUPPORTED_USER_AGENT_PREFIXES": ""})); err != nil {
			t.Fatalf("ApplyEnv: %v", err)
		}
		cfg := mustValidate(t, values)
		if len(cfg.SupportedUserAgentPrefixes) != 0 {
			t.Fatalf("prefixes = %v, want none", cfg.SupportedUserAgentPrefixes)
		}
	})
	t.Run("flag empty disables all", func(t *testing.T) {
		values := validValues()
		values.SupportedUserAgents = ""
		if err := ApplyEnv(&values, map[string]bool{"supported-user-agents": true}, noEnv); err != nil {
			t.Fatalf("ApplyEnv: %v", err)
		}
		cfg := mustValidate(t, values)
		if len(cfg.SupportedUserAgentPrefixes) != 0 {
			t.Fatalf("prefixes = %v, want none", cfg.SupportedUserAgentPrefixes)
		}
	})
	t.Run("csv normalization", func(t *testing.T) {
		values := validValues()
		values.SupportedUserAgents = " Alpha/ , beta/ ,, "
		cfg := mustValidate(t, values)
		if got := strings.Join(cfg.SupportedUserAgentPrefixes, ","); got != "alpha/,beta/" {
			t.Fatalf("prefixes = %q", got)
		}
	})
}

func TestValidateSessionHeaderEmptySemantics(t *testing.T) {
	t.Run("unset uses default", func(t *testing.T) {
		cfg := mustValidate(t, validValues())
		if cfg.SessionHeader != DefaultSessionHeader {
			t.Fatalf("SessionHeader = %q", cfg.SessionHeader)
		}
	})
	t.Run("explicitly empty is an error", func(t *testing.T) {
		values := validValues()
		if err := ApplyEnv(&values, nil, envMap(map[string]string{"SESSION_HEADER": ""})); err != nil {
			t.Fatalf("ApplyEnv: %v", err)
		}
		if _, err := values.Validate(); err == nil {
			t.Fatal("expected an error")
		}
	})
}

func TestApplyEnvSessionSourceEmptyIsAuto(t *testing.T) {
	values := validValues()
	if err := ApplyEnv(&values, nil, envMap(map[string]string{"SESSION_SOURCE": ""})); err != nil {
		t.Fatalf("ApplyEnv: %v", err)
	}
	cfg := mustValidate(t, values)
	if cfg.SessionMode != resolve.ModeAuto {
		t.Fatalf("SessionMode = %v", cfg.SessionMode)
	}
}

func TestValidateSessionSource(t *testing.T) {
	for _, value := range []string{"auto", "AUTO", "Client"} {
		values := validValues()
		values.SessionSource = value
		if _, err := values.Validate(); err != nil {
			t.Fatalf("Validate(%q): %v", value, err)
		}
	}
	for _, value := range []string{"prompt", "header", "header-only", "magic", ""} {
		values := validValues()
		values.SessionSource = value
		_, err := values.Validate()
		if err == nil {
			t.Fatalf("Validate(%q) expected an error", value)
		}
		if !strings.Contains(err.Error(), "SESSION_SOURCE") {
			t.Fatalf("error %q does not name SESSION_SOURCE", err)
		}
	}
}

func TestValidateRejectsDeniedSessionHeaders(t *testing.T) {
	denied := []string{
		"Authorization", "Proxy-Authorization", "Cookie", "Set-Cookie", "Host",
		"Content-Length", "Transfer-Encoding", "Connection", "Upgrade", "TE",
		"Trailer", "Keep-Alive", "Proxy-Connection", "X-Forwarded-For",
		"X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-IP", "User-Agent",
		"x-api-key", "AUTHORIZATION",
	}
	for _, header := range denied {
		values := validValues()
		values.SessionHeader = header
		_, err := values.Validate()
		if err == nil {
			t.Fatalf("session header %q was accepted", header)
		}
		if !strings.Contains(err.Error(), "restricted") {
			t.Fatalf("error for %q = %q, want a restricted-header error", header, err)
		}
	}
	values := validValues()
	values.SessionHeader = "x_custom.session"
	if cfg := mustValidate(t, values); cfg.SessionHeader != "x_custom.session" {
		t.Fatalf("SessionHeader = %q", cfg.SessionHeader)
	}
}

func TestValidateRejectsInvalidSessionHeaderTokens(t *testing.T) {
	for _, header := range []string{"bad header", "x:y", "héader", "x/y", ""} {
		values := validValues()
		values.SessionHeader = header
		if _, err := values.Validate(); err == nil {
			t.Fatalf("session header %q was accepted", header)
		}
	}
}

func TestValidateUpstream(t *testing.T) {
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
			values := BaseDefaults()
			values.Upstream = tc.upstream
			_, err := values.Validate()
			if err == nil {
				t.Fatalf("upstream %q was accepted", tc.upstream)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %q, want it to contain %q", err, tc.wantErr)
			}
		})
	}
}

func TestValidateUpstreamStripsTrailingSlash(t *testing.T) {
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
		values := BaseDefaults()
		values.Upstream = input
		cfg := mustValidate(t, values)
		if cfg.Upstream.Path != wantPath {
			t.Fatalf("upstream %q path = %q, want %q", input, cfg.Upstream.Path, wantPath)
		}
	}
}

func TestValidateListenAddr(t *testing.T) {
	valid := []string{":8080", ":0", "127.0.0.1:9999", "localhost:8080", "[::1]:8080", "[::]:0"}
	for _, addr := range valid {
		values := validValues()
		values.ListenAddr = addr
		if _, err := values.Validate(); err != nil {
			t.Fatalf("listen address %q rejected: %v", addr, err)
		}
	}
	invalid := []string{"", "nope", ":http", ":65536", ":-1", "127.0.0.1", ": 8080"}
	for _, addr := range invalid {
		values := validValues()
		values.ListenAddr = addr
		_, err := values.Validate()
		if err == nil {
			t.Fatalf("listen address %q was accepted", addr)
		}
		if !strings.Contains(err.Error(), "listen address") {
			t.Fatalf("error = %q, want a listen-address error", err)
		}
	}
}

func TestValidateMaxBodyBytes(t *testing.T) {
	for _, value := range []int64{1, 33554432, 1073741824} {
		values := validValues()
		values.MaxBodyBytes = value
		if _, err := values.Validate(); err != nil {
			t.Fatalf("max body bytes %d rejected: %v", value, err)
		}
	}
	for _, value := range []int64{0, -1, 1073741825} {
		values := validValues()
		values.MaxBodyBytes = value
		_, err := values.Validate()
		if err == nil {
			t.Fatalf("max body bytes %d was accepted", value)
		}
		if !strings.Contains(err.Error(), "MAX_BODY_BYTES") {
			t.Fatalf("error = %q, want it to name max body bytes", err)
		}
	}
}

func TestValidateTimeoutValues(t *testing.T) {
	for _, flagName := range []string{"upstream-response-header-timeout", "shutdown-timeout"} {
		for _, value := range []time.Duration{0, -time.Second} {
			values := validValues()
			if flagName == "upstream-response-header-timeout" {
				values.UpstreamResponseHeaderTimeout = value
			} else {
				values.ShutdownTimeout = value
			}
			if _, err := values.Validate(); err == nil {
				t.Fatalf("%s %s was accepted", flagName, value)
			}
		}
	}
	values := validValues()
	values.UpstreamResponseHeaderTimeout = 2 * time.Minute
	values.ShutdownTimeout = 5 * time.Second
	cfg := mustValidate(t, values)
	if cfg.UpstreamResponseHeaderTimeout != 2*time.Minute || cfg.ShutdownTimeout != 5*time.Second {
		t.Fatalf("timeouts = %s, %s", cfg.UpstreamResponseHeaderTimeout, cfg.ShutdownTimeout)
	}
}

func TestValidateOpenCodeUserAgent(t *testing.T) {
	for _, value := range []string{"", "   "} {
		values := validValues()
		values.OpenCodeUserAgent = value
		if _, err := values.Validate(); err == nil {
			t.Fatalf("empty user agent %q was accepted", value)
		}
	}
	values := validValues()
	if err := ApplyEnv(&values, nil, envMap(map[string]string{"OPENCODE_USER_AGENT": ""})); err != nil {
		t.Fatalf("ApplyEnv: %v", err)
	}
	if _, err := values.Validate(); err != nil {
		t.Fatalf("empty env OPENCODE_USER_AGENT should use the default: %v", err)
	}
	values = validValues()
	values.OpenCodeUserAgent = " custom/1.0 "
	cfg := mustValidate(t, values)
	if cfg.OpenCodeUserAgent != "custom/1.0" {
		t.Fatalf("OpenCodeUserAgent = %q", cfg.OpenCodeUserAgent)
	}
}

func TestApplyEnvTypedErrors(t *testing.T) {
	cases := map[string]string{
		"MAX_BODY_BYTES":                   "nope",
		"UPSTREAM_RESPONSE_HEADER_TIMEOUT": "soon",
		"SHUTDOWN_TIMEOUT":                 "later",
	}
	for envName, value := range cases {
		values := BaseDefaults()
		err := ApplyEnv(&values, nil, envMap(map[string]string{envName: value}))
		if err == nil {
			t.Fatalf("invalid env %s was accepted", envName)
		}
		if !strings.Contains(err.Error(), envName) {
			t.Fatalf("error = %q, want it to name %s", err, envName)
		}
	}
}

func TestApplyEnvSkipsTypedEnvForChangedFlags(t *testing.T) {
	values := validValues()
	values.MaxBodyBytes = 1024
	values.UpstreamResponseHeaderTimeout = 90 * time.Second
	values.ShutdownTimeout = 3 * time.Second
	changed := map[string]bool{
		"max-body-bytes":                   true,
		"upstream-response-header-timeout": true,
		"shutdown-timeout":                 true,
	}
	if err := ApplyEnv(&values, changed, envMap(map[string]string{
		"MAX_BODY_BYTES":                   "nope",
		"UPSTREAM_RESPONSE_HEADER_TIMEOUT": "soon",
		"SHUTDOWN_TIMEOUT":                 "later",
	})); err != nil {
		t.Fatalf("ApplyEnv: %v", err)
	}
	cfg := mustValidate(t, values)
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

func TestApplyEnvNilLookupEnv(t *testing.T) {
	values := validValues()
	if err := ApplyEnv(&values, nil, nil); err != nil {
		t.Fatalf("ApplyEnv: %v", err)
	}
	mustValidate(t, values)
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

func TestErrorsAreLowercase(t *testing.T) {
	badUpstream := validValues()
	badUpstream.Upstream = "ftp://example.com"
	badHeader := validValues()
	badHeader.SessionHeader = "bad header"
	badSource := validValues()
	badSource.SessionSource = "prompt"
	badBody := validValues()
	badBody.MaxBodyBytes = 0

	for _, v := range []Values{{}, badUpstream, badHeader, badSource, badBody} {
		_, err := v.Validate()
		if err == nil {
			continue
		}
		message := err.Error()
		if message == "" || message[0] < 'a' || message[0] > 'z' {
			t.Fatalf("error %q does not start lowercase", message)
		}
	}

	envValues := BaseDefaults()
	err := ApplyEnv(&envValues, nil, envMap(map[string]string{"MAX_BODY_BYTES": "nope"}))
	if err == nil {
		t.Fatal("expected an error")
	}
	if message := err.Error(); message == "" || message[0] < 'a' || message[0] > 'z' {
		t.Fatalf("error %q does not start lowercase", message)
	}
}
