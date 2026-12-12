package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/jsonfile"
	"github.com/steipete/sonoscli/internal/streamproxy"
)

func newStreamDaemonCmd(flags *rootFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:    "stream-daemon",
		Short:  "Manage the sonoscli stream proxy daemon",
		Hidden: true,
	}
	cmd.AddCommand(newStreamDaemonServeCmd(flags))
	return cmd
}

func newStreamDaemonServeCmd(flags *rootFlags) *cobra.Command {
	var configPath string
	cmd := &cobra.Command{
		Use:          "serve",
		Short:        "Run a stream proxy server",
		Hidden:       true,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if configPath == "" {
				return errors.New("--config is required")
			}
			var cfg streamproxy.ServerConfig
			if err := jsonfile.Read(configPath, &cfg, 0); err != nil {
				return err
			}

			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			serveCtx, cancel := streamDaemonContext(ctx, os.Stdin)
			defer cancel()
			return streamproxy.NewServer(cfg).Serve(serveCtx)
		},
	}
	cmd.Flags().StringVar(&configPath, "config", "", "Path to stream proxy config JSON")
	return cmd
}

func streamDaemonContext(parent context.Context, control io.Reader) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(parent)
	go func() {
		var request [1]byte
		// EOF is the normal foreground exit after a successful handoff.
		if n, _ := control.Read(request[:]); n > 0 {
			cancel()
		}
	}()
	return ctx, cancel
}
