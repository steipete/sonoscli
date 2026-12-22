package sonos

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
)

type SpotifyKind string

const (
	SpotifyAlbum    SpotifyKind = "album"
	SpotifyEpisode  SpotifyKind = "episode"
	SpotifyPlaylist SpotifyKind = "playlist"
	SpotifyShow     SpotifyKind = "show"
	SpotifyTrack    SpotifyKind = "track"
)

type SpotifyRef struct {
	Kind        SpotifyKind
	ID          string
	Canonical   string // spotify:<kind>:<id>
	EncodedID   string // spotify%3a<kind>%3a<id>
	ServiceNums []int  // possible Sonos service numbers
}

var spotifyRefRe = regexp.MustCompile(`(?i)spotify.*[:/](album|episode|playlist|show|track)[:/](\w+)`)

func ParseSpotifyRef(input string) (SpotifyRef, bool) {
	input = strings.TrimSpace(input)
	if input == "" {
		return SpotifyRef{}, false
	}

	// Accept canonical spotify:<kind>:<id> inputs.
	if strings.HasPrefix(strings.ToLower(input), "spotify:") {
		parts := strings.Split(input, ":")
		if len(parts) >= 3 {
			kind := SpotifyKind(strings.ToLower(parts[1]))
			id := parts[2]
			if isSupportedSpotifyKind(kind) && id != "" {
				return newSpotifyRef(kind, id), true
			}
		}
	}

	m := spotifyRefRe.FindStringSubmatch(input)
	if len(m) != 3 {
		return SpotifyRef{}, false
	}
	kind := SpotifyKind(strings.ToLower(m[1]))
	id := m[2]
	if !isSupportedSpotifyKind(kind) || id == "" {
		return SpotifyRef{}, false
	}
	return newSpotifyRef(kind, id), true
}

func newSpotifyRef(kind SpotifyKind, id string) SpotifyRef {
	c := "spotify:" + string(kind) + ":" + id
	return SpotifyRef{
		Kind:        kind,
		ID:          id,
		Canonical:   c,
		EncodedID:   encodeSpotifyID(c),
		ServiceNums: []int{2311, 3079},
	}
}

func isSupportedSpotifyKind(kind SpotifyKind) bool {
	switch kind {
	case SpotifyAlbum, SpotifyEpisode, SpotifyPlaylist, SpotifyShow, SpotifyTrack:
		return true
	default:
		return false
	}
}

func encodeSpotifyID(canonical string) string {
	// Sonos share-link payloads typically expect ':' -> '%3a' (lowercase).
	return strings.ReplaceAll(canonical, ":", "%3a")
}

func (c *Client) EnqueueSpotify(ctx context.Context, input string, opts EnqueueOptions) (int, error) {
	ref, ok := ParseSpotifyRef(input)
	if !ok {
		return 0, fmt.Errorf("not a Spotify URI/link: %q", input)
	}

	desiredPos := max(opts.Position, 0)

	itemClass, itemIDKey, uriPrefixes := spotifySonosMagic(ref.Kind)
	if itemClass == "" {
		return 0, fmt.Errorf("unsupported Spotify kind: %s", ref.Kind)
	}

	var lastErr error
	for _, serviceNum := range ref.ServiceNums {
		meta := buildShareDIDL(itemIDKey+ref.EncodedID, opts.Title, itemClass, serviceNum)
		for _, enqueuedURI := range spotifyEnqueueURIs(ref.Kind, ref.EncodedID, serviceNum, uriPrefixes) {
			slog.Debug("spotify: AddURIToQueue", "uri", enqueuedURI, "metadata", meta)
			first, err := c.AddURIToQueue(ctx, enqueuedURI, meta, desiredPos, opts.AsNext)
			if err != nil {
				// Only an explicit rejection proves the track was not queued. Trying the
				// next form after a timeout could enqueue it twice.
				if _, ok := errors.AsType[*UPnPError](err); !ok {
					return 0, err
				}
				lastErr = err
				continue
			}
			return c.finishEnqueue(ctx, first, opts.PlayNow)
		}
	}
	if lastErr == nil {
		lastErr = errors.New("enqueue failed")
	}
	return 0, lastErr
}

func spotifyEnqueueURIs(kind SpotifyKind, encodedID string, serviceNum int, uriPrefixes []string) []string {
	switch kind {
	case SpotifyTrack, SpotifyEpisode:
		return []string{
			fmt.Sprintf("x-sonos-spotify:%s?sid=%d&sn=0", encodedID, serviceNum),
			"x-sonos-spotify:" + encodedID,
			encodedID,
		}
	default:
		uris := make([]string, 0, len(uriPrefixes))
		for _, prefix := range uriPrefixes {
			uris = append(uris, prefix+encodedID)
		}
		return uris
	}
}

func spotifySonosMagic(kind SpotifyKind) (itemClass string, itemIDKey string, uriPrefixes []string) {
	switch kind {
	case SpotifyAlbum:
		return "object.container.album.musicAlbum", "00040000", []string{"x-rincon-cpcontainer:1004206c"}
	case SpotifyPlaylist, SpotifyShow:
		return "object.container.playlistContainer", "1006206c", []string{"x-rincon-cpcontainer:1006206c"}
	case SpotifyTrack, SpotifyEpisode:
		// Try a few URI forms. Sonos varies by firmware/service config.
		return "object.item.audioItem.musicTrack", "00032020", []string{"x-sonos-spotify:", ""}
	default:
		return "", "", nil
	}
}

func buildShareDIDL(itemID, title, itemClass string, serviceNum int) string {
	// Mirrors the SoCo ShareLink plugin template.
	// desc: SA_RINCON{sn}_X_#Svc{sn}-0-Token
	desc := fmt.Sprintf("SA_RINCON%d_X_#Svc%d-0-Token", serviceNum, serviceNum)

	return buildDIDL(itemID, "-1", title, `<upnp:class>`+xmlEscapeText(itemClass)+`</upnp:class>`, desc)
}
