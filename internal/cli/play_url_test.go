package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/steipete/sonoscli/internal/streamproxy"
)

const directURL = "https://example.com/episode.mp3"

type testDaemon struct {
	cfg   streamproxy.ServerConfig
	url   string
	stops int
}

func (d *testDaemon) launch(_ context.Context, cfg streamproxy.ServerConfig, url string) (streamDaemonInfo, error) {
	d.cfg, d.url = cfg, url
	return streamDaemonInfo{PID: 1234, PublicURL: url, LogPath: "/tmp/streamd.log", stop: func() { d.stops++ }, health: func(context.Context) string { return streamproxy.HealthPlaying }}, nil
}

func TestPlayURLCmdStartsDaemonAndPlaysProxy(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newHousehold(t)
		var d testDaemon
		h.launch = d.launch
		h.must(t, "play-url", "--ip", h.den.ip, "--resolver", "direct", "--port", "8877", directURL)
		h.expect(t, "Den GetZoneGroupState", "Office SetAVTransportURI "+d.url, "Office Play", "Office GetTransportInfo")
		if !regexp.MustCompile(`^/[A-Z2-7]{26}/Sonos%20CLI\.mp3$`).MatchString(d.cfg.Path) || d.url != "http://192.0.2.25:8877"+d.cfg.Path || d.cfg.Source.URL != directURL || !strings.Contains(h.office.meta, "episode.mp3") || d.stops != 0 {
			t.Fatalf("%+v %s", d, h.office.meta)
		}
	})
}

func TestPlayURLConfirmsSingleStreamPlayback(t *testing.T) {
	t.Parallel()
	const logPath = "/tmp/streamd.log"
	for _, tc := range []struct {
		name        string
		states      []string
		health      []string
		pollError   bool
		cancel      bool
		blockPoll   bool
		wantState   string
		wantError   string
		wantElapsed time.Duration
	}{
		{name: "playing", states: []string{"PLAYING"}, wantState: "PLAYING", wantElapsed: 250 * time.Millisecond},
		{name: "playing through silence", states: []string{"PLAYING"}, health: []string{"waiting", "playing"}, wantState: "PLAYING", wantElapsed: 500 * time.Millisecond},
		{name: "stopped twice", states: []string{"STOPPED", "NO_MEDIA_PRESENT"}, health: []string{"playing"}, wantError: "speaker stopped before audio started", wantElapsed: 500 * time.Millisecond},
		{name: "transient stop", states: []string{"STOPPED", "TRANSITIONING", "NO_MEDIA_PRESENT", "PLAYING"}, wantState: "PLAYING", wantElapsed: time.Second},
		{name: "transitioning at deadline", states: []string{"TRANSITIONING"}, wantError: "delivered no audio in time", wantElapsed: 50 * time.Second},
		{name: "playing silence at deadline", states: []string{"PLAYING"}, health: []string{"waiting"}, wantError: "delivered no audio in time", wantElapsed: 50 * time.Second},
		{name: "paused at deadline", states: []string{"PAUSED_PLAYBACK"}, wantError: "delivered no audio in time", wantElapsed: 50 * time.Second},
		{name: "poll error while audio flows", pollError: true, wantElapsed: 250 * time.Millisecond},
		{name: "poll error without audio", pollError: true, health: []string{"waiting"}, wantError: "delivered no audio in time", wantElapsed: 50 * time.Second},
		{name: "poll blocks until deadline with no state", blockPoll: true, wantError: "delivered no audio in time", wantElapsed: 50 * time.Second},
		{name: "poll blocks after transitioning", states: []string{"TRANSITIONING"}, blockPoll: true, wantError: "delivered no audio in time", wantElapsed: 50 * time.Second},
		{name: "clip already finished", states: []string{"STOPPED"}, health: []string{"complete"}, wantState: "STOPPED", wantElapsed: 500 * time.Millisecond},
		{name: "cancelled", cancel: true, wantElapsed: 250 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()

				h := newHousehold(t)
				polls := 0
				h.override["GetTransportInfo"] = func(r *http.Request, _ string) (*http.Response, error) {
					if h.office.state != "PLAYING" {
						t.Fatal("polled before Play")
					}
					switch {
					case tc.cancel:
						cancel()
						return nil, ctx.Err()
					case tc.pollError:
						return nil, errors.New("transport read failed")
					case tc.blockPoll && (len(tc.states) == 0 || polls > 0):
						<-r.Context().Done()
						return nil, r.Context().Err()
					default:
						state := tc.states[min(polls, len(tc.states)-1)]
						polls++
						return soap("GetTransportInfo", "<CurrentTransportState>"+state+"</CurrentTransportState>"), nil
					}
				}
				var stops, healthPolls int
				h.launch = func(context.Context, streamproxy.ServerConfig, string) (streamDaemonInfo, error) {
					return streamDaemonInfo{
						LogPath: logPath,
						stop:    func() { stops++ },
						health: func(context.Context) string {
							if len(tc.health) == 0 {
								return streamproxy.HealthPlaying
							}
							state := tc.health[min(healthPolls, len(tc.health)-1)]
							healthPolls++
							return state
						},
					}, nil
				}

				root, err := h.root()
				if err != nil {
					t.Fatal(err)
				}
				var out bytes.Buffer
				root.SetOut(&out)
				root.SetErr(&h.stderr)
				root.SetArgs([]string{"play-url", "--name", "Office", "--format", "json", "--port", "8877", "--timeout", "1m", directURL})
				start := time.Now()
				code := execute(ctx, root)
				if elapsed := time.Since(start); elapsed != tc.wantElapsed {
					t.Errorf("startup took %s, want %s", elapsed, tc.wantElapsed)
				}
				switch {
				case tc.cancel:
					if code != 130 || stops != 1 || h.stderr.Len() != 0 || out.Len() != 0 {
						t.Fatalf("interrupt: exit %d, daemon stops %d, stderr %q", code, stops, h.stderr.String())
					}
				case tc.wantError != "":
					if code != 1 || !strings.Contains(h.stderr.String(), tc.wantError) || !strings.Contains(h.stderr.String(), logPath) || stops != 1 {
						t.Fatalf("exit %d, daemon stops %d, stderr %q", code, stops, h.stderr.String())
					}
				default:
					var result map[string]any
					if err := json.Unmarshal(out.Bytes(), &result); err != nil || result["state"] != tc.wantState || code != 0 || stops != 0 {
						t.Fatalf("exit %d, daemon stops %d, output %q, stderr %q", code, stops, out.String(), h.stderr.String())
					}
				}
			})
		})
	}
}

func TestPlayURLFailures(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	h.fails(t, "speaker name not found", "play-url", "--name", "Unknown", directURL)
	h.launch = func(context.Context, streamproxy.ServerConfig, string) (streamDaemonInfo, error) {
		return streamDaemonInfo{}, errors.New("launch failed")
	}
	h.fails(t, "launch failed", "play-url", "--name", "Office", directURL)
	for _, action := range []string{"SetAVTransportURI", "Play"} {
		h := newHousehold(t)
		var d testDaemon
		h.launch = d.launch
		h.reject(action)
		h.fails(t, "upnp error 701", "play-url", "--name", "Office", directURL)
		if d.stops != 1 || slices.Contains(h.requests, "Office GetTransportInfo") {
			t.Fatal(d.stops, h.requests)
		}
	}
}
