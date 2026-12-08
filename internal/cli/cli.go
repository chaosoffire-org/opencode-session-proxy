// Package cli parses command-line flags and runs the proxy or health probe.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/chaosoffire-org/opencode-session-proxy/internal/app"
	"github.com/chaosoffire-org/opencode-session-proxy/internal/config"
)

const (
	exitSuccess = 0
	exitRuntime = 1
	exitUsage   = 2
)

// Options wires the command to the process environment and output streams.
// Zero values are safe: a missing environment lookup reports no variables,
// output is discarded, and the default logger is used.
type Options struct {
	LookupEnv func(string) (string, bool)
	Logger    *slog.Logger
	Stdout    io.Writer
	Stderr    io.Writer
}

// Execute parses args and runs the selected mode, returning a process exit
// code: 0 for success or help, 2 for configuration and usage errors, 1 for
// runtime failures, and the health probe's 0/1 result.
func Execute(ctx context.Context, args []string, opts Options) int {
	if opts.LookupEnv == nil {
		opts.LookupEnv = func(string) (string, bool) { return "", false }
	}
	if opts.Stdout == nil {
		opts.Stdout = io.Discard
	}
	if opts.Stderr == nil {
		opts.Stderr = io.Discard
	}

	cmd := newRootCommand(opts)
	cmd.SetArgs(args)
	cmd.SetOut(opts.Stdout)
	cmd.SetErr(opts.Stderr)
	if ctx != nil {
		cmd.SetContext(ctx)
	}

	err := cmd.Execute()
	if err == nil {
		return exitSuccess
	}

	var exit *exitError
	if errors.As(err, &exit) {
		return exit.code
	}

	var runtimeErr *runtimeError
	if errors.As(err, &runtimeErr) {
		logger := opts.Logger
		if logger == nil {
			logger = slog.Default()
		}
		logger.Error("fatal", "err", runtimeErr.err)
		return exitRuntime
	}

	fmt.Fprintf(opts.Stderr, "error: %v\n", err)
	return exitUsage
}

func newRootCommand(opts Options) *cobra.Command {
	values := config.BaseDefaults()
	var health bool

	cmd := &cobra.Command{
		Use:           "opencode-session-proxy",
		Short:         "Add an OpenCode session header to inference requests",
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		SilenceUsage:  true,
		CompletionOptions: cobra.CompletionOptions{
			DisableDefaultCmd: true,
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			flags := cmd.Flags()
			if health {
				addr := healthListenAddr(values.ListenAddr, flags.Changed("listen"), opts.LookupEnv)
				if code := app.HealthProbe(addr, cmd.ErrOrStderr()); code != exitSuccess {
					return &exitError{code: code}
				}
				return nil
			}

			if err := config.ApplyEnv(&values, changedFlags(flags), opts.LookupEnv); err != nil {
				return &usageError{err: err}
			}
			cfg, err := values.Validate()
			if err != nil {
				return &usageError{err: err}
			}
			if err := app.Run(cmd.Context(), cfg, opts.Logger); err != nil {
				return &runtimeError{err: err}
			}
			return nil
		},
	}

	flags := cmd.Flags()
	flags.StringVar(&values.ListenAddr, "listen", values.ListenAddr, "listen address (env LISTEN_ADDR)")
	flags.StringVar(&values.Upstream, "upstream", values.Upstream, "upstream base URL (env UPSTREAM; required)")
	flags.StringVar(&values.SessionHeader, "session-header", values.SessionHeader, "primary session header (env SESSION_HEADER)")
	flags.StringVar(&values.SessionSource, "session-source", values.SessionSource, "session source: auto or client (env SESSION_SOURCE)")
	flags.StringVar(&values.OpenCodeUserAgent, "opencode-user-agent", values.OpenCodeUserAgent, "User-Agent used when deriving a session (env OPENCODE_USER_AGENT)")
	flags.StringVar(&values.OpenCodeClient, "opencode-client", values.OpenCodeClient, "x-opencode-client value; empty disables it (env OPENCODE_CLIENT)")
	flags.StringVar(&values.SupportedUserAgents, "supported-user-agents", values.SupportedUserAgents, "comma-separated User-Agent prefixes to preserve (env SUPPORTED_USER_AGENT_PREFIXES)")
	flags.Int64Var(&values.MaxBodyBytes, "max-body-bytes", values.MaxBodyBytes, "maximum request body bytes buffered for derivation (env MAX_BODY_BYTES)")
	flags.DurationVar(&values.UpstreamResponseHeaderTimeout, "upstream-response-header-timeout", values.UpstreamResponseHeaderTimeout, "upstream response header timeout (env UPSTREAM_RESPONSE_HEADER_TIMEOUT)")
	flags.DurationVar(&values.ShutdownTimeout, "shutdown-timeout", values.ShutdownTimeout, "graceful shutdown timeout (env SHUTDOWN_TIMEOUT)")
	flags.BoolVar(&health, "health", false, "probe /-/healthz at the listen address and exit")

	return cmd
}

// healthListenAddr resolves the probe address from the flag when it was set,
// otherwise from LISTEN_ADDR, otherwise the built-in default.
func healthListenAddr(flagValue string, flagChanged bool, lookupEnv func(string) (string, bool)) string {
	if flagChanged {
		return flagValue
	}
	if lookupEnv != nil {
		if value, ok := lookupEnv("LISTEN_ADDR"); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return flagValue
}

func changedFlags(flags *pflag.FlagSet) map[string]bool {
	changed := make(map[string]bool)
	flags.Visit(func(f *pflag.Flag) {
		changed[f.Name] = true
	})
	return changed
}

type usageError struct {
	err error
}

func (e *usageError) Error() string { return e.err.Error() }
func (e *usageError) Unwrap() error { return e.err }

type runtimeError struct {
	err error
}

func (e *runtimeError) Error() string { return e.err.Error() }
func (e *runtimeError) Unwrap() error { return e.err }

type exitError struct {
	code int
}

func (e *exitError) Error() string { return fmt.Sprintf("exit status %d", e.code) }
