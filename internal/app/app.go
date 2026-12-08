// Package app owns the process lifecycle: listener, server timeouts, signals
// through a caller-provided context, graceful shutdown, and the health-probe
// binary mode.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/chaosoffire-org/opencode-session-proxy/internal/config"
	"github.com/chaosoffire-org/opencode-session-proxy/internal/proxy"
)

// Run binds the listener for an already validated configuration, serves until
// ctx is canceled, and shuts down gracefully.
func Run(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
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

// HealthProbe probes GET /-/healthz at the resolved listen address and returns
// a process exit code. It needs only the listen address, not UPSTREAM or any
// credential.
func HealthProbe(addr string, stderr io.Writer) int {
	if stderr == nil {
		stderr = io.Discard
	}
	addr = strings.TrimSpace(addr)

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
