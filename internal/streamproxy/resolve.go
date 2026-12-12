package streamproxy

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/steipete/sonoscli/internal/ytdlp"
)

type Resolver struct {
	YTDLPPath string
	Format    string
}

func (r Resolver) Resolve(ctx context.Context, rawURL string, mode string) (Source, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return Source{}, fmt.Errorf("url is required")
	}
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		mode = "auto"
	}

	switch mode {
	case "direct":
		return directSource(rawURL), nil
	case "yt-dlp":
	case "auto":
		if !ytdlp.LooksLikeYouTube(rawURL) && LooksLikeDirectMedia(rawURL) {
			return directSource(rawURL), nil
		}
	default:
		return Source{}, fmt.Errorf("invalid resolver %q (expected auto|direct|yt-dlp)", mode)
	}

	raw, err := (ytdlp.Runner{Path: r.YTDLPPath, Format: r.Format}).Resolve(ctx, rawURL)
	if err != nil {
		return Source{}, err
	}
	if raw.WebpageURL == "" {
		raw.WebpageURL = rawURL
	}

	provider := strings.TrimSpace(raw.Extractor)
	if provider == "" {
		provider = providerFromURL(raw.WebpageURL)
	}

	return Source{
		URL:       raw.WebpageURL,
		InputURL:  raw.URL,
		Title:     raw.Title,
		Provider:  provider,
		Thumbnail: raw.Thumbnail,
		UseYTDLP:  true,
		FormatID:  raw.FormatID,
		Ext:       raw.Ext,
		ACodec:    raw.ACodec,
	}, nil
}

func directSource(rawURL string) Source {
	return Source{
		URL:      rawURL,
		InputURL: rawURL,
		Provider: providerFromURL(rawURL),
	}
}

func providerFromURL(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return "URL"
	}
	host := strings.TrimPrefix(strings.ToLower(u.Host), "www.")
	if ytdlp.LooksLikeYouTube(rawURL) {
		return "YouTube"
	}
	return host
}
