package streamproxy

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestICYBlock(t *testing.T) {
	t.Parallel()

	block := icyBlock("A Title", "https://example.com")
	if len(block) == 0 {
		t.Fatalf("expected block")
	}
	if (len(block)-1)%16 != 0 {
		t.Fatalf("block should be padded to 16-byte chunks, len=%d", len(block))
	}
	if int(block[0])*16 != len(block)-1 {
		t.Fatalf("length byte mismatch")
	}
	if !bytes.Contains(block, []byte("StreamTitle='A Title';")) {
		t.Fatalf("missing title in %q", string(block))
	}
}

func TestPreflightFailsForMissingFFmpeg(t *testing.T) {
	t.Parallel()

	missingFFmpeg := filepath.Join(t.TempDir(), "missing-ffmpeg")
	srv := NewServer(ServerConfig{FFmpegPath: missingFFmpeg})
	if err := srv.Preflight(context.Background()); err == nil {
		t.Fatalf("expected missing ffmpeg error")
	}
}

func TestHeadHonorsICYMetadataRequest(t *testing.T) {
	t.Parallel()

	srv := NewServer(ServerConfig{
		Source: Source{URL: "https://example.com/episode.mp3", Title: "Episode"},
	})
	req := httptest.NewRequest(http.MethodHead, "/stream.mp3", nil)
	req.Header.Set("Icy-MetaData", "1")
	rec := httptest.NewRecorder()

	srv.handleTrackStream(rec, req, srv.cfg.Tracks[0], nil)

	if got := rec.Result().Header.Get("icy-metaint"); got != "8192" {
		t.Fatalf("icy-metaint = %q, want 8192", got)
	}
}

func TestHealthEndpoint(t *testing.T) {
	t.Parallel()

	srv := NewServer(ServerConfig{HealthToken: "abc123"})
	req := httptest.NewRequest(http.MethodHead, HealthPath+"?"+HealthTokenQuery+"=abc123", nil)
	rec := httptest.NewRecorder()

	srv.handleHealth(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if got := rec.Result().Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("cache-control = %q, want no-store", got)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("unexpected HEAD body %q", rec.Body.String())
	}
}

func TestHealthEndpointReportsAllTrackCompletions(t *testing.T) {
	t.Parallel()

	srv := NewServer(ServerConfig{HealthToken: "abc123", Tracks: []Track{{Path: "/first"}, {Path: "/second"}}})
	for _, tc := range []struct{ completed, want string }{
		{"/first", "waiting"},
		{"/second", "complete"},
	} {
		srv.completed[tc.completed] = true
		req := httptest.NewRequest(http.MethodGet, HealthPath+"?token=abc123", nil)
		rec := httptest.NewRecorder()
		srv.handleHealth(rec, req)
		if rec.Code != http.StatusOK || rec.Body.String() != tc.want {
			t.Fatalf("health = %d %q, want 200 %q", rec.Code, rec.Body.String(), tc.want)
		}
	}
}

