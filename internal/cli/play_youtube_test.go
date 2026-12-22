package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/steipete/sonoscli/internal/streamproxy"
)

func TestPlayYouTubeUsesSingleStreamProxy(t *testing.T) {
	const sourceURL = "https://www.youtube.com/watch?v=abc&list=playlist"
	const logPath = "/tmp/streamd.log"
	t.Parallel()
	for _, state := range []string{"PLAYING", "STOPPED"} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			h := newHousehold(t)
			h.override["GetTransportInfo"] = func(*http.Request, string) (*http.Response, error) {
				return soap("GetTransportInfo", "<CurrentTransportState>"+state+"</CurrentTransportState>"), nil
			}
			var gotConfig streamproxy.ServerConfig
			var proxyURL string
			var launches, stops int
			h.launch = func(_ context.Context, cfg streamproxy.ServerConfig, publicURL string) (streamDaemonInfo, error) {
				launches++
				gotConfig, proxyURL = cfg, publicURL
				return streamDaemonInfo{
					PID: 1234, PublicURL: publicURL, LogPath: logPath, stop: func() { stops++ },
					health: func(context.Context) string { return streamproxy.HealthPlaying },
				}, nil
			}

			ytDLP := writeTestExecutable(t, "yt-dlp", `#!/bin/sh
[ "$#" -eq 7 ] && [ "$2" = "--no-playlist" ] && [ "$3" = "-f" ] &&
  [ "$4" = "bestaudio" ] && [ "$5" = "-j" ] && [ "$6" = "--" ] &&
  [ "$7" = "`+sourceURL+`" ] || exit 1
`+fakeYouTubeOutput)
			cmd, err := h.root()
			if err != nil {
				t.Fatal(err)
			}
			var out, warnings bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&warnings)

			cmd.SetArgs([]string{
				"play", "youtube", "--ip", h.kitchen.ip, "--format", "json",
				"--yt-dlp", ytDLP, "--ffmpeg", "fake-ffmpeg", "--media-format", "bestaudio",
				"--title", "Custom title", "--radio", sourceURL,
			})
			var runErr error
			synctest.Test(t, func(t *testing.T) {
				runErr = cmd.ExecuteContext(t.Context())
			})

			if launches != 1 || !gotConfig.Source.UseYTDLP || !bytes.Contains(gotConfig.Source.InfoJSON, []byte("googlevideo.com")) ||
				gotConfig.FFmpegPath != "fake-ffmpeg" || gotConfig.Format != "bestaudio" || len(gotConfig.Tracks) != 0 {
				t.Fatalf("expected a single proxy launch with saved yt-dlp info, got %d launches and %+v", launches, gotConfig)
			}
			wantRequests := []string{"Kitchen GetZoneGroupState", "Kitchen SetAVTransportURI " + proxyURL, "Kitchen Play", "Kitchen GetTransportInfo"}
			if state == "STOPPED" {
				wantRequests = append(wantRequests, "Kitchen GetTransportInfo")
			}
			h.expect(t, wantRequests...)
			if proxyURL == "" || !strings.HasPrefix(proxyURL, "http://192.0.2.25:") || !strings.Contains(h.kitchen.meta, "Custom title") {
				t.Fatal(proxyURL, h.kitchen.meta)
			}
			if !strings.Contains(warnings.String(), "Flag --radio has been deprecated") {
				t.Fatalf("expected a radio deprecation warning on stderr, got %q", warnings.String())
			}
			if state == "STOPPED" {
				if runErr == nil || !strings.Contains(runErr.Error(), "speaker stopped before audio started") ||
					!strings.Contains(runErr.Error(), logPath) || stops != 1 {
					t.Fatalf("stopped playback error = %v, daemon stops = %d", runErr, stops)
				}
				return
			}
			if runErr != nil || stops != 0 {
				t.Fatalf("successful playback error = %v, daemon stops = %d", runErr, stops)
			}
			var result map[string]any
			want := map[string]any{
				"ok": true, "action": "play-youtube", "title": "Custom title", "uri": proxyURL,
				"sourceUrl": sourceURL, "formatId": "140", "ext": "m4a", "acodec": "mp4a.40.2",
				"provider": "YouTube", "publicUrl": proxyURL, "pid": float64(1234), "logPath": logPath, "state": state,
			}
			if err := json.Unmarshal(out.Bytes(), &result); err != nil || !maps.Equal(result, want) {
				t.Fatalf("play-youtube output = %s, want %v, decode error = %v", out.Bytes(), want, err)
			}
		})
	}
}

func TestPlayYouTubeCmdResolverError(t *testing.T) {
	t.Parallel()
	yt := writeTestExecutable(t, "yt-dlp", "#!/bin/sh\necho boom >&2\nexit 1\n")
	newHousehold(t).fails(t, "boom", "play", "youtube", "--name", "Kitchen", "--yt-dlp", yt, "https://www.youtube.com/watch?v=abc")
}

const fakeYouTubeOutput = `cat <<'JSON'
{"title":"Set Title","url":"https://rr.googlevideo.com/audio.m4a","format_id":"140","ext":"m4a","acodec":"mp4a.40.2"}
JSON
`
