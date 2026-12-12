package ytdlp

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Track struct {
	Title    string
	URL      string
	Provider string
	Duration time.Duration
}

func (r Runner) Playlist(ctx context.Context, rawURL string, limit int) ([]Track, error) {
	args := []string{
		"--flat-playlist",
		"--print",
		"%(webpage_url)s\t%(url)s\t%(ie_key)s\t%(id)s\t%(duration)s\t%(title)s",
	}
	if limit > 0 {
		args = append(args, "--playlist-end", strconv.Itoa(limit))
	}
	stdout, err := run(r.command(ctx, rawURL, args...))
	if err != nil {
		return nil, err
	}

	var tracks []Track
	scanner := bufio.NewScanner(bytes.NewReader(stdout))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 6)
		if len(parts) < 6 {
			return nil, fmt.Errorf("parse yt-dlp playlist output: expected 6 tab-separated fields, got %d in %q", len(parts), line)
		}
		webpageURL := cleanYTDLPField(parts[0])
		entryURL := cleanYTDLPField(parts[1])
		provider := cleanYTDLPField(parts[2])
		id := cleanYTDLPField(parts[3])
		if id == "" {
			continue
		}
		var duration time.Duration
		if secs, err := strconv.ParseFloat(cleanYTDLPField(parts[4]), 64); err == nil && secs > 0 {
			duration = time.Duration(secs * float64(time.Second))
		}
		title := id
		if t := cleanYTDLPField(parts[5]); t != "" {
			title = t
		}
		sourceURL := choosePlaylistEntryURL(rawURL, webpageURL, entryURL, provider, id)
		if sourceURL == "" {
			return nil, fmt.Errorf("yt-dlp playlist item %q did not include a usable URL", id)
		}
		tracks = append(tracks, Track{
			Title:    title,
			URL:      sourceURL,
			Provider: providerFromYTDLP(provider, sourceURL),
			Duration: duration,
		})
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read yt-dlp output: %w", err)
	}
	return tracks, nil
}

func cleanYTDLPField(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || value == "NA" {
		return ""
	}
	return value
}

func choosePlaylistEntryURL(rawPlaylistURL, webpageURL, entryURL, provider, id string) string {
	if isHTTPURL(webpageURL) {
		return webpageURL
	}
	if isHTTPURL(entryURL) {
		return entryURL
	}
	if LooksLikeYouTube(rawPlaylistURL) || strings.EqualFold(provider, "Youtube") {
		return "https://www.youtube.com/watch?v=" + url.QueryEscape(id)
	}
	return ""
}

func providerFromYTDLP(provider, sourceURL string) string {
	provider = strings.TrimSpace(provider)
	if provider != "" {
		return provider
	}
	if LooksLikeYouTube(sourceURL) {
		return "YouTube"
	}
	if u, err := url.Parse(strings.TrimSpace(sourceURL)); err == nil && u.Host != "" {
		return strings.TrimPrefix(strings.ToLower(u.Host), "www.")
	}
	return DefaultPath
}

func isHTTPURL(value string) bool {
	u, err := url.Parse(strings.TrimSpace(value))
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}
