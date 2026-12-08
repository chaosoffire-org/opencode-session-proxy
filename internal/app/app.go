// Package app owns the process lifecycle: configuration, listener, server
// timeouts, signals through a caller-provided context, graceful shutdown, and
// the health-probe binary mode.
package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/chaosoffire-org/opencode-session-proxy/internal/config"
	"github.com/chaosoffire-org/opencode-session-proxy/internal/proxy"
)

// ConfigError marks a configuration or usage failure so the command can exit
// with status 2 instead of 1.
type ConfigError struct {
	Err error
}

func (e *ConfigError) Error() string {
	if e == nil || e.Err == nil {
		return "invalid configuration"
	}
	return e.Err.Error()
}

func (e *ConfigError) Unwrap() error { return e.Err }

// Run loads configuration, binds the listener, serves until ctx is canceled,
// and shuts down gracefully.
func Run(ctx context.Context, args []string, lookupEnv func(string) (string, bool), logger *slog.Logger) error {
	cfg, err := config.Load(args, lookupEnv)
	if err != nil {
		if errors.Is(err, config.ErrHelp) {
			config.WriteUsage(os.Stdout)
			return nil
		}
		return &ConfigError{Err: err}
	}
	if logger == nil {
		logger = slog.Default()
	}

	// Bind before logging: the startup line must name the address that is
	// actually serving, and a bind failure must be reported without a
	// misleading "listening" line.
	listener, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.ListenAddr, err)
	}

	var draining atomic.Bool
	handler := proxy.New(cfg, proxy.Options{Logger: logger, Draining: &draining})
	defer handler.CloseIdleConnections()

	server := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           handler,
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    1 << 20,
		// SSE and WebSocket connections must not be cut by the server.
		ReadTimeout:  0,
		WriteTimeout: 0,
		ErrorLog:     slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
	server.RegisterOnShutdown(func() { draining.Store(true) })

	logger.Info("proxy listening",
		"addr", listener.Addr().String(),
		"upstream_scheme", cfg.Upstream.Scheme,
		"upstream_host", cfg.Upstream.Host,
		"upstream_path", cfg.Upstream.Path,
		"session_header", cfg.SessionHeader,
		"session_mode", cfg.SessionMode.String(),
		"opencode_user_agent", cfg.OpenCodeUserAgent,
		"opencode_client", cfg.OpenCodeClient,
		"supported_user_agents", strings.Join(cfg.SupportedUserAgentPrefixes, ","),
		"max_body_bytes", cfg.MaxBodyBytes,
		"upstream_response_header_timeout", cfg.UpstreamResponseHeaderTimeout.String(),
		"shutdown_timeout", cfg.ShutdownTimeout.String(),
	)

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- server.Serve(listener)
	}()

	select {
	case <-ctx.Done():
		logger.Info("shutting down", "timeout", cfg.ShutdownTimeout.String())
		draining.Store(true)

		shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			logger.Warn("graceful shutdown timed out; forcing close", "err", err)
			_ = server.Close()
		}

		if err := <-serveErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case err := <-serveErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

// WantsHealthProbe reports whether the first argument selects the
// health-probe binary mode. Restricting it to the first argument avoids
// treating a flag value (for example "-upstream -health") as a mode switch.
func WantsHealthProbe(args []string) bool {
	return len(args) > 0 && (args[0] == "-health" || args[0] == "--health")
}

// HealthProbe probes GET /-/healthz and returns a process exit code. It needs
// only the listen address, not UPSTREAM or any credential.
func HealthProbe(args []string, lookupEnv func(string) (string, bool), stderr io.Writer) int {
	addr := config.DefaultListenAddr
	if value, ok := lookupEnv("LISTEN_ADDR"); ok && strings.TrimSpace(value) != "" {
		addr = strings.TrimSpace(value)
	}

	fs := flag.NewFlagSet("opencode-session-proxy", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var health bool
	fs.BoolVar(&health, "health", false, "run the health probe")
	fs.StringVar(&addr, "listen", addr, "listen address")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: opencode-session-proxy -health [-listen host:port]")
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.Usage()
			return 0
		}
		return 1
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "health: unexpected arguments: %s\n", strings.Join(fs.Args(), " "))
		return 1
	}

	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		fmt.Fprintf(stderr, "health: invalid listen address %q: %v\n", addr, err)
		return 1
	}
	if !config.IsNumericPort(port) {
		fmt.Fprintf(stderr, "health: invalid listen port in %q\n", addr)
		return 1
	}
	// A wildcard bind is reachable on loopback.
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}

	client := &http.Client{
		Timeout:   3 * time.Second,
		Transport: &http.Transport{Proxy: nil},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	probeURL := "http://" + net.JoinHostPort(host, port) + "/-/healthz"
	resp, err := client.Get(probeURL)
	if err != nil {
		fmt.Fprintf(stderr, "health: %v\n", err)
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintf(stderr, "health: status %d\n", resp.StatusCode)
		return 1
	}
	return 0
}
