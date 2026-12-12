package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/steipete/sonoscli/internal/sonos"
	"github.com/steipete/sonoscli/internal/streamproxy"
)

type fakePlaylistClient struct {
	mu          sync.Mutex
	cleared     bool
	added       []string
	addedMeta   []string
	playedTrack int
	clearErr    error
	addErr      error
	playErr     error
	state       string
	polls       int
}

func (f *fakePlaylistClient) RemoveAllTracksFromQueue(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cleared = true
	return f.clearErr
}

func (f *fakePlaylistClient) AddURIToQueue(ctx context.Context, enqueuedURI, enqueuedMeta string, desiredFirstTrackNumber int, enqueueAsNext bool) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.added = append(f.added, enqueuedURI)
	f.addedMeta = append(f.addedMeta, enqueuedMeta)
	return len(f.added), f.addErr
}

func (f *fakePlaylistClient) PlayFromQueueTrack(ctx context.Context, oneBasedTrackNumber int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.playedTrack = oneBasedTrackNumber
	return f.playErr
}

func (f *fakePlaylistClient) GetTransportInfo(context.Context) (sonos.TransportInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.playedTrack == 0 {
		panic("polled before starting the queue")
	}
	f.polls++
	return sonos.TransportInfo{State: f.state}, nil
}

