package ytdlp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os/exec"
	"strings"
	"time"
)

const (
	DefaultPath   = "yt-dlp"
	DefaultFormat = "bestaudio[ext=m4a][acodec!=none]/bestaudio[acodec^=mp4a]/bestaudio[acodec!=none]/bestaudio"
)

type Runner struct {
	Path       string
	Format     string
	FFmpegPath string // used by yt-dlp for some live streams; optional
}

type Stream struct {
	Title      string `json:"title"`
	URL        string `json:"url"`
	WebpageURL string `json:"webpage_url"`
	Extractor  string `json:"extractor_key"`
	FormatID   string `json:"format_id"`
	Ext        string `json:"ext"`
	ACodec     string `json:"acodec"`
	InfoJSON   []byte `json:"-"`
}

func (r Runner) Resolve(ctx context.Context, rawURL string) (Stream, error) {
	cmd := r.mediaCommand(ctx, rawURL, "-j")
	// A wrapper's child can retain stdout or stderr after cancellation.
	cmd.WaitDelay = 250 * time.Millisecond
	output, err := run(cmd)
	if err != nil {
		return Stream{}, err
	}

	var stream Stream
	if err := json.Unmarshal(output, &stream); err != nil {
		return Stream{}, fmt.Errorf("parse yt-dlp json: %w", err)
	}
	if strings.TrimSpace(stream.URL) == "" {
		return Stream{}, fmt.Errorf("yt-dlp did not return a playable stream url")
	}
	stream.InfoJSON = output
	return stream, nil
}

// Download returns a command that writes the media to stdout. Canceling ctx also
// ends the ffmpeg process yt-dlp starts for some live streams.
func (r Runner) Download(ctx context.Context, rawURL, infoPath string) *exec.Cmd {
	args := []string{"--quiet", "-o", "-"}
	if r.FFmpegPath != "" {
		args = append(args, "--ffmpeg-location", r.FFmpegPath)
	}
	if infoPath != "" {
		rawURL, args = "", append(args, "--load-info-json", infoPath)
	}
	cmd := r.mediaCommand(ctx, rawURL, args...)
	cancelProcessGroup(cmd)
	return cmd
}

func (r Runner) mediaCommand(ctx context.Context, rawURL string, args ...string) *exec.Cmd {
	format := strings.TrimSpace(r.Format)
	if format == "" {
		format = DefaultFormat
	}
	return r.command(ctx, rawURL, append([]string{"--no-playlist", "-f", format}, args...)...)
}

func (r Runner) command(ctx context.Context, rawURL string, args ...string) *exec.Cmd {
	path := strings.TrimSpace(r.Path)
	if path == "" {
		path = DefaultPath
	}
	args = append([]string{"--no-warnings"}, args...)
	if rawURL != "" {
		args = append(args, "--", rawURL)
	}
	return exec.CommandContext(ctx, path, args...) //nolint:gosec // Executable is configured by the CLI and the URL follows the option terminator.
}

func run(cmd *exec.Cmd) ([]byte, error) {
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		if detail := strings.TrimSpace(stderr.String()); detail != "" {
			return nil, fmt.Errorf("yt-dlp failed: %s", detail)
		}
		return nil, fmt.Errorf("yt-dlp failed: %w", err)
	}
	return output, nil
}

func LooksLikeYouTube(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.TrimPrefix(strings.ToLower(u.Host), "www.")
	return host == "youtube.com" || host == "music.youtube.com" || host == "youtu.be" || strings.HasSuffix(host, ".youtube.com")
}
