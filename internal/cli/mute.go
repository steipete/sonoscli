package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

func newMuteCmd(flags *rootFlags) *cobra.Command {
	return &cobra.Command{
		Use:   "mute <on|off|toggle|get>",
		Short: "Get or set mute",
		Long:  "Controls RenderingControl mute on the target room.",
		Args: func(cmd *cobra.Command, args []string) error {
			if err := cobra.ExactArgs(1)(cmd, args); err != nil {
				return err
			}
			switch strings.ToLower(args[0]) {
			case "on", "off", "toggle", "get":
				return nil
			default:
				return errors.New("expected on|off|toggle|get")
			}
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			speakerIP, coordinatorIP, err := resolveRoomIPs(ctx, flags)
			if err != nil {
				return err
			}
			c := newSonosClient(speakerIP, flags.Timeout)
			action := strings.ToLower(args[0])

			data := map[string]any{"coordinatorIP": coordinatorIP, "speakerIP": speakerIP}
			if action == "get" || action == "toggle" {
				muted, err := c.GetMute(ctx)
				if err != nil {
					return err
				}
				if action == "toggle" {
					if err := c.SetMute(ctx, !muted); err != nil {
						return err
					}
					data["mute"] = !muted
					return writeOK(cmd, flags, "mute.toggle", data)
				}
				if isJSON(flags) {
					data["mute"] = muted
					return writeJSON(cmd, data)
				}
				if isTSV(flags) {
					_, _ = fmt.Fprintf(cmd.OutOrStdout(), "mute\t%v\n", muted)
					return nil
				}
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), muted)
				return nil
			}
			if err := c.SetMute(ctx, action == "on"); err != nil {
				return err
			}
			return writeOK(cmd, flags, "mute."+action, data)
		},
	}
}
