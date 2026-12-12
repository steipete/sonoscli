package cli

import (
	"errors"
	"strings"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/sonos"
	"github.com/steipete/sonoscli/internal/ytdlp"
)

func newPlayYouTubeCmd(flags *rootFlags) *cobra.Command {
	var ytDLPPath string
	var mediaFormat string
	var title string
	var radio bool

	cmd := &cobra.Command{
		Use:          "youtube <url>",
		Short:        "Play a YouTube URL via yt-dlp",
		Long:         "Resolves a YouTube URL to a temporary audio stream with yt-dlp, sets it as the current Sonos transport URI, and starts playback.",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateTarget(flags); err != nil {
				return err
			}

			sourceURL := strings.TrimSpace(args[0])
			if sourceURL == "" {
				return errors.New("youtube url is required")
			}

			stream, err := (ytdlp.Runner{Path: ytDLPPath, Format: mediaFormat}).Resolve(cmd.Context(), sourceURL)
			if err != nil {
				return err
			}

			c, err := newSourceClient(cmd.Context(), flags)
			if err != nil {
				return err
			}

			displayTitle := strings.TrimSpace(title)
			if displayTitle == "" {
				displayTitle = strings.TrimSpace(stream.Title)
			}

			uri := stream.URL
			meta := ""
			if radio {
				if displayTitle == "" {
					displayTitle = sourceURL
				}
				uri = sonos.ForceRadioURI(uri)
				meta = sonos.BuildRadioMeta(displayTitle)
			} else if displayTitle != "" {
				meta = sonos.BuildRadioMeta(displayTitle)
			}

			if err := c.SetAVTransportURI(cmd.Context(), uri, meta); err != nil {
				return err
			}
			if err := c.Play(cmd.Context()); err != nil {
				return err
			}

			return writeOK(cmd, flags, "play-youtube", map[string]any{
				"title":     displayTitle,
				"uri":       uri,
				"sourceUrl": sourceURL,
				"formatId":  stream.FormatID,
				"ext":       stream.Ext,
				"acodec":    stream.ACodec,
				"radio":     radio,
			})
		},
	}

	cmd.Flags().StringVar(&ytDLPPath, "yt-dlp", ytdlp.DefaultPath, "Path to yt-dlp")
	cmd.Flags().StringVar(&mediaFormat, "media-format", ytdlp.DefaultFormat, "yt-dlp media format selector")
	cmd.Flags().StringVar(&title, "title", "", "Optional display title (defaults to the YouTube title)")
	cmd.Flags().BoolVar(&radio, "radio", false, "Force radio-style playback for the resolved stream")
	return cmd
}