func TestHealthEndpointRejectsWrongToken(t *testing.T) {
	t.Parallel()

	srv := NewServer(ServerConfig{HealthToken: "abc123"})
	req := httptest.NewRequest(http.MethodHead, HealthPath+"?"+HealthTokenQuery+"=wrong", nil)
	rec := httptest.NewRecorder()

	srv.handleHealth(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestHealthEndpointRejectsMethod(t *testing.T) {
	t.Parallel()

	srv := NewServer(ServerConfig{})
	req := httptest.NewRequest(http.MethodPost, HealthPath, nil)
	rec := httptest.NewRecorder()

	srv.handleHealth(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
}

func TestHandleStreamCopiesFFmpegOutput(t *testing.T) {
	t.Parallel()

	ffmpeg := fakeFFmpeg(t, "hello stream")
	srv := NewServer(ServerConfig{
		Source:     Source{URL: "https://example.com/episode.mp3", InputURL: "https://example.com/episode.mp3"},
		FFmpegPath: ffmpeg,
	})
	req := httptest.NewRequest(http.MethodGet, "/stream.mp3", nil)
	rec := httptest.NewRecorder()

	srv.handleTrackStream(rec, req, srv.cfg.Tracks[0], nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d body=%q", rec.Code, http.StatusOK, rec.Body.String())
	}
	if got := strings.TrimSuffix(rec.Body.String(), "\n"); got != "hello stream" {
		t.Fatalf("body = %q", got)
	}
}

func TestHandleStreamFallsBackToSourceURLWhenInputURLEmpty(t *testing.T) {
	t.Parallel()

	ffmpeg := fakeFFmpeg(t, "url-fallback output")
	srv := NewServer(ServerConfig{
		Source:     Source{URL: "https://example.com/episode.mp3"},
		FFmpegPath: ffmpeg,
	})
	req := httptest.NewRequest(http.MethodGet, "/stream.mp3", nil)
	rec := httptest.NewRecorder()

	srv.handleTrackStream(rec, req, srv.cfg.Tracks[0], nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d body=%q", rec.Code, http.StatusOK, rec.Body.String())
	}
	if got := strings.TrimSuffix(rec.Body.String(), "\n"); got != "url-fallback output" {
		t.Fatalf("body = %q", got)
	}
}

func TestHandleStreamPipesYTDLPThroughFFmpeg(t *testing.T) {
	t.Parallel()

	ffmpeg := fakeFFmpegEchoStdin(t)
	ytDLP := filepath.Join(t.TempDir(), "yt-dlp")
	script := `#!/bin/sh
[ "$#" -eq 11 ] && [ "$6" = "-o" ] && [ "$7" = "-" ] && [ "$8" = "--ffmpeg-location" ] &&
  [ "${10}" = "--" ] && [ "${11}" = "--version" ] || exit 1
printf '%s' 'downloaded media'
`
	if err := os.WriteFile(ytDLP, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake yt-dlp: %v", err)
	}
	srv := NewServer(ServerConfig{
		Source:     Source{URL: "--version", UseYTDLP: true},
		FFmpegPath: ffmpeg,
		YTDLPPath:  ytDLP,
	})
	req := httptest.NewRequest(http.MethodGet, "/stream.mp3", nil)
	rec := httptest.NewRecorder()

	srv.handleTrackStream(rec, req, srv.cfg.Tracks[0], nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d body=%q", rec.Code, http.StatusOK, rec.Body.String())
	}
	if got := rec.Body.String(); got != "downloaded media" {
		t.Fatalf("expected yt-dlp output piped through ffmpeg in body, got %q", got)
	}
}

func TestServeReusesResolvedInfoForProbeAndPlayback(t *testing.T) {
	t.Parallel()

	const infoJSON = "{ \"url\": \"https://cdn.example/audio\", \"extra\": true }\n"
	ytDLP := filepath.Join(t.TempDir(), "yt-dlp")
	script := `#!/bin/sh
if [ "$5" = "-j" ]; then
  printf '%s\n' resolve >> "$0.calls"
  cat <<'JSON'
` + infoJSON + `JSON
  exit
fi
[ "$#" -eq 11 ] && [ "${10}" = "--load-info-json" ] || exit 1
printf '%s\n' "${11}" >> "$0.calls"
printf '%s' 'audio'
`
	if err := os.WriteFile(ytDLP, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	src, err := (Resolver{YTDLPPath: ytDLP}).Resolve(t.Context(), "https://example.com/video", "yt-dlp")
	if err != nil {
		t.Fatal(err)
	}
	addr := "127.0.0.1:" + freeTestTCPPort(t)
	cfg := ServerConfig{Addr: addr, Source: src, YTDLPPath: ytDLP, FFmpegPath: fakeFFmpegEchoStdin(t), HealthToken: "test-token"}
	srv := NewServer(cfg)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx) }()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+DefaultPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	var probe *http.Response
	for {
		probe, err = http.DefaultClient.Do(req)
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("connect to proxy: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	probeAudio, probeErr := io.ReadAll(probe.Body)
	_ = probe.Body.Close()
	if probeErr != nil || string(probeAudio) != "audio" {
		t.Fatalf("probe audio = %q, %v", probeAudio, probeErr)
	}

	calls, err := os.ReadFile(ytDLP + ".calls")
	paths := strings.Split(strings.TrimSuffix(string(calls), "\n"), "\n")
	if err != nil || len(paths) != 2 || paths[0] != "resolve" {
		t.Fatalf("resolve and probe calls = %q, %v", calls, err)
	}
	infoPath := paths[1]
	info, err := os.ReadFile(infoPath)
	if err != nil || string(info) != infoJSON {
		t.Fatalf("saved info = %q, %v", info, err)
	}
	stat, err := os.Stat(infoPath)
	if err != nil {
		t.Fatal(err)
	}
	if stat.Mode().Perm() != 0o600 {
		t.Fatalf("info file mode = %o", stat.Mode().Perm())
	}

	healthReq, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+HealthPath+"?token=test-token", nil)
	if err != nil {
		t.Fatal(err)
	}
	health, err := http.DefaultClient.Do(healthReq)
	if err != nil {
		t.Fatal(err)
	}
	status, err := io.ReadAll(health.Body)
	_ = health.Body.Close()
	if err != nil || health.StatusCode != http.StatusOK || string(status) != "complete" {
		t.Fatalf("health after probe = %d %q, %v", health.StatusCode, status, err)
	}

	playback, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = playback.Body.Close() }()
	body, err := io.ReadAll(playback.Body)
	if err != nil || string(body) != "audio" {
		t.Fatalf("playback audio = %q, %v", body, err)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("proxy did not exit after cancellation")
	}
	calls, err = os.ReadFile(ytDLP + ".calls")
	if err != nil || string(calls) != "resolve\n"+infoPath+"\n"+infoPath+"\n" {
		t.Fatalf("expected exactly one resolve and two downloads from the same file, got %q, %v", calls, err)
	}
	if _, err := os.Stat(infoPath); !os.IsNotExist(err) {
		t.Fatalf("info file should have been removed, stat error = %v", err)
	}
}

func TestCompletionRequiresAudioAndSuccessfulFFmpeg(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ name, script, want string }{
		{"empty", "exit 0", "waiting"},
		{"failed after output", "printf audio; exit 1", "playing"},
		{"successful", "printf audio", "complete"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ffmpeg := filepath.Join(t.TempDir(), "ffmpeg")
			if err := os.WriteFile(ffmpeg, []byte("#!/bin/sh\n"+tc.script+"\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			srv := NewServer(ServerConfig{FFmpegPath: ffmpeg})
			req := httptest.NewRequest(http.MethodGet, DefaultPath, nil)
			req.Header.Set("Icy-MetaData", "1")
			srv.handleTrackStream(httptest.NewRecorder(), req, srv.cfg.Tracks[0], nil)
			rec := httptest.NewRecorder()
			srv.handleHealth(rec, httptest.NewRequest(http.MethodGet, HealthPath, nil))
			if rec.Body.String() != tc.want {
				t.Fatalf("health = %q, want %q", rec.Body.String(), tc.want)
			}
		})
	}
}

func TestFFmpegEarlyExitReleasesDownloaderPipe(t *testing.T) {
	t.Parallel()

	ytDLP := filepath.Join(t.TempDir(), "yt-dlp")
	if err := os.WriteFile(ytDLP, []byte("#!/bin/sh\nexec /bin/cat /dev/zero\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := ServerConfig{
		Source:     Source{URL: "https://example.com/video", UseYTDLP: true},
		FFmpegPath: fakeFFmpeg(t, "partial audio"),
		YTDLPPath:  ytDLP,
	}
	srv := NewServer(cfg)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, DefaultPath, nil)
	rec := httptest.NewRecorder()
	srv.handleTrackStream(rec, req, srv.cfg.Tracks[0], nil)
	if ctx.Err() != nil || rec.Body.String() != "partial audio\n" {
		t.Fatalf("stream failed to return promptly: body = %q, context = %v", rec.Body.String(), ctx.Err())
	}
	if srv.completed[DefaultPath] {
		t.Fatal("partial audio was marked complete")
	}
}

func TestHandleStreamRetriesEmptyInfoDownload(t *testing.T) {
	t.Parallel()

	ytDLP := filepath.Join(t.TempDir(), "yt-dlp")
	infoPath := filepath.Join(t.TempDir(), "info.json")
	if err := os.WriteFile(infoPath, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
[ "$#" -eq 11 ] || exit 1
case "${10}" in
  --load-info-json)
    [ -f "${11}" ] || exit 1
    printf '%s\n' info >> "$0.calls"
    exit 1
    ;;
  --)
    [ "${11}" = "https://example.com/video" ] || exit 1
    printf '%s\n' url >> "$0.calls"
    printf '%s' 'fresh audio'
    ;;
esac
`
	if err := os.WriteFile(ytDLP, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	ffmpeg := filepath.Join(t.TempDir(), "ffmpeg")
	script = `#!/bin/sh
case " $* " in
  *" -id3v2_version 0 -write_xing 0 "*) ;;
  *) printf '%s' ID3 ;;
