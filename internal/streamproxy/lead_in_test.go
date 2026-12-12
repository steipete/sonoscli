package streamproxy

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

const testSilence = "silence"

func TestLeadInReaderPacesCompleteChunks(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		ready := make(chan mediaResult, 1)
		interval := 10 * time.Millisecond
		input := &leadInReader{
			ctx: t.Context(), ready: ready, silence: []byte(testSilence),
			interval: interval, timer: time.NewTimer(interval),
		}
		defer input.timer.Stop()
		start := time.Now()
		var first [len(testSilence)]byte
		if _, err := io.ReadFull(input, first[:]); err != nil || string(first[:]) != testSilence || time.Since(start) != interval {
			t.Fatalf("first chunk = %q, %v at %v", first, err, time.Since(start))
		}
		var partial [2]byte
		if _, err := io.ReadFull(input, partial[:]); err != nil || string(partial[:]) != "si" || time.Since(start) != 2*interval {
			t.Fatalf("second chunk start = %q, %v at %v", partial, err, time.Since(start))
		}
		ready <- mediaResult{audio: strings.NewReader("real frames")}
		tail, err := io.ReadAll(input)
		if err != nil || string(tail) != "lencereal frames" || time.Since(start) != 2*interval {
			t.Fatalf("chunk remainder and real audio = %q, %v at %v", tail, err, time.Since(start))
		}
	})
}

func TestServeFastSourceSkipsLeadInAndRendersSilenceOnce(t *testing.T) {
	t.Parallel()

	for _, renderFails := range []bool{false, true} {
		t.Run(strconv.FormatBool(renderFails), func(t *testing.T) {
			ffmpeg := fakeLeadInFFmpeg(t)
			if renderFails {
				leadInTestGate(t, ffmpeg+".no-silence")
			}
			_, baseURL := startLeadInTestProxy(t, ffmpeg, true, time.Second)
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			for range 2 {
				body, err := requestPreparationTestTrack(ctx, http.MethodGet, baseURL+DefaultPath)
				if err != nil || body != leadInTestAudio() {
					t.Fatalf("fast response included silence or lost audio: length %d, error %v", len(body), err)
				}
			}
			render, err := os.ReadFile(ffmpeg + ".render")
			if err != nil || string(render) != "-hide_banner -loglevel error -f lavfi -i anullsrc=r=44100:cl=stereo -t 1 -vn -ac 2 -ar 44100 -codec:a libmp3lame -b:a 96k -f mp3 -id3v2_version 0 -write_xing 0 pipe:1\n" {
				t.Fatalf("silence render calls = %q, %v", render, err)
			}
		})
	}
}

func TestServeLeadInThenAudioAndHealth(t *testing.T) {
	t.Parallel()

	for _, icy := range []bool{false, true} {
		t.Run(strconv.FormatBool(icy), func(t *testing.T) {
			ffmpeg := fakeLeadInFFmpeg(t)
			leadInTestGate(t, ffmpeg+".before")
			leadInTestGate(t, ffmpeg+".after")
			_, baseURL := startLeadInTestProxy(t, ffmpeg, !icy, 50*time.Millisecond)
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			resp := openLeadInTestStream(t, ctx, baseURL, icy)
			defer func() { _ = resp.Body.Close() }()
			reader := bufio.NewReader(resp.Body)
			readTestSilence(t, reader)
			assertLeadInHealth(t, ctx, baseURL, HealthWaiting)

			removeLeadInTestGate(t, ffmpeg+".before")
			start, err := reader.ReadString('A')
			if err != nil {
				t.Fatalf("read first real byte: %v", err)
			}
			assertLeadInHealth(t, ctx, baseURL, HealthPlaying)
			removeLeadInTestGate(t, ffmpeg+".after")
			tail, err := io.ReadAll(reader)
			if err != nil {
				t.Fatal(err)
			}
			silentPrefix := testSilence + strings.TrimSuffix(start, "A")
			if silentPrefix != strings.Repeat(testSilence, len(silentPrefix)/len(testSilence)) {
				t.Fatalf("broken silent prefix: %q", silentPrefix)
			}
			want := silentPrefix + leadInTestAudio()
			if icy {
				meta := string(icyBlock("Test track", "https://example.com/test.mp3"))
				want = want[:ICYMetaInterval] + meta + want[ICYMetaInterval:]
			}
			if got := testSilence + start + string(tail); got != want {
				t.Fatalf("audio or ICY framing changed at the switch: got length %d, want %d", len(got), len(want))
			}
			assertLeadInHealth(t, ctx, baseURL, HealthComplete)
		})
	}
}

