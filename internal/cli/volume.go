package cli

import (
	"fmt"
	"strconv"

	"github.com/spf13/cobra"
)

func newVolumeCmd(flags *rootFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "volume",
		Short: "Get or set volume",
		Long:  "Controls RenderingControl volume on the target room (0-100).",
	}

	cmd.AddCommand(&cobra.Command{
		Use:   "get",
		Short: "Get volume",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			speakerIP, coordinatorIP, err := resolveRoomIPs(ctx, flags)
			if err != nil {
				return err
			}
			c := newSonosClient(speakerIP, flags.Timeout)
			v, err := c.GetVolume(ctx)
			if err != nil {
				return err
			}
			if isJSON(flags) {
				return writeJSON(cmd, map[string]any{"volume": v, "coordinatorIP": coordinatorIP, "speakerIP": speakerIP})
			}
			if isTSV(flags) {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "volume\t%d\n", v)
				return nil
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), v)
			return nil
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use:   "set <0-100>",
		Short: "Set volume",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			v, err := parseVolume(args[0])
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			speakerIP, coordinatorIP, err := resolveRoomIPs(ctx, flags)
			if err != nil {
				return err
			}
			c := newSonosClient(speakerIP, flags.Timeout)
			if err := c.SetVolume(ctx, v); err != nil {
				return err
			}
			return writeOK(cmd, flags, "volume.set", map[string]any{"coordinatorIP": coordinatorIP, "speakerIP": speakerIP, "volume": v})
		},
	})

	return cmd
}

func parseVolume(value string) (int, error) {
	volume, err := strconv.Atoi(value)
	if err != nil || volume < 0 || volume > 100 {
		return 0, fmt.Errorf("volume must be an integer from 0 to 100: %q", value)
	}
	return volume, nil
}
