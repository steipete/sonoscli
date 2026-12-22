package streamproxy

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/steipete/sonoscli/internal/ytdlp"
)

type Server struct {
	cfg             ServerConfig
	silence         []byte
	silenceInterval time.Duration
	audioTimeout    time.Duration
	mu              sync.Mutex
	active          int
	streams         sync.WaitGroup
	lastActive      time.Time
	played          bool // real audio of the first track was sent
	completed       map[string]bool
}

func NewServer(cfg ServerConfig) *Server {
	cfg = cfg.withDefaults()
	return &Server{
		cfg:             cfg,
		silenceInterval: time.Second,
		audioTimeout:    45 * time.Second,
		lastActive:      time.Now(),
		completed:       make(map[string]bool),
	}
}

// allTracksCompleted reports whether every configured track has been served
// to natural EOF at least once. Callers must hold s.mu.
func (s *Server) allTracksCompleted() bool {
	if len(s.cfg.Tracks) == 0 {
		return false
	}
	for _, track := range s.cfg.Tracks {
		if !s.completed[track.Path] {
			return false
		}
	}
	return true
}

func (s *Server) Serve(ctx context.Context) error {
	if err := s.Preflight(ctx); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	tracks := s.cfg.Tracks
	preparation := make([]trackPreparation, len(tracks))
	defer func() {
		s.mu.Lock()
		cancel()
		s.mu.Unlock()
		s.streams.Wait()
		for i := range preparation {
			preparation[i].remove()
		}
	}()

	runner := ytdlp.Runner{Path: s.cfg.YTDLPPath, Format: s.cfg.Format}
	prepare := func(i int) *extraction {
		return preparation[i].prepare(ctx, runner, tracks[i].Source)
	}
	mux := http.NewServeMux()
	for i, track := range tracks {
		wait := func(clientCtx context.Context) string {
			attempt := prepare(i)
			if i+1 < len(tracks) {
				prepare(i + 1)
			}
			return preparation[i].wait(clientCtx, attempt)
		}
		mux.HandleFunc(track.Path, func(w http.ResponseWriter, r *http.Request) {
			s.handleTrackStream(w, r, track, wait)
		})
		log.Printf("stream proxy track %d path=%s source=%q title=%q provider=%q", i+1, track.Path, track.Source.URL, track.Source.DisplayTitle(), track.Source.DisplayProvider())
	}
	mux.HandleFunc(HealthPath, s.handleHealth)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})

	srv := &http.Server{
		Addr:              s.cfg.Addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}

	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", s.cfg.Addr)
	if err != nil {
		return err
	}
	defer func() { _ = ln.Close() }()
	log.Printf("stream proxy listening on %s tracks=%d", ln.Addr(), len(s.cfg.Tracks))

	for i := range min(2, len(tracks)) {
		prepare(i)
	}
	if silence, err := s.renderSilence(ctx); err != nil {
		log.Printf("render stream lead-in: %v", err)
	} else {
		s.silence = silence
	}
	go s.shutdownWhenIdle(ctx, srv)

	err = srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (s *Server) Preflight(ctx context.Context) error {
	cfg, err := s.cfg.Normalize(ctx)
	if err != nil {
		return err
	}
	s.cfg = cfg
	return nil
}

func (s *Server) shutdownWhenIdle(ctx context.Context, srv *http.Server) {
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.mu.Lock()
			active := s.active
			multi := s.cfg.MultiTrack()
			allDone := s.allTracksCompleted()
			idleFor := time.Since(s.lastActive)
			s.mu.Unlock()
			if active > 0 {
				continue
			}
			idleLimit := s.cfg.IdleTimeout
			switch {
			case !multi && allDone:
				// Give Sonos time to reconnect after draining a short clip in its probe.
				idleLimit = 3 * time.Second
			case multi && !allDone:
				// A later playlist item may only have been prefetched so far.
				idleLimit = s.cfg.incompletePlaylistIdleTimeout()
			}
			if idleFor >= idleLimit {
				return
			}
		}
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodHead && r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if token := strings.TrimSpace(s.cfg.HealthToken); token != "" && r.URL.Query().Get(HealthTokenQuery) != token {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	s.mu.Lock()
	state := HealthWaiting
	switch {
	case s.allTracksCompleted():
		state = HealthComplete
	case s.played:
		state = HealthPlaying
	}
	s.mu.Unlock()
	_, _ = io.WriteString(w, state)
}