esac
exec /bin/cat
`
	if err := os.WriteFile(ffmpeg, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := ServerConfig{
		Source:     Source{URL: "https://example.com/video", UseYTDLP: true},
		FFmpegPath: ffmpeg,
		YTDLPPath:  ytDLP,
	}
	srv := NewServer(cfg)
	req := httptest.NewRequest(http.MethodGet, DefaultPath, nil)
	rec := httptest.NewRecorder()
	srv.handleTrackStream(rec, req, srv.cfg.Tracks[0], func(context.Context) string { return infoPath })

	if rec.Code != http.StatusOK || rec.Body.String() != "fresh audio" {
		t.Fatalf("fallback response = %d %q", rec.Code, rec.Body.String())
	}
	calls, err := os.ReadFile(ytDLP + ".calls")
	if err != nil || string(calls) != "info\nurl\n" {
		t.Fatalf("download calls = %q, %v", calls, err)
	}
}

func TestHandleStreamErrors(t *testing.T) {
	t.Parallel()

	t.Run("method", func(t *testing.T) {
		srv := NewServer(ServerConfig{})
		req := httptest.NewRequest(http.MethodPost, "/stream.mp3", nil)
		rec := httptest.NewRecorder()
		srv.handleTrackStream(rec, req, srv.cfg.Tracks[0], nil)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
		}
	})

	t.Run("resolve", func(t *testing.T) {
		srv := NewServer(ServerConfig{
			Source:    Source{URL: "https://example.com/page", UseYTDLP: true},
			YTDLPPath: filepath.Join(t.TempDir(), "missing-yt-dlp"),
		})
		req := httptest.NewRequest(http.MethodGet, "/stream.mp3", nil)
		rec := httptest.NewRecorder()
		srv.handleTrackStream(rec, req, srv.cfg.Tracks[0], nil)
		if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
			t.Fatalf("response = %d %q, want 200 and closed body", rec.Code, rec.Body.String())
		}
	})

	t.Run("ffmpeg", func(t *testing.T) {
		srv := NewServer(ServerConfig{
			Source:     Source{URL: "https://example.com/episode.mp3", InputURL: "https://example.com/episode.mp3"},
			FFmpegPath: filepath.Join(t.TempDir(), "missing-ffmpeg"),
		})
		req := httptest.NewRequest(http.MethodGet, "/stream.mp3", nil)
		rec := httptest.NewRecorder()
		srv.handleTrackStream(rec, req, srv.cfg.Tracks[0], nil)
		if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
			t.Fatalf("response = %d %q, want 200 and closed body", rec.Code, rec.Body.String())
		}
	})

	t.Run("ffmpeg_with_ytdlp_running", func(t *testing.T) {
		srv := NewServer(ServerConfig{
			Source:     Source{URL: "https://example.com/page", UseYTDLP: true},
			YTDLPPath:  fakeYTDLP(t),
			FFmpegPath: filepath.Join(t.TempDir(), "missing-ffmpeg"),
		})
		req := httptest.NewRequest(http.MethodGet, "/stream.mp3", nil)
		rec := httptest.NewRecorder()
		srv.handleTrackStream(rec, req, srv.cfg.Tracks[0], nil)
		if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
			t.Fatalf("response = %d %q, want 200 and closed body", rec.Code, rec.Body.String())
		}
	})
}

func TestHandleStreamWritesICYMetadata(t *testing.T) {
	t.Parallel()

	audio := strings.Repeat("a", ICYMetaInterval)
	ffmpeg := fakeFFmpeg(t, audio)
	srv := NewServer(ServerConfig{
		Source:     Source{URL: "https://example.com/episode.mp3", InputURL: "https://example.com/episode.mp3", Title: "Episode"},
		FFmpegPath: ffmpeg,
	})
	req := httptest.NewRequest(http.MethodGet, "/stream.mp3", nil)
	req.Header.Set("Icy-MetaData", "1")
	rec := httptest.NewRecorder()

	srv.handleTrackStream(rec, req, srv.cfg.Tracks[0], nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d body=%q", rec.Code, http.StatusOK, rec.Body.String())
	}
	if got := rec.Result().Header.Get("icy-metaint"); got != "8192" {
		t.Fatalf("icy-metaint = %q, want 8192", got)
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte("StreamTitle='Episode';")) {
		t.Fatalf("expected ICY metadata in body")
	}
}

func TestHandleStreamFiniteTrackIgnoresICYMetadataRequest(t *testing.T) {
	t.Parallel()

	ffmpeg := fakeFFmpeg(t, "finite body")
	srv := NewServer(ServerConfig{
		Source: Source{
			URL:             "https://example.com/track.mp3",
			InputURL:        "https://example.com/track.mp3",
			Title:           "Finite",
			DurationSeconds: 60,
		},
		FFmpegPath: ffmpeg,
	})
	req := httptest.NewRequest(http.MethodGet, "/stream.mp3", nil)
	req.Header.Set("Icy-MetaData", "1")
	rec := httptest.NewRecorder()

	srv.handleTrackStream(rec, req, srv.cfg.Tracks[0], nil)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d body=%q", rec.Code, http.StatusOK, rec.Body.String())
	}
	if got := rec.Result().Header.Get("icy-metaint"); got != "" {
		t.Fatalf("icy-metaint = %q, want empty", got)
	}
	if bytes.Contains(rec.Body.Bytes(), []byte("StreamTitle=")) {
		t.Fatalf("finite track body was ICY-framed: %q", rec.Body.String())
	}
	if got := rec.Body.String(); got != "finite body\n" {
		t.Fatalf("body = %q, want raw ffmpeg output", got)
	}
}

func TestWriteRawHeadersSanitizesValues(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	rw := bufio.NewReadWriter(bufio.NewReader(bytes.NewReader(nil)), bufio.NewWriter(&buf))
	srv := NewServer(ServerConfig{
		Source:  Source{URL: "https://example.com/episode.mp3", Title: "Title\r\nInjected: bad", Provider: "Provider"},
		Bitrate: "192k",
	})

	srv.writeRawHeaders(rw, srv.cfg.Source, true)

	got := buf.String()
	if !strings.Contains(got, "HTTP/1.0 200 OK\r\n") || !strings.Contains(got, "icy-metaint: 8192\r\n") {
		t.Fatalf("unexpected raw headers: %q", got)
	}
	if strings.Contains(got, "\r\nInjected: bad") {
		t.Fatalf("header injection was not sanitized: %q", got)
	}
}

func TestPreflightSucceedsForFakeFFmpeg(t *testing.T) {
	t.Parallel()

	ffmpeg := fakeFFmpeg(t, "")
	srv := NewServer(ServerConfig{FFmpegPath: ffmpeg})
	if err := srv.Preflight(context.Background()); err != nil {
		t.Fatalf("unexpected preflight error: %v", err)
	}
	if srv.cfg.FFmpegPath != ffmpeg {
		t.Fatalf("ffmpeg path = %q, want %q", srv.cfg.FFmpegPath, ffmpeg)
	}
}

func TestPreflightRejectsUnexpectedVersionOutput(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "ffmpeg")
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho nope\n"), 0o700); err != nil {
		t.Fatalf("write fake ffmpeg: %v", err)
	}
	srv := NewServer(ServerConfig{FFmpegPath: path})
	if err := srv.Preflight(context.Background()); err == nil {
		t.Fatalf("expected version output error")
	}
}

func TestServeHealthAndShutdown(t *testing.T) {
	t.Parallel()

	ffmpeg := fakeFFmpeg(t, "")
	port := freeTestTCPPort(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := NewServer(ServerConfig{
		Addr:        "127.0.0.1:" + port,
		FFmpegPath:  ffmpeg,
		HealthToken: "token",
		IdleTimeout: time.Second,
	})

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(ctx)
	}()

	healthURL := "http://127.0.0.1:" + port + HealthPath + "?" + HealthTokenQuery + "=token"
	deadline := time.Now().Add(2 * time.Second)
	for {
		resp, err := http.Head(healthURL) //nolint:gosec // local test server URL.
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("server did not become ready: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("serve returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("server did not stop")
	}
}

func TestServeHandlesStreamOverHTTP(t *testing.T) {
	t.Parallel()

	ffmpeg := fakeFFmpeg(t, "served body")
	port := freeTestTCPPort(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := NewServer(ServerConfig{
		Addr:        "127.0.0.1:" + port,
		Path:        "/stream.mp3",
		Source:      Source{URL: "https://example.com/episode.mp3", InputURL: "https://example.com/episode.mp3", Title: "Episode"},
		FFmpegPath:  ffmpeg,
		IdleTimeout: time.Second,
	})

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(ctx)
	}()

	streamURL := "http://127.0.0.1:" + port + "/stream.mp3"
	deadline := time.Now().Add(2 * time.Second)
	var body []byte
	for {
		resp, err := http.Get(streamURL) //nolint:gosec // local test server URL.
		if err == nil && resp.StatusCode == http.StatusOK {
			body, _ = io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			break
		}
		if err == nil {
			_ = resp.Body.Close()
		}
		if time.Now().After(deadline) {
			t.Fatalf("could not fetch stream: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := strings.TrimSuffix(string(body), "\n"); got != "served body" {
		t.Fatalf("body = %q, want %q", got, "served body")
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("serve returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("server did not stop")
	}
}

func TestServeDrainsActiveMediaWorkerOnCancel(t *testing.T) {
	t.Parallel()

	ffmpeg := filepath.Join(t.TempDir(), "ffmpeg")
	script := `#!/bin/sh
