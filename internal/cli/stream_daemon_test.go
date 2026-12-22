package cli

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/steipete/sonoscli/internal/jsonfile"
	"github.com/steipete/sonoscli/internal/streamproxy"
)

func TestLaunchStreamProxyDaemonIsolatesAndRemovesConfigs(t *testing.T) {
	t.Parallel()
	a := &app{cacheDir: t.TempDir()}
	dir := filepath.Join(a.cacheDir, "stream-daemon")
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

	paths := make(chan string, 2)
	proceed := make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	a.daemonCommand = func(path string) (*exec.Cmd, error) {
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
			daemon, err := a.launchStreamProxyDaemon(ctx, streamproxy.ServerConfig{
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

	a.daemonCommand = func(string) (*exec.Cmd, error) {
		return exec.Command("/bin/sh", "-c", "exit 1"), nil
	}
	daemon, err := a.launchStreamProxyDaemon(ctx, streamproxy.ServerConfig{FFmpegPath: ffmpeg}, health.URL)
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
	_, err := (&app{}).launchStreamProxyDaemon(t.Context(), streamproxy.ServerConfig{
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

	got, err := streamProxyHealthURL("http://192.0.2.25:8877/Sonos%20CLI.mp3", "abc123")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "http://192.0.2.25:8877/healthz?token=abc123" {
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

	err := waitForStreamProxy(t.Context(), oldDaemon.URL, procExited, time.Second)
	if err == nil {
		t.Fatalf("expected child exit error")
	}
	if !strings.Contains(err.Error(), "stream proxy exited before readiness") {
		t.Fatalf("unexpected error: %v", err)
	}
}
