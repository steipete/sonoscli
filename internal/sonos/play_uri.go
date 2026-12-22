package sonos

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"
)

// ForceRadioURI converts an http/https/aac URI to the Sonos "mp3radio" scheme to
// force radio-style playback controls in the Sonos UI.
func ForceRadioURI(uri string) string {
	uri = strings.TrimSpace(uri)
	if uri == "" {
		return ""
	}
	colon := strings.IndexByte(uri, ':')
	if colon <= 0 {
		return uri
	}
	return "x-rincon-mp3radio" + uri[colon:]
}

// BuildRadioMeta builds minimal DIDL metadata suitable for playing radio streams.
func BuildRadioMeta(title string) string {
	title = strings.TrimSpace(title)
	if title == "" {
		return ""
	}
	// TuneIn service descriptor.
	const tuneInService = "SA_RINCON65031_"
	return buildRadioDIDL("R:0/0/0", "R:0/0", title, tuneInService)
}

func buildRadioDIDL(id, parentID, title, desc string) string {
	return buildDIDL(id, parentID, title, `<upnp:class>object.item.audioItem.audioBroadcast</upnp:class>`, desc)
}

func proxyDIDL(id, title, provider, class, res string) string {
	title = cmp.Or(strings.TrimSpace(title), "Sonos CLI")
	provider = cmp.Or(strings.TrimSpace(provider), "Sonos CLI")
	content := `<dc:creator>` + xmlEscapeText(provider) + `</dc:creator><upnp:class>object.item.audioItem.` + class + `</upnp:class>` + res
	return buildDIDL("sonoscli:"+id, "sonoscli", title, content, "Sonos CLI")
}

// BuildStreamProxyMeta builds DIDL metadata for sonoscli-managed proxy streams.
// Sonos tends to treat x-rincon-mp3radio streams as station-like sources; the
// stream's ICY metadata carries the currently playing title.
func BuildStreamProxyMeta(title, provider string) string {
	return proxyDIDL("stream", title, provider, "audioBroadcast", "")
}

// BuildStreamProxyTrackMeta builds DIDL metadata for a single sonoscli-managed
// proxy track in a queue context. Unlike BuildStreamProxyMeta this uses
// audioItem.musicTrack so Sonos treats it as a finite track and advances to
// the next queue entry on completion. The duration (HH:MM:SS.mmm) is written
// into the <res> element when non-zero so Sonos schedules the advance even
// when the HTTP body has no Content-Length.
func BuildStreamProxyTrackMeta(title, provider, uri string, duration time.Duration) string {
	res := `<res protocolInfo="http-get:*:audio/mpeg:*"`
	if duration > 0 {
		res += ` duration="` + xmlEscapeText(formatDIDLDuration(duration)) + `"`
	}
	res += `>` + xmlEscapeText(uri) + `</res>`

	return proxyDIDL("track", title, provider, "musicTrack", res)
}

func formatDIDLDuration(d time.Duration) string {
	ms := d.Milliseconds()
	return fmt.Sprintf("%d:%02d:%02d.%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}

func (c *Client) PlayURI(ctx context.Context, uri, meta string) error {
	if err := c.SetAVTransportURI(ctx, uri, meta); err != nil {
		return err
	}
	return c.Play(ctx)
}