if [ "$1" = "--warmup" ]; then
  exit 0
fi
if [ "$1" = "-version" ]; then
  printf '%s\n' 'ffmpeg version test'
  exit 0
fi
case " $* " in
  *" -f lavfi "*) exit 1 ;;
esac
printf '%s\n' 'stream started'
exec /bin/cat /dev/zero
`
	if err := os.WriteFile(ffmpeg, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	waitForExecutable(t, ffmpeg)
	addr := "127.0.0.1:" + freeTestTCPPort(t)
	srv := NewServer(ServerConfig{
		Addr:       addr,
		Source:     Source{URL: "https://example.com/episode.mp3"},
		FFmpegPath: ffmpeg,
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx) }()

	requestCtx, cancelRequest := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancelRequest()
	req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, "http://"+addr+DefaultPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	var resp *http.Response
	for {
		resp, err = http.DefaultClient.Do(req)
		if err == nil {
			break
		}
		if requestCtx.Err() != nil {
			t.Fatalf("start local stream: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	defer func() { _ = resp.Body.Close() }()
	if line, err := bufio.NewReader(resp.Body).ReadString('\n'); line != "stream started\n" || err != nil {
		t.Fatalf("stream worker output = %q, %v", line, err)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-requestCtx.Done():
		t.Fatal("server did not drain its stream on shutdown")
	}
	srv.mu.Lock()
	active := srv.active
	srv.mu.Unlock()
	if active != 0 {
		t.Fatalf("Serve returned with %d active stream workers", active)
	}
}

func TestServeHandlesMultipleTracks(t *testing.T) {
	t.Parallel()

	ffmpeg := fakeFFmpeg(t, "track body")
	port := freeTestTCPPort(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := NewServer(ServerConfig{
		Addr: "127.0.0.1:" + port,
		Tracks: []Track{
			{Path: "/t1.mp3", Source: Source{URL: "https://example.com/a", InputURL: "https://example.com/a", Title: "A"}},
			{Path: "/t2.mp3", Source: Source{URL: "https://example.com/b", InputURL: "https://example.com/b", Title: "B"}},
		},
		FFmpegPath:  ffmpeg,
		IdleTimeout: time.Second,
	})

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(ctx)
	}()

	for _, tp := range []string{"/t1.mp3", "/t2.mp3"} {
		streamURL := "http://127.0.0.1:" + port + tp
		deadline := time.Now().Add(2 * time.Second)
		var body []byte
		for {
			resp, err := http.Get(streamURL) //nolint:gosec // local test server URL.
			if err == nil && resp.StatusCode == http.StatusOK {
				body, _ = io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				break
			}
			if err == nil {
				_ = resp.Body.Close()
			}
			if time.Now().After(deadline) {
				t.Fatalf("could not fetch %s: %v", tp, err)
			}
			time.Sleep(10 * time.Millisecond)
		}
		if got := strings.TrimSuffix(string(body), "\n"); got != "track body" {
			t.Fatalf("body for %s = %q", tp, got)
		}
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("serve returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("server did not stop")
	}
}

func TestShutdownWaitsForAllMultiTrackCompletions(t *testing.T) {
	t.Parallel()

	srv := NewServer(ServerConfig{
		IdleTimeout: time.Millisecond,
		Tracks: []Track{
			{Path: "/t1.mp3", Source: Source{URL: "https://example.com/a"}},
			{Path: "/t2.mp3", Source: Source{URL: "https://example.com/b"}},
		},
	})
	httpSrv := &http.Server{} //nolint:gosec // test-only server, never listens.
	done := make(chan struct{})
	go func() {
		srv.shutdownWhenIdle(context.Background(), httpSrv)
		close(done)
	}()

	// With only one of two tracks completed, the loop must NOT shut down
	// while the incomplete-playlist grace is still active.
	srv.mu.Lock()
	srv.completed["/t1.mp3"] = true
	srv.mu.Unlock()

	select {
	case <-done:
		t.Fatalf("daemon shut down with unfinished tracks")
	case <-time.After(1100 * time.Millisecond):
	}

	// Once every track has completed, the next idle tick should release it.
	srv.mu.Lock()
	srv.completed["/t2.mp3"] = true
	srv.mu.Unlock()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("daemon did not shut down after all tracks completed")
	}
}

func TestShutdownReapsIncompleteMultiTrackAfterIdleGrace(t *testing.T) {
	t.Parallel()

	srv := NewServer(ServerConfig{
		IdleTimeout: time.Millisecond,
		Tracks: []Track{
			{Path: "/t1.mp3", Source: Source{URL: "https://example.com/a"}},
			{Path: "/t2.mp3", Source: Source{URL: "https://example.com/b"}},
		},
	})
	srv.mu.Lock()
	srv.completed["/t1.mp3"] = true
	srv.lastActive = time.Now().Add(-srv.cfg.incompletePlaylistIdleTimeout() - time.Second)
	srv.mu.Unlock()

	httpSrv := &http.Server{} //nolint:gosec // test-only server, never listens.
	done := make(chan struct{})
	go func() {
		srv.shutdownWhenIdle(context.Background(), httpSrv)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("daemon did not reap incomplete idle playlist")
	}
}

func TestSpeakerProbesKeepPlaylistAliveWhileQueueing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		srv := NewServer(ServerConfig{Tracks: []Track{{Path: "/t1.mp3"}, {Path: "/t2.mp3"}}})
		done := make(chan struct{})
		go func() {
			srv.shutdownWhenIdle(t.Context(), &http.Server{ReadHeaderTimeout: time.Second})
			close(done)
		}()
		limit := srv.cfg.incompletePlaylistIdleTimeout()
		for range 5 {
			time.Sleep(limit - time.Minute)
			srv.handleTrackStream(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodHead, "/t2.mp3", nil), srv.cfg.Tracks[1], nil)
		}
		select {
		case <-done:
			t.Fatal("proxy stopped although the speaker kept probing tracks")
		default:
		}
		start := time.Now()
		<-done
		if idle := time.Since(start); idle < limit || idle > limit+2*time.Second {
			t.Fatalf("proxy stopped after %s idle, want %s", idle, limit)
		}
	})
}

func TestServeListenError(t *testing.T) {
	t.Parallel()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = ln.Close() }()

	srv := NewServer(ServerConfig{
		Addr:       ln.Addr().String(),
		FFmpegPath: fakeFFmpeg(t, ""),
	})
	if err := srv.Serve(context.Background()); err == nil {
		t.Fatalf("expected listen error")
	}
}

func TestShutdownAfterCompletedSingleTrackGoesIdle(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		srv := NewServer(ServerConfig{IdleTimeout: time.Millisecond})
		srv.completed[DefaultPath] = true
		srv.active = 1
		httpSrv := &http.Server{} //nolint:gosec // test-only server, never listens.
		done := make(chan struct{})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go func() {
			srv.shutdownWhenIdle(ctx, httpSrv)
			close(done)
		}()
		time.Sleep(4 * time.Second)
		select {
		case <-done:
			t.Fatal("proxy stopped with a client still connected")
		default:
		}
		srv.mu.Lock()
		srv.active = 0
		srv.lastActive = time.Now()
		srv.mu.Unlock()

		time.Sleep(3*time.Second - time.Millisecond)
		select {
		case <-done:
			t.Fatal("proxy stopped before three idle seconds")
		default:
		}
		time.Sleep(time.Millisecond)
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("proxy did not stop after three idle seconds")
		}
	})
}

func TestShutdownWhenIdle(t *testing.T) {
	t.Parallel()

	srv := NewServer(ServerConfig{IdleTimeout: time.Millisecond})
	httpSrv := &http.Server{} //nolint:gosec // test-only server, never listens.
	done := make(chan struct{})
	go func() {
		srv.shutdownWhenIdle(context.Background(), httpSrv)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("shutdown did not observe idle timeout")
	}
}

func TestWriteICYShortAndWriteError(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	written, err := writeICY(&buf, strings.NewReader("short"), "Title", "https://example.com")
	if err != nil {
		t.Fatalf("unexpected short ICY error: %v", err)
	}
	if written != 5 || buf.String() != "short" {
		t.Fatalf("written=%d body=%q", written, buf.String())
	}

	// Metadata follows every full interval, also when the source ends right there.
	buf.Reset()
	audio := strings.Repeat("a", ICYMetaInterval)
	meta := string(icyBlock("Title", "https://example.com"))
	written, err = writeICY(&buf, strings.NewReader(audio+audio), "Title", "https://example.com")
	if err != nil || written != 2*ICYMetaInterval || buf.String() != audio+meta+audio+meta {
		t.Fatalf("written=%d err=%v length=%d", written, err, buf.Len())
	}

	written, err = writeICY(errWriter{}, strings.NewReader("short"), "Title", "https://example.com")
	if err == nil {
		t.Fatalf("expected write error")
	}
	if written != 0 {
		t.Fatalf("written=%d, want 0", written)
	}
}

type errWriter struct{}

func (errWriter) Write([]byte) (int, error) {
	return 0, io.ErrClosedPipe
}

func fakeFFmpegEchoStdin(t *testing.T) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "ffmpeg")
	script := `#!/bin/sh
