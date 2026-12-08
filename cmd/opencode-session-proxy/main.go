// Command opencode-session-proxy runs a transparent session-header proxy for
// OpenCode's inference gateway.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/chaosoffire-org/opencode-session-proxy/internal/cli"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	os.Exit(cli.Execute(ctx, os.Args[1:], cli.Options{
		LookupEnv: os.LookupEnv,
		Logger:    logger,
		Stdout:    os.Stdout,
		Stderr:    os.Stderr,
	}))
}
