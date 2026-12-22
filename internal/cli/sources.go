package cli

import (
	"errors"
	"strings"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/sonos"
)

func newPlayURICmd(a *app) *cobra.Command {
	var title string
	var radio bool

	cmd := &cobra.Command{
		Use:   "play-uri <uri>",
		Short: "Play an arbitrary URI",
		Long:  "Sets the current transport URI and starts playback. Use --radio to force Sonos radio-style playback controls for http/https streams.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			uri := strings.TrimSpace(args[0])
			if uri == "" {
				return errors.New("uri is required")
			}

			c, err := a.coordinatorClient(cmd.Context())
			if err != nil {
				return err
			}

			meta := ""
			if radio {
				if title == "" {
					title = uri
				}
				uri = sonos.ForceRadioURI(uri)
				meta = sonos.BuildRadioMeta(title)
			} else if strings.TrimSpace(title) != "" {
				meta = sonos.BuildRadioMeta(title)
			}

			if err := c.PlayURI(cmd.Context(), uri, meta); err != nil {
				return err
			}
			return a.writeOK(cmd, "play-uri", map[string]any{"uri": uri, "radio": radio})
		},
	}

	cmd.Flags().StringVar(&title, "title", "", "Optional display title (used as radio metadata)")
	cmd.Flags().BoolVar(&radio, "radio", false, "Force radio-style playback for http/https streams")
	return cmd
}

func newLineInCmd(a *app) *cobra.Command {
	var from string

	cmd := &cobra.Command{
		Use:   "linein",
		Short: "Switch playback to line-in",
		Long:  "Plays line-in from a source speaker on the target speaker/group.",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			source := strings.TrimSpace(from)
			top, err := a.targetTopology(ctx, a.flags.Name, source)
			if err != nil {
				return err
			}
			target, err := top.FindRoom(a.target())
			if err != nil {
				return err
			}
			mem := target
			if source != "" {
				mem, err = top.FindRoom(source)
				if err != nil {
					return err
				}
			}
			if mem.UUID == "" {
				return errors.New("line-in source has no UUID in topology")
			}

			c := a.newClient(coordinatorFor(top, target.IP), a.flags.Timeout)
			uri := "x-rincon-stream:" + mem.UUID
			if err := c.PlayURI(cmd.Context(), uri, ""); err != nil {
				return err
			}
			return a.writeOK(cmd, "linein", map[string]any{"from": mem, "uri": uri})
		},
	}

	cmd.Flags().StringVar(&from, "from", "", "Source speaker name or IP that has line-in (defaults to target)")
	return cmd
}

func newTVCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "tv",
		Short: "Switch playback to TV input",
		Long:  "Switches the target speaker/group to TV input (soundbar/home theater).",
		RunE: func(cmd *cobra.Command, args []string) error {
			top, err := a.targetTopology(cmd.Context(), a.flags.Name)
			if err != nil {
				return err
			}
			mem, err := top.FindRoom(a.target())
			if err != nil {
				return err
			}
			if mem.UUID == "" {
				return errors.New("target has no UUID in topology")
			}

			c := a.newClient(coordinatorFor(top, mem.IP), a.flags.Timeout)
			uri := "x-sonos-htastream:" + mem.UUID + ":spdif"
			if err := c.PlayURI(cmd.Context(), uri, ""); err != nil {
				return err
			}
			return a.writeOK(cmd, "tv", map[string]any{"target": mem, "uri": uri})
		},
	}
	return cmd
}