if [ "${1:-}" = "-version" ]; then
  printf '%s\n' 'ffmpeg version test'
  exit 0
fi
cat
`
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake ffmpeg: %v", err)
	}
	deadline := time.Now().Add(time.Second)
	for {
		if err := exec.Command(path, "-version").Run(); err == nil { //nolint:gosec // test-owned helper script.
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("fake ffmpeg did not become executable")
		}
		time.Sleep(10 * time.Millisecond)
	}
	return path
}

func fakeFFmpeg(t *testing.T, output string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "ffmpeg")
	script := `#!/bin/sh
if [ "${1:-}" = "-version" ]; then
  printf '%s\n' 'ffmpeg version test'
  exit 0
fi
cat <<'EOF'
` + output + `
EOF
`
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake ffmpeg: %v", err)
	}
	deadline := time.Now().Add(time.Second)
	for {
		if err := exec.Command(path, "-version").Run(); err == nil { //nolint:gosec // test-owned helper script.
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("fake ffmpeg did not become executable")
		}
		time.Sleep(10 * time.Millisecond)
	}
	return path
}

var freePortMu sync.Mutex

func freeTestTCPPort(t *testing.T) string {
	t.Helper()
	freePortMu.Lock()
	defer freePortMu.Unlock()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = ln.Close() }()
	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatalf("split host port: %v", err)
	}
	return port
}