func TestPlayURLPlaylistCmdEnqueuesAllTracksAndPlaysFromFirst(t *testing.T) {
	flags := &rootFlags{Name: "Office", Timeout: 2 * time.Second, Format: formatJSON}
	cmd := newPlayURLCmd(flags)

	fake := &fakePlaylistClient{state: "PLAYING"}
	var gotCfg streamproxy.ServerConfig
	var stopped bool

	origTarget := newPlaylistTarget
	origLaunch := launchStreamDaemon
	origLocalIP := chooseLocalIP
	t.Cleanup(func() {
		newPlaylistTarget = origTarget
		launchStreamDaemon = origLaunch
		chooseLocalIP = origLocalIP
	})

	ytDLP := writeFakeYTDLPPlaylist(t, `NA	NA	Youtube	aaa	191	Alpha
NA	NA	Youtube	bbb	245.5	Bravo
`)
	newPlaylistTarget = func(ctx context.Context, flags *rootFlags) (playlistTarget, error) {
		return playlistTarget{client: fake, ip: "192.168.0.21"}, nil
	}
	chooseLocalIP = func(remoteIP string) (string, error) {
		return "192.168.0.25", nil
	}
	launchStreamDaemon = func(ctx context.Context, cfg streamproxy.ServerConfig, publicURL string) (streamDaemonInfo, error) {
		gotCfg = cfg
		return streamDaemonInfo{
			PID: 1234, PublicURL: publicURL, LogPath: "/tmp/streamd.log", stop: func() { stopped = true },
			health: func(context.Context) string { return streamproxy.HealthPlaying },
		}, nil
	}

	var output bytes.Buffer
	cmd.SetOut(&output)
	cmd.SetErr(newDiscardWriter())
	cmd.SetArgs([]string{"--yt-dlp", ytDLP, "--port", "8877", "https://music.youtube.com/playlist?list=foo"})
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	synctest.Test(t, func(t *testing.T) {
		if err := cmd.ExecuteContext(t.Context()); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	if !fake.cleared {
		t.Fatalf("expected RemoveAllTracksFromQueue to be called")
	}
	if len(fake.added) != 2 {
		t.Fatalf("AddURIToQueue calls = %d, want 2", len(fake.added))
	}
	for i, uri := range fake.added {
		if uri != "http://192.168.0.25:8877"+gotCfg.Tracks[i].Path || !strings.HasSuffix(uri, fmt.Sprintf("/track-%03d.mp3", i+1)) {
			t.Fatalf("queue URI %d = %q, daemon serves %q", i, uri, gotCfg.Tracks[i].Path)
		}
	}
	if fake.playedTrack != 1 {
		t.Fatalf("playedTrack = %d, want 1", fake.playedTrack)
	}
	if len(gotCfg.Tracks) != 2 {
		t.Fatalf("daemon Tracks = %d, want 2", len(gotCfg.Tracks))
	}
	if gotCfg.Tracks[0].Source.URL != "https://www.youtube.com/watch?v=aaa" {
		t.Fatalf("daemon track 0 source = %q", gotCfg.Tracks[0].Source.URL)
	}
	for _, track := range gotCfg.Tracks {
		if !track.Source.UseYTDLP || len(track.Source.InfoJSON) != 0 || !track.Source.IsFiniteTrack() {
			t.Fatalf("playlist track should leave extraction to the proxy and keep its duration: %+v", track.Source)
		}
	}
	if !strings.Contains(fake.addedMeta[0], "Alpha") {
		t.Fatalf("track 0 meta missing title: %q", fake.addedMeta[0])
	}
	if stopped {
		t.Fatal("daemon stopped after successful playlist playback")
	}
	var result struct {
		State string `json:"state"`
	}
	if err := json.Unmarshal(output.Bytes(), &result); err != nil || result.State != "PLAYING" || fake.polls != 1 {
		t.Fatalf("confirmed playlist output = %q, polls = %d, decode error = %v", output.Bytes(), fake.polls, err)
	}
}

func TestPlayURLPlaylistStopsDaemonOnFailure(t *testing.T) {
	rejected := errors.New("speaker rejected queue operation")
	const logPath = "/tmp/streamd.log"
	for _, tc := range []struct {
		name   string
		client *fakePlaylistClient
		want   string
	}{
		{"clear", &fakePlaylistClient{clearErr: rejected}, rejected.Error()},
		{"add", &fakePlaylistClient{addErr: rejected}, rejected.Error()},
		{"play", &fakePlaylistClient{playErr: rejected}, rejected.Error()},
		{"startup", &fakePlaylistClient{state: "STOPPED"}, "speaker stopped before audio started (daemon log: " + logPath + ")"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			origTarget, origLaunch, origLocalIP := newPlaylistTarget, launchStreamDaemon, chooseLocalIP
			t.Cleanup(func() {
				newPlaylistTarget, launchStreamDaemon, chooseLocalIP = origTarget, origLaunch, origLocalIP
			})
			newPlaylistTarget = func(context.Context, *rootFlags) (playlistTarget, error) {
				return playlistTarget{client: tc.client}, nil
			}
			chooseLocalIP = func(string) (string, error) { return "127.0.0.1", nil }
			var stops int
			launchStreamDaemon = func(context.Context, streamproxy.ServerConfig, string) (streamDaemonInfo, error) {
				return streamDaemonInfo{LogPath: logPath, stop: func() { stops++ }, health: func(context.Context) string { return streamproxy.HealthWaiting }}, nil
			}
			ytDLP := writeFakeYTDLPPlaylist(t, "NA\tNA\tYoutube\taaa\t191\tAlpha\n")

			cmd := newPlayURLCmd(&rootFlags{Name: "Office"})
			cmd.SetErr(newDiscardWriter())
			cmd.SetArgs([]string{"--yt-dlp", ytDLP, "--port", "8877", "https://music.youtube.com/playlist?list=foo"})
			synctest.Test(t, func(t *testing.T) {
				if err := cmd.ExecuteContext(t.Context()); err == nil || !strings.Contains(err.Error(), tc.want) || stops != 1 {
					t.Fatalf("play-url error = %v, daemon stops = %d", err, stops)
				}
			})
		})
	}
}

func TestPlayURLPlaylistCmdReturnsErrorWhenPlaylistEmpty(t *testing.T) {
	flags := &rootFlags{Name: "Office", Timeout: 2 * time.Second}
	cmd := newPlayURLCmd(flags)

	ytDLP := writeTestExecutable(t, "yt-dlp", "#!/bin/sh\nexit 0\n")

	cmd.SetOut(newDiscardWriter())
	cmd.SetErr(newDiscardWriter())
	cmd.SetArgs([]string{"--yt-dlp", ytDLP, "https://music.youtube.com/playlist?list=foo"})
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	err := cmd.ExecuteContext(context.Background())
	if err == nil || !strings.Contains(err.Error(), "no playlist items") {
		t.Fatalf("expected empty-playlist error, got %v", err)
	}
}

func TestPlayURLPlaylistCmdReturnsErrorWhenEnumerationFails(t *testing.T) {
	flags := &rootFlags{Name: "Office", Timeout: 2 * time.Second}
	cmd := newPlayURLCmd(flags)

	ytDLP := writeTestExecutable(t, "yt-dlp", "#!/bin/sh\necho boom >&2\nexit 1\n")

	cmd.SetOut(newDiscardWriter())
	cmd.SetErr(newDiscardWriter())
	cmd.SetArgs([]string{"--yt-dlp", ytDLP, "https://music.youtube.com/playlist?list=foo"})
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	if err := cmd.ExecuteContext(context.Background()); err == nil || !strings.Contains(err.Error(), "yt-dlp failed: boom") {
		t.Fatalf("expected playlist enumeration error, got %v", err)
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
