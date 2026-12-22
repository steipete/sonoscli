package cli

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/sonos"
	"github.com/steipete/sonoscli/internal/streamproxy"
	"github.com/steipete/sonoscli/internal/ytdlp"
)

func newPlayURLCmd(a *app) *cobra.Command {
	var opts streamOptions
	var playlistMode bool
	var noPlaylist bool

	cmd := &cobra.Command{
		Use:   "play-url <url>",
		Short: "Play a URL through a Sonos-safe local stream proxy",
		Long:  "Resolves common media pages with yt-dlp when useful, starts a short-lived local MP3 proxy, points Sonos at it, and exits the proxy when playback ends or goes idle.\n\nUnambiguous YouTube / YouTube Music playlist URLs (`?list=…` with no video id) are auto-detected and every track is enqueued. Use --playlist or --no-playlist to override the detection on ambiguous watch+playlist URLs.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.validateTarget(); err != nil {
				return err
			}
			rawURL := strings.TrimSpace(args[0])
			if rawURL == "" {
				return errors.New("url is required")
			}

			if playlistMode && noPlaylist {
				return errors.New("--playlist and --no-playlist are mutually exclusive")
			}
			runAsPlaylist := playlistMode || (!noPlaylist && looksLikePlaylistURL(rawURL))
			if runAsPlaylist {
				return a.runPlayURLPlaylist(cmd, rawURL, opts)
			}

			return a.runSingleStream(cmd, rawURL, "play-url", opts)
		},
	}

	cmd.Flags().StringVar(&opts.resolverMode, "resolver", "auto", "Resolver mode: auto|direct|yt-dlp")
	cmd.Flags().StringVar(&opts.ytDLPPath, "yt-dlp", ytdlp.DefaultPath, "Path to yt-dlp")
	cmd.Flags().StringVar(&opts.ffmpegPath, "ffmpeg", streamproxy.DefaultFFmpegPath, "Path to ffmpeg")
	cmd.Flags().StringVar(&opts.mediaFormat, "media-format", ytdlp.DefaultFormat, "yt-dlp media format selector")
	cmd.Flags().StringVar(&opts.title, "title", "", "Override display title")
	cmd.Flags().StringVar(&opts.provider, "provider", "", "Override provider/source label")
	cmd.Flags().StringVar(&opts.bitrate, "bitrate", streamproxy.DefaultBitrate, "MP3 proxy bitrate")
	cmd.Flags().BoolVar(&playlistMode, "playlist", false, "Force playlist mode (enumerate every track and enqueue)")
	cmd.Flags().BoolVar(&noPlaylist, "no-playlist", false, "Force single-track mode for playlist URLs")
	cmd.Flags().IntVar(&opts.limit, "playlist-limit", 0, "Maximum number of items to enqueue when in playlist mode (0 = no limit)")
	cmd.Flags().IntVar(&opts.port, "port", 0, "Local proxy port (default: random free port)")
	return cmd
}

type streamOptions struct {
	resolverMode string
	ytDLPPath    string
	ffmpegPath   string
	mediaFormat  string
	title        string
	provider     string
	bitrate      string
	port         int
	limit        int
}

func (a *app) runSingleStream(cmd *cobra.Command, rawURL, action string, opts streamOptions) error {
	ctx := cmd.Context()
	resolver := streamproxy.Resolver{YTDLPPath: opts.ytDLPPath, Format: opts.mediaFormat}
	src, err := resolver.Resolve(ctx, rawURL, opts.resolverMode)
	if err != nil {
		return err
	}
	if strings.TrimSpace(opts.title) != "" {
		src.Title = strings.TrimSpace(opts.title)
	}
	if strings.TrimSpace(opts.provider) != "" {
		src.Provider = strings.TrimSpace(opts.provider)
	}

	c, err := a.coordinatorClient(ctx)
	if err != nil {
		return err
	}
	cfg, base, err := a.streamConfig(ctx, c.IP, opts)
	if err != nil {
		return err
	}
	cfg.Source = src
	cfg.Path = privateStreamPath("Sonos%20CLI.mp3")
	cfg.IdleTimeout = 20 * time.Second
	uri := base + cfg.Path
	daemon, err := a.launch(ctx, cfg, uri)
	if err != nil {
		return err
	}
	playing := false
	defer func() {
		if !playing {
			daemon.stop()
		}
	}()

	meta := sonos.BuildStreamProxyMeta(src.DisplayTitle(), src.DisplayProvider())
	if err := c.PlayURI(ctx, uri, meta); err != nil {
		return err
	}
	state, err := waitForStreamPlayback(ctx, c, daemon)
	if err != nil {
		return err
	}
	playing = true

	out := map[string]any{
		"title":     src.DisplayTitle(),
		"provider":  src.DisplayProvider(),
		"sourceUrl": rawURL,
		"publicUrl": daemon.PublicURL,
		"uri":       uri,
		"pid":       daemon.PID,
		"logPath":   daemon.LogPath,
		"state":     state,
	}
	if action == "play-youtube" {
		out["formatId"] = src.FormatID
		out["ext"] = src.Ext
		out["acodec"] = src.ACodec
	} else {
		out["useYTDLP"] = src.UseYTDLP
	}
	return a.writeOK(cmd, action, out)
}

// privateStreamPath keeps other devices on the network from guessing the stream:
// yt-dlp may be configured with cookies for private media.
func privateStreamPath(name string) string {
	return "/" + rand.Text() + "/" + name
}

func waitForStreamPlayback(ctx context.Context, c *sonos.Client, daemon streamDaemonInfo) (string, error) {
	pollCtx, cancel := context.WithTimeout(ctx, 50*time.Second) // outlasts the proxy's limit for a silent source
	defer cancel()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	var state string
	stopped := false
	for {
		select {
		case <-pollCtx.Done():
		case <-ticker.C:
		}
		info, err := c.GetTransportInfo(pollCtx)
		if ctx.Err() != nil {
			return state, ctx.Err()
		}
		if pollCtx.Err() != nil {
			return state, fmt.Errorf("the source delivered no audio in time (speaker state %q, daemon log: %s)", state, daemon.LogPath)
		}

		// A speaker that plays the silent lead-in also reports PLAYING, so ask the proxy.
		// It can also settle the matter when the speaker's state could not be read.
		state = info.State
		wasStopped := stopped
		stopped = state == "STOPPED" || state == "NO_MEDIA_PRESENT"
		if state == "PLAYING" || err != nil || stopped && wasStopped {
			switch health := daemon.health(pollCtx); {
			case health == streamproxy.HealthComplete, !stopped && health == streamproxy.HealthPlaying:
				return state, ctx.Err()
			case stopped:
				return state, fmt.Errorf("speaker stopped before audio started (daemon log: %s)", daemon.LogPath)
			}
		}
	}
}
