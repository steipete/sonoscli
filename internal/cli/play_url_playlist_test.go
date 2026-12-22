package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/steipete/sonoscli/internal/sonos"
)

const (
	playlistURL  = "https://music.youtube.com/playlist?list=foo"
	playlistRows = "NA\tNA\tYoutube\taaa\t191\tAlpha\nNA\tNA\tYoutube\tbbb\t245.5\tBravo\n"
)

func TestPlayURLLongPlaylist(t *testing.T) {
	t.Parallel()
	yt := writeFakeYTDLPPlaylist(t, strings.Repeat(playlistRows, 3))
	for _, timeout := range []time.Duration{2 * time.Second, 90 * time.Second} {
		t.Run(timeout.String(), func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				h := newHousehold(t)
				var d testDaemon
				h.launch = d.launch
				h.office.queue = []sonos.DIDLItem{{Title: "Old queue"}}
				probe := max(timeout, time.Minute) - 10*time.Second
				h.override["AddURIToQueue"] = func(r *http.Request, _ string) (*http.Response, error) {
					select {
					case <-r.Context().Done():
						return nil, r.Context().Err()
					case <-time.After(probe):
						return nil, nil
					}
				}
				h.override["GetTransportInfo"] = func(r *http.Request, _ string) (*http.Response, error) {
					// One stuck poll must not use up the time to confirm playback.
					if deadline, ok := r.Context().Deadline(); !ok || time.Until(deadline) > timeout {
						t.Errorf("playback poll until %s outlasts --timeout %s", deadline, timeout)
					}
					return nil, nil
				}
				start := time.Now()
				out := h.must(t, "play-url", "--ip", h.den.ip, "--timeout", timeout.String(), "--format", "json", "--port", "8877", "--yt-dlp", yt, playlistURL)
				if elapsed := time.Since(start); elapsed < 6*probe {
					t.Fatalf("queued in %s", elapsed)
				}
				var report struct {
					Playlist   bool
					State      string
					TrackCount int
					Tracks     []struct {
						Index                 int
						Title, URI, SourceURL string
					}
				}
				if err := json.Unmarshal([]byte(out), &report); err != nil || !report.Playlist || report.State != "PLAYING" || report.TrackCount != 6 || len(report.Tracks) != 6 {
					t.Fatal(err, out)
				}
				if len(h.office.queue) != 6 || len(d.cfg.Tracks) != 6 || d.stops != 0 || h.office.track != "1" || h.office.state != "PLAYING" {
					t.Fatal(h.requests)
				}
				for i, track := range d.cfg.Tracks {
					item := h.office.queue[i]
					row := report.Tracks[i]
					if !track.Source.UseYTDLP || len(track.Source.InfoJSON) != 0 || !track.Source.IsFiniteTrack() || item.URI != "http://192.0.2.25:8877"+track.Path || !strings.HasSuffix(item.URI, fmt.Sprintf("/track-%03d.mp3", i+1)) || row.Index != i+1 || row.URI != item.URI || row.Title != track.Source.Title || row.SourceURL != track.Source.URL {
						t.Fatalf("track %d: %+v %+v", i, track, row)
					}
				}
				if report.Tracks[0].SourceURL != "https://www.youtube.com/watch?v=aaa" || !strings.Contains(h.office.queue[0].ResMD, "Alpha") || d.url != h.office.queue[0].URI {
					t.Fatal(out)
				}
				if h.requests[1] != "Office RemoveAllTracksFromQueue" || h.requests[len(h.requests)-1] != "Office GetTransportInfo" {
					t.Fatal(h.requests)
				}
			})
		})
	}
}

func TestPlayURLPlaylistStopsDaemonOnFailure(t *testing.T) {
	t.Parallel()
	yt := writeFakeYTDLPPlaylist(t, playlistRows)
	for _, action := range []string{"RemoveAllTracksFromQueue", "AddURIToQueue", "Play", "GetTransportInfo"} {
		t.Run(action, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				h := newHousehold(t)
				var d testDaemon
				h.launch = d.launch
				want := "upnp error 701"
				if action == "GetTransportInfo" {
					h.override[action] = func(*http.Request, string) (*http.Response, error) {
						return soap(action, "<CurrentTransportState>STOPPED</CurrentTransportState>"), nil
					}
					want = "speaker stopped before audio started (daemon log: /tmp/streamd.log)"
				} else {
					h.reject(action)
				}
				h.fails(t, want, "play-url", "--name", "Office", "--yt-dlp", yt, "--port", "8877", playlistURL)
				if d.stops != 1 {
					t.Fatal(d.stops, h.requests)
				}
			})
		})
	}
}

func TestPlaylistEnumerationErrors(t *testing.T) {
	t.Parallel()
	for script, want := range map[string]string{"exit 0": "no playlist items", "echo boom >&2\nexit 1": "yt-dlp failed: boom"} {
		h := newHousehold(t)
		yt := writeTestExecutable(t, "yt-dlp", "#!/bin/sh\n"+script+"\n")
		h.fails(t, want, "play-url", "--name", "Office", "--yt-dlp", yt, playlistURL)
		h.expect(t)
	}
}

func TestLooksLikePlaylistURLDoesNotAutoDetectYoutuBeVideoLinks(t *testing.T) {
	t.Parallel()

	if looksLikePlaylistURL("https://youtu.be/abc123?list=PL123") {
		t.Fatalf("youtu.be video link with list should stay single-track unless --playlist is set")
	}
	if !looksLikePlaylistURL("https://music.youtube.com/playlist?list=PL123") {
		t.Fatalf("music.youtube.com playlist should auto-detect")
	}
}

func writeFakeYTDLPPlaylist(t *testing.T, output string) string {
	t.Helper()

	script := "#!/bin/sh\ncat <<'EOF'\n" + output + "EOF\n"
	return writeTestExecutable(t, "yt-dlp", script)
}
