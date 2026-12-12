package cli

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/sonos"
)

type favoritesClient interface {
	ListFavorites(ctx context.Context, start, count int) (sonos.FavoritesPage, error)
	PlayFavorite(ctx context.Context, favorite sonos.DIDLItem) error
	PlayFavoriteFolder(ctx context.Context, folder sonos.FavoriteFolder, station int, store sonos.SMAPITokenStore) (sonos.FavoriteFolderSelection, error)
}

var newFavoritesClient = func(ctx context.Context, flags *rootFlags) (favoritesClient, error) {
	return coordinatorClient(ctx, flags)
}

func newFavoritesCmd(flags *rootFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "favorites",
		Short: "Browse and play Sonos Favorites",
		Long:  "Lists and plays Sonos Favorites (ContentDirectory FV:2).",
	}
	cmd.AddCommand(newFavoritesListCmd(flags))
	cmd.AddCommand(newFavoritesOpenCmd(flags))
	return cmd
}

func newFavoritesListCmd(flags *rootFlags) *cobra.Command {
	var start int
	var limit int

	cmd := &cobra.Command{
		Use:          "list",
		Short:        "List Sonos Favorites",
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateTarget(flags); err != nil {
				return err
			}
			c, err := newFavoritesClient(cmd.Context(), flags)
			if err != nil {
				return err
			}
			page, err := c.ListFavorites(cmd.Context(), start, limit)
			if err != nil {
				return err
			}
			if isJSON(flags) {
				return writeJSON(cmd, page)
			}
			rows := make([][]string, 0, len(page.Items))
			for _, it := range page.Items {
				title := it.Item.Title
				if title == "" {
					title = it.Item.ID
				}
				rows = append(rows, []string{strconv.Itoa(it.Position), title, it.Item.URI})
			}
			return writeTable(cmd, flags, []string{"POS", "TITLE", "URI"}, rows)
		},
	}

	cmd.Flags().IntVar(&start, "start", 0, "Starting index (0-based)")
	cmd.Flags().IntVar(&limit, "limit", 50, "Max results to return")
	return cmd
}

func newFavoritesOpenCmd(flags *rootFlags) *cobra.Command {
	var index int
	var item int

	cmd := &cobra.Command{
		Use:          "open [title]",
		Short:        "Play a Sonos Favorite by title or index",
		Long:         "Plays a Sonos Favorite by exact title match (case-insensitive) or by 1-based index from `sonos favorites list`.",
		SilenceUsage: true,
		Args:         cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateTarget(flags); err != nil {
				return err
			}
			var title string
			if len(args) == 1 {
				title = strings.TrimSpace(args[0])
			}
			if index <= 0 && title == "" {
				return errors.New("provide --index or a title")
			}
			if item < 1 {
				return errors.New("--item must be at least 1")
			}

			c, err := newFavoritesClient(cmd.Context(), flags)
			if err != nil {
				return err
			}

			if index > 0 {
				page, err := c.ListFavorites(cmd.Context(), index-1, 1)
				if err != nil {
					return err
				}
				if len(page.Items) == 0 {
					return errors.New("favorite index out of range: " + strconv.Itoa(index))
				}
				return openFavorite(cmd, flags, c, page.Items[0], item)
			}

			// Search pages until we find a matching title.
			const pageSize = 100
			start := 0
			for {
				page, err := c.ListFavorites(cmd.Context(), start, pageSize)
				if err != nil {
					return err
				}
				for _, it := range page.Items {
					if strings.EqualFold(it.Item.Title, title) {
						return openFavorite(cmd, flags, c, it, item)
					}
				}
				start += page.NumberReturned
				if page.NumberReturned == 0 || start >= page.TotalMatches {
					break
				}
			}

			return errors.New("favorite not found: " + title)
		},
	}

	cmd.Flags().IntVar(&index, "index", 0, "1-based favorite index from `sonos favorites list`")
	cmd.Flags().IntVar(&item, "item", 1, "1-based station index within a favorite folder")
	return cmd
}

func openFavorite(cmd *cobra.Command, flags *rootFlags, c favoritesClient, favorite sonos.FavoriteItem, item int) error {
	ctx := cmd.Context()
	folder, isFolder := sonos.ParseFavoriteFolder(favorite.Item)
	if !isFolder {
		if cmd.Flags().Changed("item") {
			return fmt.Errorf("--item requires a folder favorite, but %q is not a folder", favorite.Item.Title)
		}
		if err := c.PlayFavorite(ctx, favorite.Item); err != nil {
			return err
		}
		return writeOK(cmd, flags, "favorites.open", map[string]any{"favorite": favorite})
	}

	store, err := newSMAPITokenStore()
	if err != nil {
		return err
	}
	selected, err := c.PlayFavoriteFolder(ctx, folder, item, store)
	if err != nil {
		return fmt.Errorf("favorite %q: %w", favorite.Item.Title, err)
	}
	if !isJSON(flags) && !isTSV(flags) {
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "Playing %q (%d of %d in %q)\n", selected.Item.Title, item, selected.Total, favorite.Item.Title)
		return err
	}
	return writeOK(cmd, flags, "favorites.open", map[string]any{
		"favorite": favorite,
		"selected": selected.Item,
		"folder": map[string]any{
			"id":      folder.ID,
			"service": selected.Service,
			"total":   selected.Total,
		},
	})
}
