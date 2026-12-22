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

func newFavoritesCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "favorites",
		Short: "Browse and play Sonos Favorites",
		Long:  "Lists and plays Sonos Favorites (ContentDirectory FV:2).",
	}
	cmd.AddCommand(newFavoritesListCmd(a))
	cmd.AddCommand(newFavoritesOpenCmd(a))
	return cmd
}

func newFavoritesListCmd(a *app) *cobra.Command {
	var start int
	var limit int

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List Sonos Favorites",
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.coordinatorClient(cmd.Context())
			if err != nil {
				return err
			}
			page, err := c.ListFavorites(cmd.Context(), start, limit)
			if err != nil {
				return err
			}
			return a.writeContentPage(cmd, page)
		},
	}

	cmd.Flags().IntVar(&start, "start", 0, "Starting index (0-based)")
	cmd.Flags().IntVar(&limit, "limit", 50, "Max results to return")
	return cmd
}

func newFavoritesOpenCmd(a *app) *cobra.Command {
	var index int
	var item int

	cmd := &cobra.Command{
		Use:   "open [title]",
		Short: "Play a Sonos Favorite by title or index",
		Long:  "Plays a Sonos Favorite by exact title match (case-insensitive) or by 1-based index from `sonos favorites list`.",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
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

			c, err := a.coordinatorClient(cmd.Context())
			if err != nil {
				return err
			}

			favorite, err := findFavorite(cmd.Context(), c, index, title)
			if err != nil {
				return err
			}
			return a.openFavorite(cmd, c, favorite, item)
		},
	}

	cmd.Flags().IntVar(&index, "index", 0, "1-based favorite index from `sonos favorites list`")
	cmd.Flags().IntVar(&item, "item", 1, "1-based station index within a favorite folder")
	return cmd
}

func (a *app) openFavorite(cmd *cobra.Command, c *sonos.Client, favorite sonos.ContentItem, item int) error {
	ctx := cmd.Context()
	folder, isFolder := sonos.ParseFavoriteFolder(favorite.Item)
	if !isFolder {
		if cmd.Flags().Changed("item") {
			return fmt.Errorf("--item requires a folder favorite, but %q is not a folder", favorite.Item.Title)
		}
		if err := c.PlayFavorite(ctx, favorite.Item); err != nil {
			return err
		}
		return a.writeOK(cmd, "favorites.open", map[string]any{"favorite": favorite})
	}

	store := sonos.NewSMAPITokenStore(a.configDir)
	selected, err := c.PlayFavoriteFolder(ctx, folder, item, store)
	if err != nil {
		return fmt.Errorf("favorite %q: %w", favorite.Item.Title, err)
	}
	if !a.isJSON() && !a.isTSV() {
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "Playing %q (%d of %d in %q)\n", selected.Item.Title, item, selected.Total, favorite.Item.Title)
		return err
	}
	return a.writeOK(cmd, "favorites.open", map[string]any{
		"favorite": favorite,
		"selected": selected.Item,
		"folder": map[string]any{
			"id":      folder.ID,
			"service": selected.Service,
			"total":   selected.Total,
		},
	})
}

func findFavorite(ctx context.Context, c *sonos.Client, index int, title string) (sonos.ContentItem, error) {
	if index > 0 {
		page, err := c.ListFavorites(ctx, index-1, 1)
		if err != nil {
			return sonos.ContentItem{}, err
		}
		if len(page.Items) == 0 {
			return sonos.ContentItem{}, errors.New("favorite index out of range: " + strconv.Itoa(index))
		}
		return page.Items[0], nil
	}

	// Search pages until we find a matching title.
	const pageSize = 100
	start := 0
	for {
		page, err := c.ListFavorites(ctx, start, pageSize)
		if err != nil {
			return sonos.ContentItem{}, err
		}
		for _, it := range page.Items {
			if strings.EqualFold(it.Item.Title, title) {
				return it, nil
			}
		}
		start += page.NumberReturned
		if page.NumberReturned == 0 || start >= page.TotalMatches {
			break
		}
	}

	return sonos.ContentItem{}, errors.New("favorite not found: " + title)
}
