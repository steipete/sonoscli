package cli

import (
	"errors"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/sonos"
)

func newOpenCmd(flags *rootFlags) *cobra.Command {
	return newSpotifyQueueCmd(flags, "open", "Enqueue a Spotify item and start playback",
		"Adds a Spotify item to the Sonos queue using AVTransport.AddURIToQueue, then starts playback on the coordinator.")
}

func newEnqueueCmd(flags *rootFlags) *cobra.Command {
	return newSpotifyQueueCmd(flags, "enqueue", "Enqueue a Spotify item (does not start playback)",
		"Adds a Spotify item to the Sonos queue using AVTransport.AddURIToQueue (no Play).")
}

func newSpotifyQueueCmd(flags *rootFlags, action, short, long string) *cobra.Command {
	var opts sonos.EnqueueOptions
	opts.PlayNow = action == "open"
	cmd := &cobra.Command{
		Use:   action + " <spotify-uri-or-link>",
		Short: short,
		Long:  long,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := coordinatorClient(ctx, flags)
			if err != nil {
				return err
			}
			ref := args[0]
			_, ok := sonos.ParseSpotifyRef(ref)
			if !ok {
				return errors.New("currently only Spotify refs are supported by `" + action + "`")
			}
			pos, err := c.EnqueueSpotify(ctx, ref, opts)
			if err != nil {
				return err
			}
			return writeOK(cmd, flags, action, map[string]any{"coordinatorIP": c.IP, "pos": pos})
		},
	}

	cmd.Flags().StringVar(&opts.Title, "title", "", "Optional display title for the queued item")
	cmd.Flags().BoolVar(&opts.AsNext, "next", false, "Enqueue as next (shuffle mode only)")
	return cmd
}
