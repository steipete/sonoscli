package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/steipete/sonoscli/internal/jsonfile"
	"github.com/steipete/sonoscli/internal/sonos"
	"github.com/steipete/sonoscli/internal/streamproxy"
)

type fakePlayURLClient struct {
	fakeSourceClient
	poll func(context.Context) (sonos.TransportInfo, error)
}

func (c *fakePlayURLClient) GetTransportInfo(ctx context.Context) (sonos.TransportInfo, error) {
	return c.poll(ctx)
}

func TestPlayURLCmdStartsDaemonAndPlaysProxy(t *testing.T) {
	flags := &rootFlags{Name: "Office", Timeout: 2 * time.Second}
	cmd := newPlayURLCmd(flags)

	fake := &fakePlayURLClient{poll: func(context.Context) (sonos.TransportInfo, error) {
		return sonos.TransportInfo{State: "PLAYING"}, nil
	}}
	var gotCfg streamproxy.ServerConfig
	var gotPublicURL string
	var stopped bool

	origTarget := newPlayURLTarget
	origLaunch := launchStreamDaemon
	origLocalIP := chooseLocalIP
	t.Cleanup(func() {
		newPlayURLTarget = origTarget
		launchStreamDaemon = origLaunch
		chooseLocalIP = origLocalIP
	})
	newPlayURLTarget = func(ctx context.Context, flags *rootFlags) (playURLTarget, error) {
		return playURLTarget{client: fake, ip: "192.168.0.21"}, nil
	}
	chooseLocalIP = func(remoteIP string) (string, error) {
		return "192.168.0.25", nil
	}
	launchStreamDaemon = func(ctx context.Context, cfg streamproxy.ServerConfig, publicURL string) (streamDaemonInfo, error) {
		gotCfg = cfg
		gotPublicURL = publicURL
		return streamDaemonInfo{
			PID: 1234, PublicURL: publicURL, LogPath: "/tmp/streamd.log", stop: func() { stopped = true },
			health: func(context.Context) string { return streamproxy.HealthPlaying },
		}, nil
	}

	cmd.SetOut(newDiscardWriter())
	cmd.SetErr(newDiscardWriter())
	cmd.SetArgs([]string{"--resolver", "direct", "--port", "8877", "https://example.com/episode.mp3"})
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	synctest.Test(t, func(t *testing.T) {
		if err := cmd.ExecuteContext(t.Context()); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	if !regexp.MustCompile(`^/[A-Z2-7]{26}/Sonos%20CLI\.mp3$`).MatchString(gotCfg.Path) {
		t.Fatalf("proxy path can be guessed: %q", gotCfg.Path)
	}
	if gotPublicURL != "http://192.168.0.25:8877"+gotCfg.Path {
		t.Fatalf("unexpected public URL: %q", gotPublicURL)
	}
	if gotCfg.Source.URL != "https://example.com/episode.mp3" {
		t.Fatalf("unexpected source: %+v", gotCfg.Source)
	}
	if fake.uri != gotPublicURL {
		t.Fatalf("unexpected proxy URI: %q", fake.uri)
	}
	if !strings.Contains(fake.meta, "episode.mp3") {
		t.Fatalf("expected source title metadata, got %q", fake.meta)
	}
	if fake.playCalls != 1 {
		t.Fatalf("expected play once, got %d", fake.playCalls)
	}
	if stopped {
		t.Fatal("daemon stopped after successful playback")
	}
}

type rejectingPlayURLClient struct {
	setErr  error
	playErr error
}

func (c rejectingPlayURLClient) SetAVTransportURI(context.Context, string, string) error {
	return c.setErr
}

func (c rejectingPlayURLClient) Play(context.Context) error { return c.playErr }

func (rejectingPlayURLClient) GetTransportInfo(context.Context) (sonos.TransportInfo, error) {
	panic("poll after rejected playback")
}

func TestPlayURLConfirmsSingleStreamPlayback(t *testing.T) {
	const logPath = "/tmp/streamd.log"
	origTarget, origLaunch, origLocalIP := newPlayURLTarget, launchStreamDaemon, chooseLocalIP
	t.Cleanup(func() {
		newPlayURLTarget, launchStreamDaemon, chooseLocalIP = origTarget, origLaunch, origLocalIP
	})
	chooseLocalIP = func(string) (string, error) { return "127.0.0.1", nil }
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
				fake := &fakePlayURLClient{}
				var polls int
				fake.poll = func(ctx context.Context) (sonos.TransportInfo, error) {
					if fake.playCalls != 1 {
						t.Fatal("polled before Play")
					}
					switch {
					case tc.cancel:
						cancel()
						return sonos.TransportInfo{}, ctx.Err()
					case tc.pollError:
						return sonos.TransportInfo{}, errors.New("transport read failed")
					case tc.blockPoll && (len(tc.states) == 0 || polls > 0):
						<-ctx.Done()
						return sonos.TransportInfo{}, ctx.Err()
					default:
						state := tc.states[min(polls, len(tc.states)-1)]
						polls++
						return sonos.TransportInfo{State: state}, nil
					}
				}
				newPlayURLTarget = func(context.Context, *rootFlags) (playURLTarget, error) {
					return playURLTarget{client: fake, ip: "127.0.0.1"}, nil
				}
				var stops, healthPolls int
				launchStreamDaemon = func(context.Context, streamproxy.ServerConfig, string) (streamDaemonInfo, error) {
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

				cmd := newPlayURLCmd(&rootFlags{Name: "Office", Format: formatJSON})
				var out bytes.Buffer
				cmd.SetOut(&out)
				cmd.SetErr(newDiscardWriter())
				cmd.SetArgs([]string{"--port", "8877", "https://example.com/episode.mp3"})
				start := time.Now()
				err := cmd.ExecuteContext(ctx)
				if elapsed := time.Since(start); elapsed != tc.wantElapsed {
					t.Errorf("startup took %s, want %s", elapsed, tc.wantElapsed)
				}
				switch {
				case tc.cancel:
					if !errors.Is(err, context.Canceled) || stops != 1 {
						t.Fatalf("cancelled play-url = %v, daemon stops = %d", err, stops)
					}
				case tc.wantError != "":
					if err == nil || !strings.Contains(err.Error(), tc.wantError) ||
						!strings.Contains(err.Error(), logPath) || stops != 1 {
						t.Fatalf("stopped play-url = %v, daemon stops = %d", err, stops)
					}
				default:
					if err != nil || stops != 0 {
						t.Fatalf("play-url = %v, daemon stops = %d", err, stops)
					}
					var result map[string]any
					if err := json.Unmarshal(out.Bytes(), &result); err != nil || result["state"] != tc.wantState {
						t.Fatalf("output = %s, want state %q, decode error = %v", out.Bytes(), tc.wantState, err)
					}
				}
			})
		})
	}
}

