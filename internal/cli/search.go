package cli

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/sonos"
	"github.com/steipete/sonoscli/internal/spotify"
)

func (a *app) spotify(clientID, clientSecret string) (*spotify.Client, error) {
	clientID, clientSecret = strings.TrimSpace(clientID), strings.TrimSpace(clientSecret)
	if clientID != "" && clientSecret != "" {
		return spotify.New(clientID, clientSecret, a.spotifyHTTP), nil
	}
	return spotify.NewFromEnv(a.spotifyHTTP)
}

func newSearchCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "search",
		Short: "Search for Spotify items",
	}
	cmd.AddCommand(newSearchSpotifyCmd(a))
	return cmd
}

func newSearchSpotifyCmd(a *app) *cobra.Command {
	var (
		typ          string
		limit        int
		market       string
		clientID     string
		clientSecret string
		selection    resultSelection
	)

	cmd := &cobra.Command{
		Use:   "spotify <query>",
		Short: "Search Spotify and print playable URIs",
		Long: "Searches Spotify via the Spotify Web API (client credentials). " +
			"Requires SPOTIFY_CLIENT_ID and SPOTIFY_CLIENT_SECRET (or --client-id/--client-secret). " +
			"Prints Spotify URIs you can pass to `sonos open` / `sonos enqueue`.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := selection.validate(a.flags.IP != "" || a.flags.Name != ""); err != nil {
				return err
			}
			query := strings.TrimSpace(strings.Join(args, " "))
			st, err := spotify.ParseSearchType(typ)
			if err != nil {
				return err
			}

			sp, err := a.spotify(clientID, clientSecret)
			if err != nil {
				return err
			}

			results, err := sp.Search(cmd.Context(), query, st, limit, market)
			if err != nil {
				return err
			}
			return a.spotifyResults(cmd, query, st, results, selection)
		},
	}

	cmd.Flags().StringVar(&typ, "type", "track", "Result type: track|album|playlist|show|episode")
	cmd.Flags().IntVar(&limit, "limit", 10, "Max results (1-50)")
	cmd.Flags().StringVar(&market, "market", "", "Optional market (e.g. US); leave empty for global catalog")
	cmd.Flags().StringVar(&clientID, "client-id", "", "Spotify Web API client id (or set SPOTIFY_CLIENT_ID)")
	cmd.Flags().StringVar(&clientSecret, "client-secret", "", "Spotify Web API client secret (or set SPOTIFY_CLIENT_SECRET)")
	selection.bind(cmd, "Which search result to use with --open/--enqueue (1-based)")

	return cmd
}

func (a *app) enqueueResult(ctx context.Context, ref string, open bool) error {
	c, err := a.coordinatorClient(ctx)
	if err != nil {
		return err
	}
	_, ok := sonos.ParseSpotifyRef(ref)
	if !ok {
		return errors.New("selected result is not a supported Spotify ref: " + ref)
	}

	_, err = c.EnqueueSpotify(ctx, ref, sonos.EnqueueOptions{
		PlayNow: open,
	})
	return err
}

func (a *app) spotifyResults(cmd *cobra.Command, query string, st spotify.SearchType, results []spotify.Result, selection resultSelection) error {
	pos, err := selection.position(len(results))
	if err != nil {
		return err
	}
	if selection.open || selection.enqueue {
		selected := results[pos]
		if err := a.enqueueResult(cmd.Context(), selected.URI, selection.open); err != nil {
			return err
		}
		if a.isJSON() {
			return writeJSON(cmd, map[string]any{
				"query":    query,
				"type":     st,
				"results":  results,
				"selected": selected,
				"action": map[string]any{
					"enqueue": true,
					"playNow": selection.open,
				},
			})
		}
	}
	if a.isJSON() {
		return writeJSON(cmd, results)
	}

	rows := make([][]string, 0, len(results))
	for i, r := range results {
		rows = append(rows, []string{strconv.Itoa(i + 1), string(r.Type), r.Title, r.Subtitle, r.URI})
	}
	return a.writeTable(cmd, []string{"INDEX", "TYPE", "TITLE", "DETAILS", "URI"}, rows)
}