func TestServeLeadInWithoutSourceAudioDoesNotComplete(t *testing.T) {
	t.Parallel()

	ffmpeg := fakeLeadInFFmpeg(t)
	leadInTestGate(t, ffmpeg+".before")
	leadInTestGate(t, ffmpeg+".fail")
	_, baseURL := startLeadInTestProxy(t, ffmpeg, true, 30*time.Millisecond)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	resp := openLeadInTestStream(t, ctx, baseURL, false)
	defer func() { _ = resp.Body.Close() }()
	readTestSilence(t, resp.Body)
	removeLeadInTestGate(t, ffmpeg+".before")
	body, err := io.ReadAll(resp.Body)
	if err != nil || string(body) != strings.Repeat(testSilence, len(body)/len(testSilence)) {
		t.Fatalf("failed stream did not close after silence: %q, %v", body, err)
	}
	assertLeadInHealth(t, ctx, baseURL, HealthWaiting)
}

func TestServeLeadInStartsWhilePreparationIsWaiting(t *testing.T) {
	t.Parallel()

	srv := NewServer(ServerConfig{FFmpegPath: fakeLeadInFFmpeg(t)})
	srv.silence = []byte(testSilence)
	srv.silenceInterval = 30 * time.Millisecond
	prepared := make(chan struct{})
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		srv.handleTrackStream(w, r, srv.cfg.Tracks[0], func(ctx context.Context) string {
			select {
			case <-prepared:
			case <-ctx.Done():
			}
			return ""
		})
	}))
	t.Cleanup(proxy.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	resp := openLeadInTestStream(t, ctx, proxy.URL, false)
	defer func() { _ = resp.Body.Close() }()
	readTestSilence(t, resp.Body)
	close(prepared)
	tail, err := io.ReadAll(resp.Body)
	if err != nil || !strings.HasSuffix(string(tail), leadInTestAudio()) {
		t.Fatalf("audio did not follow preparation: length %d, error %v", len(tail), err)
	}
}

func TestServeDisconnectDuringLeadInStopsFFmpeg(t *testing.T) {
	t.Parallel()

	ffmpeg := fakeLeadInFFmpeg(t)
	leadInTestGate(t, ffmpeg+".before")
	srv, baseURL := startLeadInTestProxy(t, ffmpeg, true, 500*time.Millisecond)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	resp := openLeadInTestStream(t, ctx, baseURL, false)
	readTestSilence(t, resp.Body)
	waitForPreparationTest(t, "ffmpeg PID", func() bool {
		pid, err := os.ReadFile(ffmpeg + ".pid")
		return err == nil && len(pid) > 0
	})
	pidBytes, err := os.ReadFile(ffmpeg + ".pid")
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidBytes)))
	if err != nil {
		t.Fatal(err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(250 * time.Millisecond)
	for {
		srv.mu.Lock()
		active := srv.active
		srv.mu.Unlock()
		if active == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("disconnected stream did not stop before the next silence chunk")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if proc, err := os.FindProcess(pid); err == nil {
		defer func() { _ = proc.Release() }()
		if err := proc.Signal(syscall.Signal(0)); err == nil {
			t.Fatal("ffmpeg still running after client disconnected")
		}
	}
	assertLeadInHealth(t, ctx, baseURL, HealthWaiting)
}

func TestServeDropsSourceThatNeverDeliversAudio(t *testing.T) {
	t.Parallel()

	ffmpeg := fakeLeadInFFmpeg(t)
	leadInTestGate(t, ffmpeg+".before") // never removed: the source hangs
	srv := NewServer(ServerConfig{FFmpegPath: ffmpeg})
	srv.silence = []byte(testSilence)
	srv.silenceInterval = 10 * time.Millisecond
	srv.audioTimeout = 200 * time.Millisecond
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		srv.handleTrackStream(w, r, srv.cfg.Tracks[0], nil)
	}))
	t.Cleanup(proxy.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	resp := openLeadInTestStream(t, ctx, proxy.URL, false)
	defer func() { _ = resp.Body.Close() }()
	if body, _ := io.ReadAll(resp.Body); !strings.HasPrefix(string(body), testSilence) || ctx.Err() != nil {
		t.Fatalf("stream with a dead source stayed open: %d bytes, %v", len(body), ctx.Err())
	}
}

