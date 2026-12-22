package cli

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/sonos"
	"github.com/steipete/sonoscli/internal/streamproxy"
	"github.com/steipete/sonoscli/internal/ytdlp"
)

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

func (a *app) runPlayURLPlaylist(cmd *cobra.Command, rawURL string, opts streamOptions) error {
	if opts.limit < 0 {
		return errors.New("--playlist-limit must be >= 0")
	}
	tracks, err := (ytdlp.Runner{Path: opts.ytDLPPath}).Playlist(cmd.Context(), rawURL, opts.limit)
	if err != nil {
		return err
	}
	if len(tracks) == 0 {
		return fmt.Errorf("yt-dlp returned no playlist items for %q", rawURL)
	}

	ctx := cmd.Context()
	_, ip, err := a.resolveRoomIPs(ctx)
	if err != nil {
		return err
	}
	// Sonos probes each enqueued URI (HEAD, sometimes a short GET). A single
	// AddURIToQueue can exceed the default 15s, and a playlist can take minutes.
	queue := a.newClient(ip, max(a.flags.Timeout, 60*time.Second))
	cfg, base, err := a.streamConfig(ctx, ip, opts)
	if err != nil {
		return err
	}
	cfg.IdleTimeout = 60 * time.Second
	cfg.Tracks = make([]streamproxy.Track, 0, len(tracks))
	queueURIs := make([]string, 0, len(tracks))
	for i, t := range tracks {
		trackPath := privateStreamPath(fmt.Sprintf("track-%03d.mp3", i+1))
		cfg.Tracks = append(cfg.Tracks, streamproxy.Track{
			Path: trackPath,
			Source: streamproxy.Source{
				URL:             t.URL,
				Title:           t.Title,
				Provider:        t.Provider,
				UseYTDLP:        true,
				DurationSeconds: t.Duration.Seconds(),
			},
		})
		queueURIs = append(queueURIs, base+trackPath)
	}

	// Use the first track's path for daemon readiness probing.
	daemon, err := a.launch(ctx, cfg, queueURIs[0])
	if err != nil {
		return err
	}
	playing := false
	defer func() {
		if !playing {
			daemon.stop()
		}
	}()

	if err := queue.RemoveAllTracksFromQueue(ctx); err != nil {
		return err
	}
	firstTrackNum := 0
	for i, uri := range queueURIs {
		meta := sonos.BuildStreamProxyTrackMeta(tracks[i].Title, tracks[i].Provider, uri, tracks[i].Duration)
		first, err := queue.AddURIToQueue(ctx, uri, meta, 0, false)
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
	c := a.newClient(ip, a.flags.Timeout)
	if err := c.PlayFromQueueTrack(ctx, firstTrackNum); err != nil {
		return err
	}
	state, err := waitForStreamPlayback(ctx, c, daemon)
	if err != nil {
		return err
	}
	playing = true

	out := make([]map[string]any, len(tracks))
	for i, t := range tracks {
		out[i] = map[string]any{"index": i + 1, "title": t.Title, "uri": queueURIs[i], "sourceUrl": t.URL}
	}
	return a.writeOK(cmd, "play-url", map[string]any{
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
