package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/appconfig"
)

func newConfigCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Manage local CLI defaults",
		Long:  "Stores small, local defaults in sonoscli/config.json under your user config directory. Use sonos config path to see the full path.",
	}

	path := appconfig.NewStore(a.configDir).Path()
	cmd.AddCommand(&cobra.Command{
		Use:   "path",
		Short: "Print the config file path",
		RunE: func(cmd *cobra.Command, args []string) error {
			if a.isJSON() {
				return writeJSON(cmd, map[string]any{"path": path})
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), path)
			return nil
		},
	})
	cmd.AddCommand(
		&cobra.Command{Use: "get [key]", Short: "Get current config (or one key)", Args: cobra.MaximumNArgs(1), RunE: a.config},
		&cobra.Command{Use: "set <key> <value>", Short: "Set a config key", Args: cobra.ExactArgs(2), RunE: a.config},
		&cobra.Command{Use: "unset <key>", Short: "Unset a config key", Args: cobra.ExactArgs(1), RunE: a.config},
	)
	return cmd
}

func (a *app) config(cmd *cobra.Command, args []string) error {
	store := appconfig.NewStore(a.configDir)
	cfg, err := store.Load()
	if err != nil {
		return err
	}
	if len(args) == 0 {
		if a.isJSON() {
			return writeJSON(cmd, cfg)
		}
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "defaultRoom=%s\ndefaultTimeout=%s\nformat=%s\n", cfg.DefaultRoom, cfg.DefaultTimeout, cfg.Format)
		return nil
	}
	key := strings.TrimSpace(args[0])
	field := map[string]*string{
		"defaultRoom":     &cfg.DefaultRoom,
		"default_room":    &cfg.DefaultRoom,
		"defaultTimeout":  &cfg.DefaultTimeout,
		"default_timeout": &cfg.DefaultTimeout,
		"format":          &cfg.Format,
	}[key]
	if field == nil {
		return errors.New("unknown key: " + key)
	}
	if cmd.Name() == "get" {
		if a.isJSON() {
			return writeJSON(cmd, map[string]any{key: *field})
		}
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s=%s\n", key, *field)
		return nil
	}
	data := map[string]any{"key": key}
	if cmd.Name() == "set" {
		*field = args[1]
		data["value"] = *field
		normalized := cfg.Normalize()
		value := strings.TrimSpace(*field)
		switch {
		case field == &cfg.DefaultRoom && normalized.DefaultRoom == "":
			return fmt.Errorf("%s requires a room name (use config unset %s to clear it)", key, key)
		case field == &cfg.DefaultTimeout && normalized.DefaultTimeout == "":
			return errors.New("invalid defaultTimeout (expected positive duration like 15s): " + *field)
		case field == &cfg.Format && value != "" && strings.ToLower(value) != normalized.Format:
			return errors.New("invalid format (expected plain|json|tsv): " + value)
		}
	} else {
		*field = ""
	}
	if err := store.Save(cfg); err != nil {
		return err
	}
	return a.writeOK(cmd, "config."+cmd.Name(), data)
}
