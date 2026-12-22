package cli

import (
	"cmp"
	"context"
	"errors"
	"strconv"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/sonos"
)

func newQueueCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "queue",
		Short: "Manage the playback queue",
	}
	cmd.AddCommand(newQueueListCmd(a))
	cmd.AddCommand(newQueueClearCmd(a))
	cmd.AddCommand(
		queuePositionCmd(a, "play", "Play a queue entry (1-based)", (*sonos.Client).PlayQueuePosition),
		queuePositionCmd(a, "remove", "Remove a queue entry (1-based)", (*sonos.Client).RemoveQueuePosition),
	)
	return cmd
}

func newQueueListCmd(a *app) *cobra.Command {
	var start int
	var limit int

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List queue entries",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := a.coordinatorClient(ctx)
			if err != nil {
				return err
			}

			page, err := c.ListQueue(ctx, start, limit)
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

func newQueueClearCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "clear",
		Short: "Clear the queue",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := a.coordinatorClient(ctx)
			if err != nil {
				return err
			}
			if err := c.ClearQueue(ctx); err != nil {
				return err
			}
			return a.writeOK(cmd, "queue.clear", nil)
		},
	}
	return cmd
}

func queuePositionCmd(a *app, action, short string, run func(*sonos.Client, context.Context, int) error) *cobra.Command {
	return &cobra.Command{
		Use:   action + " <pos>",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			pos, err := strconv.Atoi(args[0])
			if err != nil {
				return errors.New("pos must be an integer (1-based)")
			}
			ctx := cmd.Context()
			c, err := a.coordinatorClient(ctx)
			if err != nil {
				return err
			}
			if err := run(c, ctx, pos); err != nil {
				return err
			}
			return a.writeOK(cmd, "queue."+action, map[string]any{"pos": pos})
		},
	}
}

func (a *app) writeContentPage(cmd *cobra.Command, page sonos.ContentPage) error {
	if a.isJSON() {
		return writeJSON(cmd, page)
	}
	rows := make([][]string, 0, len(page.Items))
	for _, entry := range page.Items {
		item := entry.Item
		rows = append(rows, []string{strconv.Itoa(entry.Position), cmp.Or(item.Title, item.ID), item.URI})
	}
	return a.writeTable(cmd, []string{"POS", "TITLE", "URI"}, rows)
}
