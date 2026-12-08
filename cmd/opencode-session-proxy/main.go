// Command opencode-session-proxy runs a transparent session-header proxy for
// OpenCode's inference gateway.
package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/chaosoffire-org/opencode-session-proxy/internal/app"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	if app.WantsHealthProbe(os.Args[1:]) {
		os.Exit(app.HealthProbe(os.Args[1:], os.LookupEnv, os.Stderr))
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := app.Run(ctx, os.Args[1:], os.LookupEnv, logger); err != nil {
		logger.Error("fatal", "err", err)
		var configErr *app.ConfigError
		if errors.As(err, &configErr) {
			os.Exit(2)
		}
		os.Exit(1)
	}
}
