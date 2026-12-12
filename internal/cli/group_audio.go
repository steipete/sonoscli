package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/spf13/cobra"
)

type groupAudioClient interface {
	GetGroupVolume(ctx context.Context) (int, error)
	SetGroupVolume(ctx context.Context, volume int) error
	GetGroupMute(ctx context.Context) (bool, error)
	SetGroupMute(ctx context.Context, mute bool) error
}

var newGroupAudioClient = func(ctx context.Context, flags *rootFlags) (groupAudioClient, error) {
	return coordinatorClient(ctx, flags)
}

func newGroupVolumeCmd(flags *rootFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "volume",
		Short: "Get or set group volume",
		Long:  "Controls GroupRenderingControl group volume on the group coordinator (0-100).",
	}

	cmd.AddCommand(&cobra.Command{
		Use:          "get",
		Short:        "Get group volume",
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateTarget(flags); err != nil {
				return err
			}
			c, err := newGroupAudioClient(cmd.Context(), flags)
			if err != nil {
				return err
			}
			v, err := c.GetGroupVolume(cmd.Context())
			if err != nil {
				return err
			}
			if isJSON(flags) {
				return writeJSON(cmd, map[string]int{"volume": v})
			}
			if isTSV(flags) {
				_, err := fmt.Fprintf(cmd.OutOrStdout(), "volume\t%d\n", v)
				return err
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), v)
			return nil
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use:          "set <0-100>",
		Short:        "Set group volume",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			v, err := parseVolume(args[0])
			if err != nil {
				return err
			}
			if err := validateTarget(flags); err != nil {
				return err
			}
			c, err := newGroupAudioClient(cmd.Context(), flags)
			if err != nil {
				return err
			}
			if err := c.SetGroupVolume(cmd.Context(), v); err != nil {
				return err
			}
			return writeOK(cmd, flags, "group.volume.set", map[string]any{"volume": v})
		},
	})

	return cmd
}

func newGroupMuteCmd(flags *rootFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mute",
		Short: "Get or set group mute",
		Long:  "Controls GroupRenderingControl group mute on the group coordinator.",
	}

	cmd.AddCommand(&cobra.Command{
		Use:          "get",
		Short:        "Get group mute",
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateTarget(flags); err != nil {
				return err
			}
			c, err := newGroupAudioClient(cmd.Context(), flags)
			if err != nil {
				return err
			}
			m, err := c.GetGroupMute(cmd.Context())
			if err != nil {
				return err
			}
			if isJSON(flags) {
				return writeJSON(cmd, map[string]bool{"mute": m})
			}
			if isTSV(flags) {
				_, err := fmt.Fprintf(cmd.OutOrStdout(), "mute\t%t\n", m)
				return err
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), m)
			return nil
		},
	})

	cmd.AddCommand(
		newGroupMuteActionCmd(flags, "on", "Mute the whole group", true),
		newGroupMuteActionCmd(flags, "off", "Unmute the whole group", false),
	)

	cmd.AddCommand(&cobra.Command{
		Use:          "toggle",
		Short:        "Toggle group mute",
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateTarget(flags); err != nil {
				return err
			}
			c, err := newGroupAudioClient(cmd.Context(), flags)
			if err != nil {
				return err
			}
			m, err := c.GetGroupMute(cmd.Context())
			if err != nil {
				return err
			}
			if err := c.SetGroupMute(cmd.Context(), !m); err != nil {
				return err
			}
			return writeOK(cmd, flags, "group.mute.toggle", map[string]any{"mute": !m})
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use:          "set <on|off|true|false|1|0>",
		Short:        "Set group mute",
		Args:         cobra.ExactArgs(1),
		Hidden:       true,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateTarget(flags); err != nil {
				return err
			}
			val := args[0]
			var mute bool
			switch val {
			case "on", "true", "1":
				mute = true
			case "off", "false", "0":
				mute = false
			default:
				return errors.New("invalid value: " + val)
			}
			c, err := newGroupAudioClient(cmd.Context(), flags)
			if err != nil {
				return err
			}
			if err := c.SetGroupMute(cmd.Context(), mute); err != nil {
				return err
			}
			return writeOK(cmd, flags, "group.mute.set", map[string]any{"mute": mute})
		},
	})

	return cmd
}

func newGroupMuteActionCmd(flags *rootFlags, use, short string, mute bool) *cobra.Command {
	return &cobra.Command{
		Use:          use,
		Short:        short,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateTarget(flags); err != nil {
				return err
			}
			c, err := newGroupAudioClient(cmd.Context(), flags)
			if err != nil {
				return err
			}
			if err := c.SetGroupMute(cmd.Context(), mute); err != nil {
				return err
			}
			return writeOK(cmd, flags, "group.mute."+use, map[string]any{"mute": mute})
		},
	}
}