func (s *Server) handleTrackStream(w http.ResponseWriter, r *http.Request, track Track, wait func(context.Context) string) {
	wantICY := requestWantsICY(r)
	streamICY := wantICY && !track.Source.IsFiniteTrack()
	if r.Method == http.MethodHead {
		// The speaker probes each track while a playlist is queued, which can take minutes.
		s.mu.Lock()
		s.lastActive = time.Now()
		s.mu.Unlock()
		s.writeHeaders(w, track.Source, streamICY)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	s.mu.Lock()
	// Stop registering streams before Serve waits for their subprocesses.
	if r.Context().Err() != nil {
		s.mu.Unlock()
		return
	}
	s.streams.Add(1)
	s.active++
	s.lastActive = time.Now()
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.active--
		s.lastActive = time.Now()
		s.mu.Unlock()
		s.streams.Done()
	}()

	log.Printf("client %q requested %s source=%q", r.RemoteAddr, track.Path, track.Source.URL) //nolint:gosec // diagnostic log only; values are quoted.
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	writer := io.Writer(w)
	if hj, ok := w.(http.Hijacker); ok {
		conn, rw, err := hj.Hijack()
		if err != nil {
			log.Printf("http hijack failed: %v", err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		defer func() { _ = conn.Close() }()
		defer context.AfterFunc(ctx, func() { _ = conn.Close() })()
		s.writeRawHeaders(rw, track.Source, streamICY)
		// net/http stops watching for disconnects after a hijack.
		go func() {
			_, _ = io.Copy(io.Discard, rw.Reader)
			cancel()
		}()
		writer = conn
	} else {
		s.writeHeaders(w, track.Source, streamICY)
		_ = http.NewResponseController(w).Flush()
	}

	ready := make(chan mediaResult, 1)
	input := &leadInReader{ctx: ctx, ready: ready, silence: s.silence, interval: s.silenceInterval}
	if len(s.silence) > 0 {
		input.timer = time.NewTimer(input.interval)
	}
	// The speaker waits as long as it receives silence, so a dead source needs our own limit.
	giveUp := time.AfterFunc(s.audioTimeout, func() {
		log.Printf("no audio from %q within %s", track.Source.URL, s.audioTimeout)
		cancel()
	})
	go func() {
		result := s.awaitMedia(ctx, track.Source, wait)
		giveUp.Stop()
		ready <- result
	}()
	defer func() {
		cancel()
		input.stop()
	}()

	output := &playbackWriter{Writer: writer, input: input, srv: s, first: track.Path == s.cfg.Tracks[0].Path}
	var copyErr error
	if streamICY {
		_, copyErr = writeICY(output, input, track.Source.DisplayTitle(), track.Source.URL)
	} else {
		_, copyErr = io.Copy(output, input)
	}
	if copyErr != nil {
		log.Printf("client %q stream copy failed: %v", r.RemoteAddr, copyErr) //nolint:gosec // diagnostic log only; values are quoted.
	}
	complete := copyErr == nil && output.sent && input.result.media.wait() == nil && ctx.Err() == nil
	log.Printf("client %q stream ended path=%s complete=%v", r.RemoteAddr, track.Path, complete) //nolint:gosec // diagnostic log only; values are quoted.
	if complete {
		s.mu.Lock()
		s.completed[track.Path] = true
		s.mu.Unlock()
	}
}

func (s *Server) awaitMedia(ctx context.Context, source Source, wait func(context.Context) string) mediaResult {
	var infoPath string
	if wait != nil {
		infoPath = wait(ctx)
	}
	for {
		if err := ctx.Err(); err != nil {
			return mediaResult{err: err}
		}
		media, err := s.startMedia(ctx, source, infoPath)
		if err != nil {
			return mediaResult{err: err}
		}
		audio := bufio.NewReader(media.stdout)
		if _, err := audio.Peek(1); err != nil {
			media.stop()
			if infoPath == "" || !errors.Is(err, io.EOF) || ctx.Err() != nil {
				return mediaResult{err: err}
			}
			log.Printf("yt-dlp info download produced no audio; retrying %q", source.URL)
			infoPath = ""
			continue
		}
		return mediaResult{media: media, audio: audio}
	}
}

type mediaStream struct {
	stdout io.ReadCloser
	ffmpeg *exec.Cmd
	ytdlp  *exec.Cmd
	cancel context.CancelFunc
}

func (s *Server) startMedia(parent context.Context, source Source, infoPath string) (*mediaStream, error) {
	ctx, cancel := context.WithCancel(parent)
	media := &mediaStream{cancel: cancel}
	streamURL := strings.TrimSpace(source.InputURL)
	if streamURL == "" {
		streamURL = strings.TrimSpace(source.URL)
	}
	var input io.Reader
	if source.UseYTDLP {
		ytCmd := (ytdlp.Runner{Path: s.cfg.YTDLPPath, Format: s.cfg.Format, FFmpegPath: s.cfg.FFmpegPath}).Download(ctx, source.URL, infoPath)
		stdout, err := ytCmd.StdoutPipe()
		if err != nil {
			cancel()
			return nil, fmt.Errorf("yt-dlp stdout pipe: %w", err)
		}
		ytCmd.Stderr = os.Stderr
		if err := ytCmd.Start(); err != nil {
			cancel()
			return nil, fmt.Errorf("yt-dlp start: %w", err)
		}
		media.ytdlp = ytCmd
		input = stdout
		// Close the parent's copy after starting ffmpeg so an early exit unblocks yt-dlp.
		defer func() { _ = stdout.Close() }()
	}

	cmd := s.ffmpegCommand(ctx, streamURL, input)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		media.stop()
		return nil, fmt.Errorf("ffmpeg stdout pipe: %w", err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		media.stop()
		return nil, fmt.Errorf("ffmpeg start: %w", err)
	}
	media.ffmpeg = cmd
	media.stdout = stdout
	context.AfterFunc(ctx, func() { _ = stdout.Close() })
	return media, nil
}

func (m *mediaStream) stop() {
	m.cancel()
	_ = m.wait()
}

func (m *mediaStream) wait() error {
	var err error
	if m.ffmpeg != nil {
		err = m.ffmpeg.Wait()
		m.ffmpeg = nil
		if err != nil {
			m.cancel()
		}
	}
	if m.ytdlp != nil {
		err = errors.Join(err, m.ytdlp.Wait())
		m.ytdlp = nil
	}
	return err
}

func requestWantsICY(r *http.Request) bool {
	return strings.TrimSpace(r.Header.Get("Icy-MetaData")) == "1"
}
