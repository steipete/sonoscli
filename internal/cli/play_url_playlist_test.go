package cli

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/steipete/sonoscli/internal/streamproxy"
)

type fakePlaylistClient struct {
	mu          sync.Mutex
	cleared     bool
	added       []string
	addedMeta   []string
	playedTrack int
}

func (f *fakePlaylistClient) RemoveAllTracksFromQueue(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cleared = true
	return nil
}

func (f *fakePlaylistClient) AddURIToQueue(ctx context.Context, enqueuedURI, enqueuedMeta string, desiredFirstTrackNumber int, enqueueAsNext bool) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.added = append(f.added, enqueuedURI)
	f.addedMeta = append(f.addedMeta, enqueuedMeta)
	return len(f.added), nil
}

func (f *fakePlaylistClient) PlayFromQueueTrack(ctx context.Context, oneBasedTrackNumber int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.playedTrack = oneBasedTrackNumber
	return nil
}

func TestPlayURLPlaylistCmdEnqueuesAllTracksAndPlaysFromFirst(t *testing.T) {
	flags := &rootFlags{Name: "Office", Timeout: 2 * time.Second}
	cmd := newPlayURLCmd(flags)

	fake := &fakePlaylistClient{}
	var gotCfg streamproxy.ServerConfig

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
		return streamDaemonInfo{PID: 1234, PublicURL: publicURL, LogPath: "/tmp/streamd.log"}, nil
	}

	cmd.SetOut(newDiscardWriter())
	cmd.SetErr(newDiscardWriter())
	cmd.SetArgs([]string{"--yt-dlp", ytDLP, "--port", "8877", "https://music.youtube.com/playlist?list=foo"})
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !fake.cleared {
		t.Fatalf("expected RemoveAllTracksFromQueue to be called")
	}
	if len(fake.added) != 2 {
		t.Fatalf("AddURIToQueue calls = %d, want 2", len(fake.added))
	}
	if fake.added[0] != "http://192.168.0.25:8877/track-001.mp3" || fake.added[1] != "http://192.168.0.25:8877/track-002.mp3" {
		t.Fatalf("unexpected queue URIs: %+v", fake.added)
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
	if !strings.Contains(fake.addedMeta[0], "Alpha") {
		t.Fatalf("track 0 meta missing title: %q", fake.addedMeta[0])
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
