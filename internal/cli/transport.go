package cli

import (
	"context"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/sonos"
)

func newPlayCmd(flags *rootFlags) *cobra.Command {
	cmd := newTransportCmd(flags, "play", "Resume playback",
		"Sends AVTransport.Play to the group coordinator.", (*sonos.Client).Play)

	cmd.AddCommand(newPlaySpotifyCmd(flags))
	cmd.AddCommand(newPlayYouTubeCmd(flags))
	return cmd
}

func newPauseCmd(flags *rootFlags) *cobra.Command {
	return newTransportCmd(flags, "pause", "Pause playback",
		"Sends AVTransport.Pause to the group coordinator.", (*sonos.Client).Pause)
}

func newStopCmd(flags *rootFlags) *cobra.Command {
	return newTransportCmd(flags, "stop", "Stop playback",
		"Sends AVTransport.Stop to the group coordinator. Some sources (e.g. TV input) do not support stop, in which case this becomes a no-op.", (*sonos.Client).StopOrNoop)
}

func newNextCmd(flags *rootFlags) *cobra.Command {
	return newTransportCmd(flags, "next", "Skip to next track",
		"Sends AVTransport.Next to the group coordinator.", (*sonos.Client).Next)
}

func newPrevCmd(flags *rootFlags) *cobra.Command {
	return newTransportCmd(flags, "prev", "Go to previous track",
		"Sends AVTransport.Previous to the group coordinator. If the source rejects previous (common for some streams), it restarts the current track.", (*sonos.Client).PreviousOrRestart)
}

func newTransportCmd(flags *rootFlags, use, short, long string, run func(*sonos.Client, context.Context) error) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		Long:  long,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := coordinatorClient(ctx, flags)
			if err != nil {
				return err
			}
			if err := run(c, ctx); err != nil {
				return err
			}
			return writeOK(cmd, flags, use, map[string]any{"coordinatorIP": c.IP})
		},
	}
}
