package cli

import (
	"errors"
	"strings"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/streamproxy"
	"github.com/steipete/sonoscli/internal/ytdlp"
)

func newPlayYouTubeCmd(flags *rootFlags) *cobra.Command {
	opts := singleStreamOptions{resolverMode: "yt-dlp", bitrate: streamproxy.DefaultBitrate}

	cmd := &cobra.Command{
		Use:          "youtube <url>",
		Short:        "Play a YouTube video through the local stream proxy",
		Long:         "A shortcut for play-url that plays one YouTube video using yt-dlp and ffmpeg.",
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

			return runSingleStream(cmd, flags, sourceURL, "play-youtube", opts)
		},
	}

	cmd.Flags().StringVar(&opts.ytDLPPath, "yt-dlp", ytdlp.DefaultPath, "Path to yt-dlp")
	cmd.Flags().StringVar(&opts.ffmpegPath, "ffmpeg", streamproxy.DefaultFFmpegPath, "Path to ffmpeg")
	cmd.Flags().StringVar(&opts.mediaFormat, "media-format", ytdlp.DefaultFormat, "yt-dlp media format selector")
	cmd.Flags().StringVar(&opts.title, "title", "", "Optional display title (defaults to the YouTube title)")
	cmd.Flags().Bool("radio", false, "Play in radio mode")
	_ = cmd.Flags().MarkDeprecated("radio", "the local proxy already plays as a radio stream")
	// Cobra's default flag writer forwards deprecation warnings to stdout.
	cmd.Flags().SetOutput(commandErrorWriter{cmd})
	return cmd
}

type commandErrorWriter struct{ cmd *cobra.Command }

func (w commandErrorWriter) Write(p []byte) (int, error) {
	return w.cmd.ErrOrStderr().Write(p)
}