func TestPrefetchedTrackDoesNotConfirmTheFirst(t *testing.T) {
	t.Parallel()

	srv := NewServer(ServerConfig{Tracks: []Track{{Path: "/1"}, {Path: "/2"}}})
	for path, want := range map[string]bool{"/2": false, "/1": true} {
		srv.played = false
		input := &leadInReader{real: true}
		out := &playbackWriter{Writer: io.Discard, input: input, srv: srv, first: path == srv.cfg.Tracks[0].Path}
		if _, err := out.Write([]byte("audio")); err != nil || srv.played != want || !out.sent {
			t.Fatalf("after audio of %s: played = %v, want %v (err %v)", path, srv.played, want, err)
		}
	}
}

func fakeLeadInFFmpeg(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ffmpeg")
	script := `#!/bin/sh
if [ "$1" = "-version" ]; then
  printf '%s\n' 'ffmpeg version test'
  exit 0
fi
case " $* " in
  *" -f lavfi "*)
    printf '%s\n' "$*" >> "$0.render"
    [ -f "$0.no-silence" ] && exit 1
    printf '%s' silence
    exit 0
    ;;
esac
printf '%s\n' "$$" > "$0.pid"
while [ -f "$0.before" ]; do sleep 0.01; done
[ -f "$0.fail" ] && exit 1
printf 'A%08199d' 0
while [ -f "$0.after" ]; do sleep 0.01; done
`
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func leadInTestAudio() string {
	return "A" + strings.Repeat("0", 8199)
}

func startLeadInTestProxy(t *testing.T, ffmpeg string, finite bool, interval time.Duration) (*Server, string) {
	t.Helper()
	source := Source{URL: "https://example.com/test.mp3", Title: "Test track"}
	if finite {
		source.DurationSeconds = 60
	}
	srv := NewServer(ServerConfig{
		Addr: "127.0.0.1:" + freeTestTCPPort(t), Source: source, FFmpegPath: ffmpeg, Bitrate: "96k",
	})
	srv.silenceInterval = interval
	baseURL, _ := startStreamTestProxy(t, srv)
	return srv, baseURL
}

func openLeadInTestStream(t *testing.T, ctx context.Context, baseURL string, icy bool) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+DefaultPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	if icy {
		req.Header.Set("Icy-MetaData", "1")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || (resp.Header.Get("icy-metaint") != "") != icy {
		_ = resp.Body.Close()
		t.Fatalf("stream response = %d, headers %v", resp.StatusCode, resp.Header)
	}
	return resp
}

func readTestSilence(t *testing.T, body io.Reader) {
	t.Helper()
	var prefix [len(testSilence)]byte
	if _, err := io.ReadFull(body, prefix[:]); err != nil || string(prefix[:]) != testSilence {
		t.Fatalf("silent lead-in = %q, %v", prefix, err)
	}
}

func assertLeadInHealth(t *testing.T, ctx context.Context, baseURL, want string) {
	t.Helper()
	waitForPreparationTest(t, "health "+want, func() bool {
		got, err := requestPreparationTestTrack(ctx, http.MethodGet, baseURL+HealthPath)
		return err == nil && got == want
	})
}

func leadInTestGate(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func removeLeadInTestGate(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}
