package cli

import (
	"context"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/sonos"
)

func newPlayCmd(a *app) *cobra.Command {
	cmd := newTransportCmd(a, "play", "Resume playback",
		"Sends AVTransport.Play to the group coordinator.", (*sonos.Client).Play)

	cmd.AddCommand(newPlaySpotifyCmd(a))
	cmd.AddCommand(newPlayYouTubeCmd(a))
	return cmd
}

func newPauseCmd(a *app) *cobra.Command {
	return newTransportCmd(a, "pause", "Pause playback",
		"Sends AVTransport.Pause to the group coordinator.", (*sonos.Client).Pause)
}

func newStopCmd(a *app) *cobra.Command {
	return newTransportCmd(a, "stop", "Stop playback",
		"Sends AVTransport.Stop to the group coordinator. Some sources (e.g. TV input) do not support stop, in which case this becomes a no-op.", (*sonos.Client).StopOrNoop)
}

func newNextCmd(a *app) *cobra.Command {
	return newTransportCmd(a, "next", "Skip to next track",
		"Sends AVTransport.Next to the group coordinator.", (*sonos.Client).Next)
}

func newPrevCmd(a *app) *cobra.Command {
	return newTransportCmd(a, "prev", "Go to previous track",
		"Sends AVTransport.Previous to the group coordinator. If the source rejects previous (common for some streams), it restarts the current track.", (*sonos.Client).PreviousOrRestart)
}

func newTransportCmd(a *app, use, short, long string, run func(*sonos.Client, context.Context) error) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		Long:  long,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := a.coordinatorClient(ctx)
			if err != nil {
				return err
			}
			if err := run(c, ctx); err != nil {
				return err
			}
			return a.writeOK(cmd, use, map[string]any{"coordinatorIP": c.IP})
		},
	}
}
