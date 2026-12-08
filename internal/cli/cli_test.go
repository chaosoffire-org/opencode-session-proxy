package cli

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
)

func envMap(values map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		value, ok := values[key]
		return value, ok
	}
}

func execute(t *testing.T, args []string, env map[string]string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Execute(context.Background(), args, Options{
		LookupEnv: envMap(env),
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		Stdout:    &stdout,
		Stderr:    &stderr,
	})
	return code, stdout.String(), stderr.String()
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

func closedAddr(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}
	return addr
}

func TestHelp(t *testing.T) {
	for _, arg := range []string{"--help", "-h"} {
		code, stdout, stderr := execute(t, []string{arg}, map[string]string{
			"MAX_BODY_BYTES":                   "nope",
			"UPSTREAM_RESPONSE_HEADER_TIMEOUT": "soon",
		})
		if code != 0 {
			t.Fatalf("%s exit = %d, want 0 (stderr %q)", arg, code, stderr)
		}
		for _, want := range []string{"Usage:", "--listen", "--upstream", "--health", "--session-source"} {
			if !strings.Contains(stdout, want) {
				t.Fatalf("%s help is missing %q:\n%s", arg, want, stdout)
			}
		}
		if stderr != "" {
			t.Fatalf("%s stderr = %q, want empty", arg, stderr)
		}
	}
}

func TestUnknownFlag(t *testing.T) {
	code, _, stderr := execute(t, []string{"--definitely-unknown"}, nil)
	if code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}
	if !strings.Contains(stderr, "unknown flag") {
		t.Fatalf("stderr = %q, want an unknown-flag error", stderr)
	}
}

func TestSingleDashLongFlagRejected(t *testing.T) {
	code, _, stderr := execute(t, []string{"-listen", "127.0.0.1:1"}, nil)
	if code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}
	if !strings.Contains(stderr, "shorthand") && !strings.Contains(stderr, "unknown flag") {
		t.Fatalf("stderr = %q, want a pflag parse error", stderr)
	}
}

func TestHealthWithoutUpstream(t *testing.T) {
	port := startWildcardServer(t, healthyHandler())

	t.Run("listen flag", func(t *testing.T) {
		code, stdout, stderr := execute(t, []string{"--health", "--listen", "0.0.0.0:" + port}, nil)
		if code != 0 {
			t.Fatalf("exit = %d, want 0 (stderr %q)", code, stderr)
		}
		if stdout != "" || stderr != "" {
			t.Fatalf("stdout = %q, stderr = %q, want both empty", stdout, stderr)
		}
	})

	t.Run("listen env", func(t *testing.T) {
		code, _, stderr := execute(t, []string{"--health"}, map[string]string{
			"LISTEN_ADDR": "0.0.0.0:" + port,
		})
		if code != 0 {
			t.Fatalf("exit = %d, want 0 (stderr %q)", code, stderr)
		}
	})

	t.Run("ignores unrelated invalid env", func(t *testing.T) {
		code, _, stderr := execute(t, []string{"--health"}, map[string]string{
			"LISTEN_ADDR":                      "0.0.0.0:" + port,
			"MAX_BODY_BYTES":                   "nope",
			"UPSTREAM_RESPONSE_HEADER_TIMEOUT": "soon",
		})
		if code != 0 {
			t.Fatalf("exit = %d, want 0 (stderr %q)", code, stderr)
		}
	})
}

func TestHealthListenPrecedence(t *testing.T) {
	port := startWildcardServer(t, healthyHandler())
	badAddr := closedAddr(t)

	t.Run("flag beats env", func(t *testing.T) {
		code, _, stderr := execute(t, []string{"--health", "--listen", "0.0.0.0:" + port}, map[string]string{
			"LISTEN_ADDR": badAddr,
		})
		if code != 0 {
			t.Fatalf("exit = %d, want 0 (stderr %q)", code, stderr)
		}
	})

	t.Run("flag beats healthy env", func(t *testing.T) {
		code, _, _ := execute(t, []string{"--health", "--listen", badAddr}, map[string]string{
			"LISTEN_ADDR": "0.0.0.0:" + port,
		})
		if code != 1 {
			t.Fatalf("exit = %d, want 1", code)
		}
	})
}

func TestHealthProbeFailure(t *testing.T) {
	port := startWildcardServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unhealthy", http.StatusInternalServerError)
	}))
	code, _, stderr := execute(t, []string{"--health", "--listen", "0.0.0.0:" + port}, nil)
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if !strings.Contains(stderr, "status 500") {
		t.Fatalf("stderr = %q, want the probe status", stderr)
	}
}

func TestHealthInvalidListen(t *testing.T) {
	code, _, stderr := execute(t, []string{"--health", "--listen", "nope"}, nil)
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if !strings.Contains(stderr, "invalid listen address") {
		t.Fatalf("stderr = %q", stderr)
	}
}

func TestHealthExtraArguments(t *testing.T) {
	code, _, _ := execute(t, []string{"--health", "extra"}, nil)
	if code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}
}

func TestConfigErrorExitCodes(t *testing.T) {
	cases := [][]string{
		{},
		{"--upstream", "https://example.com", "--session-source", "prompt"},
		{"--upstream", "https://example.com", "--max-body-bytes", "nope"},
		{"--upstream", "https://example.com", "--listen", "nope"},
	}
	for _, args := range cases {
		code, _, stderr := execute(t, args, nil)
		if code != 2 {
			t.Fatalf("Execute(%v) exit = %d, want 2 (stderr %q)", args, code, stderr)
		}
		if stderr == "" {
			t.Fatalf("Execute(%v) produced no error text", args)
		}
	}
}

func TestRuntimeErrorExitCode(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer listener.Close()

	code, _, stderr := execute(t, []string{
		"--upstream", "https://example.com",
		"--listen", listener.Addr().String(),
	}, nil)
	if code != 1 {
		t.Fatalf("exit = %d, want 1 (stderr %q)", code, stderr)
	}
	if stderr != "" {
		t.Fatalf("stderr = %q, want runtime errors logged through the logger", stderr)
	}
}
