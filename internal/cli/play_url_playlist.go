package cli

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/sonos"
	"github.com/steipete/sonoscli/internal/streamproxy"
	"github.com/steipete/sonoscli/internal/ytdlp"
)

type playlistClient interface {
	RemoveAllTracksFromQueue(ctx context.Context) error
	AddURIToQueue(ctx context.Context, enqueuedURI, enqueuedMeta string, desiredFirstTrackNumber int, enqueueAsNext bool) (firstTrackNumber int, err error)
	PlayFromQueueTrack(ctx context.Context, oneBasedTrackNumber int) error
	GetTransportInfo(context.Context) (sonos.TransportInfo, error)
}

type playlistTarget struct {
	client playlistClient
	ip     string
}

var newPlaylistTarget = func(ctx context.Context, flags *rootFlags) (playlistTarget, error) {
	c, err := coordinatorClient(ctx, flags)
	if err != nil {
		return playlistTarget{}, err
	}
	return playlistTarget{client: c, ip: c.IP}, nil
}

// playlistRunOptions bundles the per-call configuration for runPlayURLPlaylist.
type playlistRunOptions struct {
	YTDLPPath   string
	FFmpegPath  string
	MediaFormat string
	Bitrate     string
	Port        int
	Limit       int
}

// looksLikePlaylistURL returns true when a URL is unambiguously a YouTube or
// YouTube Music playlist page: `?list=` is present and there's no video id to
// fall back to. Other yt-dlp playlist sources can be opted into with
// `--playlist`.
func looksLikePlaylistURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimPrefix(u.Host, "www."))
	switch host {
	case "youtube.com", "music.youtube.com":
	default:
		return false
	}
	q := u.Query()
	return strings.TrimSpace(q.Get("list")) != "" && strings.TrimSpace(q.Get("v")) == ""
}

// runPlayURLPlaylist enumerates rawURL with yt-dlp, queues every track on the
// targeted speaker, and starts playback at track 1. It is invoked by the
// play-url command when playlist mode is selected (auto-detect or `--playlist`).
func runPlayURLPlaylist(cmd *cobra.Command, flags *rootFlags, rawURL string, opts playlistRunOptions) error {
	if opts.Limit < 0 {
		return fmt.Errorf("--playlist-limit must be >= 0")
	}
	tracks, err := (ytdlp.Runner{Path: opts.YTDLPPath}).Playlist(cmd.Context(), rawURL, opts.Limit)
	if err != nil {
		return err
	}
	if len(tracks) == 0 {
		return fmt.Errorf("yt-dlp returned no playlist items for %q", rawURL)
	}

	target, err := newPlaylistTarget(cmd.Context(), flags)
	if err != nil {
		return err
	}

	localIP, err := chooseLocalIP(target.ip)
	if err != nil {
		return err
	}
	listenPort := opts.Port
	if listenPort == 0 {
		listenPort, err = freeTCPPort()
		if err != nil {
			return err
		}
	}

	proxyTracks := make([]streamproxy.Track, 0, len(tracks))
	queueURIs := make([]string, 0, len(tracks))
	for i, t := range tracks {
		trackPath := privateStreamPath(fmt.Sprintf("track-%03d.mp3", i+1))
		proxyTracks = append(proxyTracks, streamproxy.Track{
			Path: trackPath,
			Source: streamproxy.Source{
				URL:             t.URL,
				Title:           t.Title,
				Provider:        t.Provider,
				UseYTDLP:        true,
				DurationSeconds: t.Duration.Seconds(),
			},
		})
		queueURIs = append(queueURIs, fmt.Sprintf("http://%s:%d%s", localIP, listenPort, trackPath))
	}

	cfg := streamproxy.ServerConfig{
		Tracks:      proxyTracks,
		Addr:        fmt.Sprintf("0.0.0.0:%d", listenPort),
		YTDLPPath:   opts.YTDLPPath,
		FFmpegPath:  opts.FFmpegPath,
		Format:      opts.MediaFormat,
		Bitrate:     opts.Bitrate,
		IdleTimeout: 60 * time.Second,
	}
	// Use the first track's path for daemon readiness probing.
	daemon, err := launchStreamDaemon(cmd.Context(), cfg, queueURIs[0])
	if err != nil {
		return err
	}
	playing := false
	defer func() {
		if !playing {
			daemon.stop()
		}
	}()

	// Sonos AddURIToQueue probes each enqueued URI (HEAD, sometimes a short
	// GET) before returning. With long playlists and the proxy on the same
	// LAN this comfortably outruns the default 15 s --timeout, especially
	// when the speaker is also pre-fetching audio for the currently playing
	// track. Use a per-operation timeout that covers the whole queue
	// build-out independently of --timeout.
	queueCtx, cancelQueue := context.WithTimeout(cmd.Context(), 60*time.Second)
	defer cancelQueue()

	if err := target.client.RemoveAllTracksFromQueue(queueCtx); err != nil {
		return err
	}
	firstTrackNum := 0
	for i, uri := range queueURIs {
		meta := sonos.BuildStreamProxyTrackMeta(tracks[i].Title, tracks[i].Provider, uri, tracks[i].Duration)
		first, err := target.client.AddURIToQueue(queueCtx, uri, meta, 0, false)
		if err != nil {
			return fmt.Errorf("AddURIToQueue track %d: %w", i+1, err)
		}
		if i == 0 && first > 0 {
			firstTrackNum = first
		}
	}
	if firstTrackNum <= 0 {
		firstTrackNum = 1
	}
	if err := target.client.PlayFromQueueTrack(queueCtx, firstTrackNum); err != nil {
		return err
	}
	state, err := waitForStreamPlayback(cmd.Context(), target.client.GetTransportInfo, daemon)
	if err != nil {
		return err
	}
	playing = true

	out := make([]map[string]any, len(tracks))
	for i, t := range tracks {
		out[i] = map[string]any{"index": i + 1, "title": t.Title, "uri": queueURIs[i], "sourceUrl": t.URL}
	}
	return writeOK(cmd, flags, "play-url", map[string]any{
		"sourceUrl":  rawURL,
		"playlist":   true,
		"trackCount": len(tracks),
		"tracks":     out,
		"publicUrl":  daemon.PublicURL,
		"pid":        daemon.PID,
		"logPath":    daemon.LogPath,
		"state":      state,
	})
}
