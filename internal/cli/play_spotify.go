package cli

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/sonos"
)

func newPlaySpotifyCmd(a *app) *cobra.Command {
	var serviceName string
	var category string
	var index int
	var enqueueOnly bool
	var titleOverride string

	cmd := &cobra.Command{
		Use:   `spotify <query>`,
		Short: "Search Spotify via Sonos and play the top result",
		Long:  "Uses Sonos SMAPI search (no Spotify Web API credentials) to find Spotify content, then enqueues and plays it on the target room's coordinator.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			if err := a.validateTarget(); err != nil {
				return err
			}

			query := strings.TrimSpace(args[0])
			if query == "" {
				return errors.New("query is required")
			}
			if strings.TrimSpace(category) == "" {
				category = "tracks"
			}
			if index < 0 {
				return errors.New("--index must be >= 0")
			}

			sm, err := a.smapi(ctx, serviceName)
			if err != nil {
				return err
			}
			res, err := sm.Search(ctx, category, query, 0, 25)
			if err != nil {
				return err
			}

			items := slices.Concat(res.MediaMetadata, res.MediaCollection)
			i, err := resultIndex(index, len(items), 0)
			if err != nil {
				return err
			}
			item := items[i]
			ref := strings.TrimSpace(item.ID)
			if _, ok := sonos.ParseSpotifyRef(ref); !ok {
				return fmt.Errorf("result is not a playable Spotify ref: %q", ref)
			}

			title := cmp.Or(strings.TrimSpace(titleOverride), strings.TrimSpace(item.Title))
			enq := a.newClient(sm.coordinatorIP, a.flags.Timeout)
			pos, err := enq.EnqueueSpotify(ctx, ref, sonos.EnqueueOptions{
				Title:   title,
				PlayNow: !enqueueOnly,
			})
			if err != nil {
				return err
			}

			if a.isJSON() {
				return writeJSON(cmd, map[string]any{
					"service": map[string]any{
						"name": sm.Service.Name,
						"id":   sm.Service.ID,
						"auth": sm.Service.Auth,
					},
					"speakerIP":      sm.speakerIP,
					"coordinatorIP":  sm.coordinatorIP,
					"category":       category,
					"query":          query,
					"index":          index,
					"selected":       item,
					"enqueuedPos":    pos,
					"enqueueOnly":    enqueueOnly,
					"titleEffective": title,
				})
			}

			return nil
		},
	}

	cmd.Flags().StringVar(&serviceName, "service", "Spotify", "Music service name (as shown in `sonos smapi services`)")
	cmd.Flags().StringVar(&category, "category", "tracks", "SMAPI search category (try: tracks, albums, playlists)")
	cmd.Flags().IntVar(&index, "index", 0, "Result index to play (0-based)")
	cmd.Flags().BoolVar(&enqueueOnly, "enqueue", false, "Only enqueue (do not start playback)")
	cmd.Flags().StringVar(&titleOverride, "title", "", "Optional title override for the queued item")

	return cmd
}
