package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func noEnv(string) (string, bool) { return "", false }

func envMap(values map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		value, ok := values[key]
		return value, ok
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func newTestLogger(logs io.Writer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

func waitForLogEntry(t *testing.T, logs *syncBuffer, msg string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		for _, line := range strings.Split(logs.String(), "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			var entry map[string]any
			if err := json.Unmarshal([]byte(line), &entry); err != nil {
				t.Fatalf("invalid log line %q: %v", line, err)
			}
			if entry["msg"] == msg {
				return entry
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no log entry with msg %q:\n%s", msg, logs.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func startWildcardServer(t *testing.T, handler http.Handler) string {
	t.Helper()
	listener, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	server := &http.Server{Handler: handler}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })

	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatalf("split listener address: %v", err)
	}
	return port
}

func healthyHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/-/healthz" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "ok\n")
	})
}

func TestWantsHealthProbe(t *testing.T) {
	for _, args := range [][]string{
		{"-health"},
		{"--health"},
		{"-health", "-listen", "127.0.0.1:8080"},
		{"--health", "-listen", "127.0.0.1:8080"},
	} {
		if !WantsHealthProbe(args) {
			t.Fatalf("WantsHealthProbe(%v) = false", args)
		}
	}
	for _, args := range [][]string{
		nil,
		{"-listen", "127.0.0.1:8080"},
		{"-listen", "127.0.0.1:8080", "-health"},
		{"-upstream", "-health"},
		{"-healthcheck"},
		{"-h"},
		{"--health=true"},
	} {
		if WantsHealthProbe(args) {
			t.Fatalf("WantsHealthProbe(%v) = true", args)
		}
	}
}

func TestHealthProbeSuccess(t *testing.T) {
	port := startWildcardServer(t, healthyHandler())
	var stderr bytes.Buffer

	if code := HealthProbe([]string{"-health", "-listen", "0.0.0.0:" + port}, noEnv, &stderr); code != 0 {
		t.Fatalf("HealthProbe = %d, stderr = %s", code, stderr.String())
	}
	if got := stderr.String(); got != "" {
		t.Fatalf("stderr = %q, want empty", got)
	}
}

func TestHealthProbeHonorsEnvAndFlagPrecedence(t *testing.T) {
	port := startWildcardServer(t, healthyHandler())
	var stderr bytes.Buffer

	if code := HealthProbe([]string{"-health"}, envMap(map[string]string{
		"LISTEN_ADDR": "0.0.0.0:" + port,
	}), &stderr); code != 0 {
		t.Fatalf("env listen: HealthProbe = %d, stderr = %s", code, stderr.String())
	}

	// The flag must win over a broken env value.
	stderr.Reset()
	if code := HealthProbe([]string{"-health", "-listen", "0.0.0.0:" + port}, envMap(map[string]string{
		"LISTEN_ADDR": "127.0.0.1:1",
	}), &stderr); code != 0 {
		t.Fatalf("flag precedence: HealthProbe = %d, stderr = %s", code, stderr.String())
	}
}

func TestHealthProbeFailure(t *testing.T) {
	t.Run("non-200", func(t *testing.T) {
		port := startWildcardServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "unhealthy", http.StatusInternalServerError)
		}))
		var stderr bytes.Buffer
		if code := HealthProbe([]string{"-health", "-listen", "0.0.0.0:" + port}, noEnv, &stderr); code != 1 {
			t.Fatalf("HealthProbe = %d, want 1 (stderr %q)", code, stderr.String())
		}
	})

	t.Run("connection refused", func(t *testing.T) {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		addr := listener.Addr().String()
		_ = listener.Close()

		var stderr bytes.Buffer
		if code := HealthProbe([]string{"-health", "-listen", addr}, noEnv, &stderr); code != 1 {
			t.Fatalf("HealthProbe = %d, want 1 (stderr %q)", code, stderr.String())
		}
	})

	t.Run("non-numeric port", func(t *testing.T) {
		var stderr bytes.Buffer
		if code := HealthProbe([]string{"-health", "-listen", "127.0.0.1:http"}, noEnv, &stderr); code != 1 {
			t.Fatalf("HealthProbe = %d, want 1", code)
		}
		if !strings.Contains(stderr.String(), "invalid listen port") {
			t.Fatalf("stderr = %q", stderr.String())
		}
	})

	t.Run("invalid address", func(t *testing.T) {
		var stderr bytes.Buffer
		if code := HealthProbe([]string{"-health", "-listen", "nope"}, noEnv, &stderr); code != 1 {
			t.Fatalf("HealthProbe = %d, want 1", code)
		}
		if !strings.Contains(stderr.String(), "invalid listen address") {
			t.Fatalf("stderr = %q", stderr.String())
		}
	})

	t.Run("no redirects", func(t *testing.T) {
		var followed atomic.Int64
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			followed.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(target.Close)

		port := startWildcardServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL, http.StatusFound)
		}))
		var stderr bytes.Buffer
		if code := HealthProbe([]string{"-health", "-listen", "0.0.0.0:" + port}, noEnv, &stderr); code != 1 {
			t.Fatalf("HealthProbe = %d, want 1", code)
		}
		if got := followed.Load(); got != 0 {
			t.Fatalf("redirect was followed %d times", got)
		}
	})

	t.Run("unexpected arguments", func(t *testing.T) {
		var stderr bytes.Buffer
		if code := HealthProbe([]string{"-health", "extra"}, noEnv, &stderr); code != 1 {
			t.Fatalf("HealthProbe = %d, want 1", code)
		}
	})
}