func TestPlayURLStopsDaemonWhenSpeakerRejectsPlayback(t *testing.T) {
	rejected := errors.New("speaker rejected playback")
	for _, tc := range []struct {
		name   string
		client rejectingPlayURLClient
	}{
		{"SetAVTransportURI", rejectingPlayURLClient{setErr: rejected}},
		{"Play", rejectingPlayURLClient{playErr: rejected}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			origTarget, origLaunch, origLocalIP := newPlayURLTarget, launchStreamDaemon, chooseLocalIP
			t.Cleanup(func() {
				newPlayURLTarget, launchStreamDaemon, chooseLocalIP = origTarget, origLaunch, origLocalIP
			})
			newPlayURLTarget = func(context.Context, *rootFlags) (playURLTarget, error) {
				return playURLTarget{client: tc.client}, nil
			}
			chooseLocalIP = func(string) (string, error) { return "127.0.0.1", nil }
			var stops int
			launchStreamDaemon = func(context.Context, streamproxy.ServerConfig, string) (streamDaemonInfo, error) {
				return streamDaemonInfo{stop: func() { stops++ }}, nil
			}

			cmd := newPlayURLCmd(&rootFlags{Name: "Office"})
			cmd.SetErr(newDiscardWriter())
			cmd.SetArgs([]string{"--port", "8877", "https://example.com/episode.mp3"})
			if err := cmd.ExecuteContext(t.Context()); !errors.Is(err, rejected) || stops != 1 {
				t.Fatalf("play-url error = %v, daemon stops = %d", err, stops)
			}
		})
	}
}

