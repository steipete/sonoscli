package cli

import (
	"errors"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/jsonfile"
	"github.com/steipete/sonoscli/internal/streamproxy"
)

func newStreamDaemonCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:    "stream-daemon",
		Short:  "Manage the sonoscli stream proxy daemon",
		Hidden: true,
	}
	cmd.AddCommand(newStreamDaemonServeCmd())
	return cmd
}

func newStreamDaemonServeCmd() *cobra.Command {
	var configPath string
	cmd := &cobra.Command{
		Use:    "serve",
		Short:  "Run a stream proxy server",
		Hidden: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if configPath == "" {
				return errors.New("--config is required")
			}
			var cfg streamproxy.ServerConfig
			if err := jsonfile.Read(configPath, &cfg); err != nil {
				return err
			}

			return streamproxy.NewServer(cfg).Serve(cmd.Context())
		},
	}
	cmd.Flags().StringVar(&configPath, "config", "", "Path to stream proxy config JSON")
	return cmd
}