func TestHealthProbeHelp(t *testing.T) {
	var stderr bytes.Buffer
	if code := HealthProbe([]string{"-health", "-h"}, noEnv, &stderr); code != 0 {
		t.Fatalf("HealthProbe = %d, want 0", code)
	}
	if !strings.Contains(stderr.String(), "usage: opencode-session-proxy -health") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestRunConfigError(t *testing.T) {
	logs := &syncBuffer{}
	err := Run(context.Background(), nil, noEnv, newTestLogger(logs))
	if err == nil {
		t.Fatal("expected an error")
	}
	var configErr *ConfigError
	if !errors.As(err, &configErr) {
		t.Fatalf("error type = %T, want *ConfigError", err)
	}
	if strings.Contains(logs.String(), "proxy listening") {
		t.Fatalf("startup was logged despite a config error:\n%s", logs.String())
	}
}

func TestRunListenerFailureDoesNotLogStartup(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer listener.Close()

	logs := &syncBuffer{}
	err = Run(context.Background(), []string{
		"-upstream", "https://opencode.ai/inference/go",
		"-listen", listener.Addr().String(),
	}, noEnv, newTestLogger(logs))
	if err == nil {
		t.Fatal("expected a bind error")
	}
	if !strings.Contains(err.Error(), "listen") {
		t.Fatalf("error = %q", err)
	}
	if strings.Contains(logs.String(), "proxy listening") {
		t.Fatalf("startup was logged despite a bind error:\n%s", logs.String())
	}
}

func TestRunServesHealthAndShutsDown(t *testing.T) {
	logs := &syncBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- Run(ctx, []string{
			"-upstream", "https://opencode.ai/inference/go",
			"-listen", "127.0.0.1:0",
		}, noEnv, newTestLogger(logs))
	}()

	entry := waitForLogEntry(t, logs, "proxy listening")
	addr, ok := entry["addr"].(string)
	if !ok || addr == "" {
		t.Fatalf("startup addr = %v", entry["addr"])
	}
	if strings.Contains(addr, ":0") {
		t.Fatalf("startup logged the unbound address %q", addr)
	}
	if got := entry["upstream_scheme"]; got != "https" {
		t.Fatalf("upstream_scheme = %v", got)
	}
	if got := entry["upstream_host"]; got != "opencode.ai" {
		t.Fatalf("upstream_host = %v", got)
	}
	if got := entry["upstream_path"]; got != "/inference/go" {
		t.Fatalf("upstream_path = %v", got)
	}
	if got := entry["session_header"]; got != "x-opencode-session" {
		t.Fatalf("session_header = %v", got)
	}
	if got := entry["session_mode"]; got != "auto" {
		t.Fatalf("session_mode = %v", got)
	}

	client := &http.Client{Timeout: 3 * time.Second}
	for _, path := range []string{"/-/healthz", "/-/ready", "/healthz"} {
		resp, err := client.Get("http://" + addr + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s status = %d", path, resp.StatusCode)
		}
		if string(body) != "ok\n" {
			t.Fatalf("%s body = %q", path, body)
		}
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Run returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after cancellation")
	}
	if !strings.Contains(logs.String(), `"msg":"shutting down"`) {
		t.Fatalf("no shutdown log:\n%s", logs.String())
	}
}