func TestLaunchStreamProxyDaemonIsolatesAndRemovesConfigs(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("HOME", cache)
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("LocalAppData", cache)
	dir, err := streamProxyDir()
	if err != nil {
		t.Fatal(err)
	}

	ffmpeg := writeTestExecutable(t, "ffmpeg", "#!/bin/sh\necho 'ffmpeg version test'\n")
	health := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get(streamproxy.HealthTokenQuery) == "" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, "complete")
		}
	}))
	t.Cleanup(health.Close)

	original := streamDaemonCommand
	t.Cleanup(func() { streamDaemonCommand = original })
	paths := make(chan string, 2)
	proceed := make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	streamDaemonCommand = func(path string) (*exec.Cmd, error) {
		paths <- path
		select {
		case <-proceed:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return exec.Command("/bin/sleep", "30"), nil
	}

	type launchResult struct {
		daemon streamDaemonInfo
		err    error
	}
	results := make(chan launchResult, 2)
	sources := []string{"https://example.com/first.mp3", "https://example.com/second.mp3"}
	for _, source := range sources {
		go func() {
			daemon, err := launchStreamProxyDaemon(ctx, streamproxy.ServerConfig{
				Source:     streamproxy.Source{URL: source},
				FFmpegPath: ffmpeg,
			}, health.URL)
			results <- launchResult{daemon, err}
		}()
	}
	seenPaths := map[string]bool{}
	seenSources := map[string]bool{}
	for range sources {
		select {
		case path := <-paths:
			seenPaths[path] = true
			var cfg streamproxy.ServerConfig
			if err := jsonfile.Read(path, &cfg); err != nil {
				t.Errorf("read daemon config: %v", err)
			}
			seenSources[cfg.Source.URL] = true
		case <-ctx.Done():
			t.Error(ctx.Err())
		}
	}
	close(proceed)
	for range sources {
		result := <-results
		if result.err != nil {
			t.Errorf("launch daemon: %v", result.err)
		} else {
			if result.daemon.health(ctx) != streamproxy.HealthComplete {
				t.Error("daemon did not report completion through its token-protected health endpoint")
			}
			stopping := time.Now()
			result.daemon.stop() // returns once the process is gone
			if elapsed := time.Since(stopping); elapsed > 2*time.Second {
				t.Errorf("daemon ignored SIGTERM and was killed after %s", elapsed)
			}
		}
	}
	if len(seenPaths) != len(sources) || !seenSources[sources[0]] || !seenSources[sources[1]] {
		t.Errorf("parallel launches shared config: paths=%v sources=%v", seenPaths, seenSources)
	}
	assertOnlyStreamDaemonLog(t, dir)

	streamDaemonCommand = func(string) (*exec.Cmd, error) {
		return exec.Command("/bin/sh", "-c", "exit 1"), nil
	}
	daemon, err := launchStreamProxyDaemon(ctx, streamproxy.ServerConfig{FFmpegPath: ffmpeg}, health.URL)
	if err == nil {
		defer daemon.stop()
		t.Fatal("launch unexpectedly succeeded")
	}
	if !strings.Contains(err.Error(), "stream proxy exited before readiness") {
		t.Fatalf("launch error = %v, want child exit error", err)
	}
	assertOnlyStreamDaemonLog(t, dir)
}

func TestStreamProxyHealth(t *testing.T) {
	t.Parallel()

	health := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/waiting", "/playing":
			_, _ = io.WriteString(w, strings.TrimPrefix(r.URL.Path, "/"))
		case "/redirect":
			http.Redirect(w, r, "/complete", http.StatusTemporaryRedirect)
		case "/bad-status":
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, "complete")
		case "/extra":
			_, _ = io.WriteString(w, "complete extra")
		default:
			_, _ = io.WriteString(w, "complete")
		}
	}))
	t.Cleanup(health.Close)
	for _, tc := range []struct{ path, want string }{
		{"/waiting", "waiting"},
		{"/playing", "playing"},
		{"/complete", "complete"},
		{"/redirect", "waiting"},
		{"/bad-status", "waiting"},
		{"/extra", "waiting"},
	} {
		if got := streamProxyHealth(t.Context(), health.URL+tc.path); got != tc.want {
			t.Errorf("health for %s = %q, want %q", tc.path, got, tc.want)
		}
	}
	health.Close()
	if got := streamProxyHealth(t.Context(), health.URL); got != streamproxy.HealthWaiting {
		t.Errorf("unreachable daemon health = %q, want waiting", got)
	}
}

func assertOnlyStreamDaemonLog(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "streamd.log" {
		t.Errorf("files after launch = %v, %v, want only streamd.log", entries, err)
	}
}

func TestLaunchStreamProxyDaemonFailsBeforeSpawnForMissingFFmpeg(t *testing.T) {
	t.Parallel()

	missingFFmpeg := filepath.Join(t.TempDir(), "missing-ffmpeg")
	_, err := launchStreamProxyDaemon(context.Background(), streamproxy.ServerConfig{
		Source:     streamproxy.Source{URL: "https://example.com/episode.mp3"},
		FFmpegPath: missingFFmpeg,
	}, "http://127.0.0.1:1/Sonos%20CLI.mp3")
	if err == nil {
		t.Fatalf("expected missing ffmpeg error")
	}
	if !strings.Contains(err.Error(), "ffmpeg preflight failed") {
		t.Fatalf("expected ffmpeg preflight error, got %v", err)
	}
}

func TestStreamProxyHealthURL(t *testing.T) {
	t.Parallel()

	got, err := streamProxyHealthURL("http://192.168.0.25:8877/Sonos%20CLI.mp3", "abc123")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "http://192.168.0.25:8877/healthz?token=abc123" {
		t.Fatalf("health URL = %q", got)
	}
}

func TestWaitForStreamProxyDetectsChildExitDespiteHealthyOldDaemon(t *testing.T) {
	t.Parallel()

	oldDaemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(oldDaemon.Close)

	procExited := make(chan error, 1)
	procExited <- errors.New("listen tcp: bind: address already in use")

	err := waitForStreamProxy(context.Background(), oldDaemon.URL, procExited, time.Second)
	if err == nil {
		t.Fatalf("expected child exit error")
	}
	if !strings.Contains(err.Error(), "stream proxy exited before readiness") {
		t.Fatalf("unexpected error: %v", err)
	}
}
