package streamproxy

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/steipete/sonoscli/internal/ytdlp"
)

func TestPlaylistPreparesTwoTracksThenLooksAheadOnGet(t *testing.T) {
	infoDir := t.TempDir()
	t.Setenv("TMPDIR", infoDir)
	ytDLP := fakePreparationYTDLP(t)
	_, baseURL, stop := startPreparationTestProxy(t, ytDLP)

	waitForPreparationTest(t, "first two info files", func() bool {
		return preparedInfoFiles(t, infoDir) == 2
	})
	if _, err := os.Stat(ytDLP + ".resolves.3"); !os.IsNotExist(err) {
		t.Fatalf("track 3 should still be unprepared: %v", err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	body, err := requestPreparationTestTrack(ctx, http.MethodHead, baseURL+"/3.mp3")
	if err != nil || body != "" {
		t.Fatalf("HEAD for track 3 = %q, %v", body, err)
	}
	if _, err := os.Stat(ytDLP + ".resolves.3"); !os.IsNotExist(err) {
		t.Fatalf("HEAD should not prepare track 3: %v", err)
	}
	body, err = requestPreparationTestTrack(ctx, http.MethodGet, baseURL+"/2.mp3")
	if err != nil || !strings.Contains(body, `"track":"2"`) {
		t.Fatalf("track 2 did not use its prepared info file: %q, %v", body, err)
	}
	waitForPreparationTest(t, "third info file", func() bool {
		return preparedInfoFiles(t, infoDir) == 3
	})
	for _, track := range []string{"1", "2", "3"} {
		assertPreparationCount(t, ytDLP, track, "resolve\n")
	}
	stop()
	if count := preparedInfoFiles(t, infoDir); count != 0 {
		t.Fatalf("%d private info files left after shutdown", count)
	}
}

func TestConcurrentPlaylistRequestsKeepPreparationAfterProbeCancellation(t *testing.T) {
	t.Parallel()

	ytDLP := fakePreparationYTDLP(t)
	gate := ytDLP + ".block.3"
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	srv, baseURL, _ := startPreparationTestProxy(t, ytDLP)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	probeCtx, cancelProbe := context.WithCancel(ctx)
	defer cancelProbe()
	probe := make(chan error, 1)
	go func() {
		_, err := requestPreparationTestTrack(probeCtx, http.MethodGet, baseURL+"/3.mp3")
		probe <- err
	}()
	waitForPreparationTest(t, "track 3 extraction to start", func() bool {
		_, err := os.Stat(ytDLP + ".resolves.3")
		return err == nil
	})
	body, err := requestPreparationTestTrack(ctx, http.MethodHead, baseURL+"/3.mp3")
	if err != nil || body != "" {
		t.Fatalf("HEAD waited for the blocked extraction: %q, %v", body, err)
	}
	cancelProbe()
	if err := <-probe; err == nil {
		t.Fatal("cancelled probe received a response")
	}
	waitForPreparationTest(t, "cancelled probe to disconnect", func() bool {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		return srv.active == 0
	})

	results := make(chan error, 2)
	for range cap(results) {
		go func() {
			body, err := requestPreparationTestTrack(ctx, http.MethodGet, baseURL+"/3.mp3")
			if err == nil && !strings.Contains(body, `"track":"3"`) {
				err = fmt.Errorf("track 3 did not use prepared info: %q", body)
			}
			results <- err
		}()
	}
	waitForPreparationTest(t, "both GETs to wait on the extraction", func() bool {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		return srv.active == cap(results)
	})
	if err := os.Remove(gate); err != nil {
		t.Fatal(err)
	}
	for range cap(results) {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	assertPreparationCount(t, ytDLP, "3", "resolve\n")
}

func TestPlaylistPreparationFailureFallsBackAndCanRetry(t *testing.T) {
	t.Parallel()

	ytDLP := fakePreparationYTDLP(t)
	fail := ytDLP + ".fail.2"
	if err := os.WriteFile(fail, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, baseURL, _ := startPreparationTestProxy(t, ytDLP)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	body, err := requestPreparationTestTrack(ctx, http.MethodGet, baseURL+"/2.mp3")
	if err != nil || body != "URL fallback for 2" {
		t.Fatalf("fallback = %q, %v", body, err)
	}
	assertPreparationCount(t, ytDLP, "2", "resolve\n")

	if err := os.Remove(fail); err != nil {
		t.Fatal(err)
	}
	body, err = requestPreparationTestTrack(ctx, http.MethodGet, baseURL+"/2.mp3")
	if err != nil || !strings.Contains(body, `"track":"2"`) {
		t.Fatalf("retry did not use newly prepared info: %q, %v", body, err)
	}
	assertPreparationCount(t, ytDLP, "2", "resolve\nresolve\n")
}

func TestStalledPlaylistPreparationFinishesBeforeServerContext(t *testing.T) {
	t.Parallel()

	ytDLP := fakePreparationYTDLP(t)
	gate := ytDLP + ".block.1"
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ytDLP+".wrapper.1", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	attempt := &extraction{done: make(chan struct{})}
	go attempt.run(ctx, ytdlp.Runner{Path: ytDLP}, Source{URL: "https://example.com/track/1"}, 250*time.Millisecond)
	select {
	case <-attempt.done:
		if attempt.path != "" {
			t.Errorf("stalled extraction produced info: %q", attempt.path)
		}
	case <-time.After(2 * time.Second):
		t.Error("stalled extraction did not finish while its child held the output pipes")
		cancel()
	}
	if err := os.Remove(gate); err != nil {
		t.Fatal(err)
	}
	<-attempt.done
}

func fakePreparationYTDLP(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "yt-dlp")
	script := `#!/bin/sh
if [ "$5" = "-j" ]; then
  track="${7##*/}"
  printf 'resolve\n' >> "$0.resolves.$track"
  if [ -f "$0.wrapper.$track" ]; then
    (while [ -f "$0.block.$track" ]; do sleep 0.01; done) &
    wait
    exit 1
  fi
  while [ -f "$0.block.$track" ]; do sleep 0.01; done
  if [ -f "$0.fail.$track" ]; then
    printf 'extraction failed\n' >&2
    exit 1
  fi
  printf '{"url":"https://media.example/audio","track":"%s"}\n' "$track"
elif [ "${10}" = "--load-info-json" ]; then
  exec /bin/cat "${11}"
elif [ "${10}" = "--" ]; then
  printf 'URL fallback for %s' "${11##*/}"
else
  exit 1
fi
`
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func startPreparationTestProxy(t *testing.T, ytDLP string) (*Server, string, func()) {
	t.Helper()
	addr := "127.0.0.1:" + freeTestTCPPort(t)
	cfg := ServerConfig{Addr: addr, YTDLPPath: ytDLP, FFmpegPath: fakeFFmpegEchoStdin(t)}
	for i := 1; i <= 3; i++ {
		cfg.Tracks = append(cfg.Tracks, Track{
			Path: fmt.Sprintf("/%d.mp3", i),
			Source: Source{
				URL:             fmt.Sprintf("https://example.com/track/%d", i),
				UseYTDLP:        true,
				DurationSeconds: 60,
			},
		})
	}
	srv := NewServer(cfg)
	baseURL, stop := startStreamTestProxy(t, srv)
	return srv, baseURL, stop
}

func startStreamTestProxy(t *testing.T, srv *Server) (string, func()) {
	t.Helper()
	baseURL := "http://" + srv.cfg.Addr
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx) }()
	stop := sync.OnceFunc(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(2 * time.Second):
			t.Error("proxy did not exit")
		}
	})
	t.Cleanup(stop)
	readyCtx, cancelReady := context.WithTimeout(ctx, 2*time.Second)
	defer cancelReady()
	waitForPreparationTest(t, "proxy readiness", func() bool {
		_, err := requestPreparationTestTrack(readyCtx, http.MethodHead, baseURL+HealthPath)
		return err == nil
	})
	return baseURL, stop
}

func waitForPreparationTest(t *testing.T, what string, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func requestPreparationTestTrack(ctx context.Context, method, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	return string(body), err
}

func preparedInfoFiles(t *testing.T, dir string) int {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "sonoscli-info-*.json"))
	if err != nil {
		t.Fatal(err)
	}
	return len(files)
}

func assertPreparationCount(t *testing.T, ytDLP, track, want string) {
	t.Helper()
	calls, err := os.ReadFile(ytDLP + ".resolves." + track)
	if err != nil || string(calls) != want {
		t.Fatalf("track %s extraction calls = %q, %v, want %q", track, calls, err, want)
	}
}
