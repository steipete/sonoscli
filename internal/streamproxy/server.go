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
	cfg        ServerConfig
	mu         sync.Mutex
	active     int
	streams    sync.WaitGroup
	lastActive time.Time
	completed  map[string]bool
	done       chan struct{}
	once       sync.Once
}

func NewServer(cfg ServerConfig) *Server {
	cfg = cfg.withDefaults()
	return &Server{
		cfg:        cfg,
		lastActive: time.Now(),
		completed:  make(map[string]bool),
		done:       make(chan struct{}),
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
	if s.cfg.PlaybackDir != "" {
		defer func() { _ = os.Remove(s.cfg.PlaybackDir) }()
	}
	mux := http.NewServeMux()
	for i, track := range s.cfg.Tracks {
		var infoPath string
		if len(track.Source.InfoJSON) > 0 {
			file, err := os.CreateTemp(s.cfg.PlaybackDir, "sonoscli-info-*.json")
			if err != nil {
				return fmt.Errorf("create yt-dlp info file: %w", err)
			}
			infoPath = file.Name()
			defer func() { _ = os.Remove(infoPath) }()
			_, writeErr := file.Write(track.Source.InfoJSON)
			if err := errors.Join(writeErr, file.Close()); err != nil {
				return fmt.Errorf("save yt-dlp info file: %w", err)
			}
		}
		mux.HandleFunc(track.Path, func(w http.ResponseWriter, r *http.Request) {
			s.handleTrackStream(w, r, track, infoPath)
		})
		log.Printf("stream proxy track %d path=%s source=%q title=%q provider=%q", i+1, track.Path, track.Source.URL, track.Source.DisplayTitle(), track.Source.DisplayProvider())
	}

	ctx, cancel := context.WithCancel(ctx)
	defer func() {
		s.mu.Lock()
		cancel()
		s.mu.Unlock()
		s.streams.Wait()
	}()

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

	ln, err := net.Listen("tcp", s.cfg.Addr)
	if err != nil {
		return err
	}
	defer func() { _ = ln.Close() }()
	log.Printf("stream proxy listening on %s tracks=%d", ln.Addr(), len(s.cfg.Tracks))

	go s.shutdownWhenDone(ctx, srv)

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

func (s *Server) shutdownWhenDone(ctx context.Context, srv *http.Server) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			_ = srv.Shutdown(shutdownCtx)
			cancel()
			return
		case <-s.done:
			shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			_ = srv.Shutdown(shutdownCtx)
			cancel()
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
			// In multi-track mode, never shut down until every configured
			// track has been delivered to natural EOF at least once. Sonos
			// pre-fetches upcoming queue items briefly to determine size
			// and disconnects, then refetches them later when it actually
			// plays them — if we shut down between those events, Sonos
			// gets a connection refused on the second fetch and stops. Bound
			// that grace so stopped/abandoned playlists are still reaped.
			if multi && !allDone && idleFor < s.cfg.incompletePlaylistIdleTimeout() {
				continue
			}
			if idleFor >= s.cfg.IdleTimeout {
				shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
				_ = srv.Shutdown(shutdownCtx)
				cancel()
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
	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleTrackStream(w http.ResponseWriter, r *http.Request, track Track, infoPath string) {
	wantICY := requestWantsICY(r)
	streamICY := wantICY && !track.Source.IsFiniteTrack()
	if r.Method == http.MethodHead {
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

	markerPath := s.cfg.PlaybackMarker()
	setupProbe := false
	if markerPath != "" {
		if marker, err := os.Stat(markerPath); err == nil {
			setupProbe = marker.Size() < PlaybackStartedSize
		}
	}
	log.Printf("client %q requested %s source=%q", r.RemoteAddr, track.Path, track.Source.URL) //nolint:gosec // diagnostic log only; values are quoted.
	media, err := s.startMedia(r.Context(), track.Source, infoPath)
	if err != nil {
		log.Print(err)
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer media.stop()

	writer := io.Writer(w)
	if hj, ok := w.(http.Hijacker); ok {
		conn, rw, err := hj.Hijack()
		if err != nil {
			log.Printf("http hijack failed: %v", err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		defer func() { _ = conn.Close() }()
		defer context.AfterFunc(r.Context(), func() { _ = conn.Close() })()
		s.writeRawHeaders(rw, track.Source, streamICY)
		writer = conn
	} else {
		s.writeHeaders(w, track.Source, streamICY)
	}

	audio := io.Reader(media.stdout)
	hasAudio := false
	if infoPath != "" || markerPath != "" {
		buffered := bufio.NewReader(media.stdout)
		_, peekErr := buffered.Peek(1)
		if infoPath != "" && errors.Is(peekErr, io.EOF) && r.Context().Err() == nil {
			media.stop()
			log.Printf("yt-dlp info download produced no audio; retrying %q", track.Source.URL)
			media, err = s.startMedia(r.Context(), track.Source, "")
			if err != nil {
				log.Print(err)
				return
			}
			defer media.stop()
			buffered.Reset(media.stdout)
			_, peekErr = buffered.Peek(1)
		}
		hasAudio = peekErr == nil
		audio = buffered
	}

	var naturalEOF bool
	var copyErr error
	if streamICY {
		naturalEOF, copyErr = writeICY(writer, audio, track.Source.DisplayTitle(), track.Source.URL)
	} else {
		_, copyErr = io.Copy(writer, audio)
		naturalEOF = copyErr == nil
	}
	if copyErr != nil {
		log.Printf("client %q stream copy failed: %v", r.RemoteAddr, copyErr) //nolint:gosec // diagnostic log only; values are quoted.
	}
	if naturalEOF && markerPath != "" {
		naturalEOF = !setupProbe && hasAudio && media.wait() == nil && r.Context().Err() == nil
		if naturalEOF {
			// The foreground removes this marker once it stops observing startup.
			if err := os.Truncate(markerPath, PlaybackCompleteSize); err != nil && !errors.Is(err, os.ErrNotExist) {
				log.Printf("mark stream completion: %v", err)
			}
		}
	}
	log.Printf("client %q stream ended path=%s naturalEOF=%v", r.RemoteAddr, track.Path, naturalEOF) //nolint:gosec // diagnostic log only; values are quoted.
	if naturalEOF {
		s.mu.Lock()
		s.completed[track.Path] = true
		s.mu.Unlock()
		// Single-track mode keeps its fast-shutdown behaviour: once the
		// only source has been delivered in full, signal the daemon to
		// exit immediately. Multi-track mode relies on the idle-timeout
		// loop in shutdownWhenDone, which waits until every configured
		// track has completed before honouring the idle timer.
		if !s.cfg.MultiTrack() {
			s.once.Do(func() { close(s.done) })
		}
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
		ytCmd := (ytdlp.Runner{Path: s.cfg.YTDLPPath, Format: s.cfg.Format}).Download(ctx, source.URL, infoPath)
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

	cmd := s.ffmpegCommand(ctx, streamURL, input, s.cfg.PlaybackDir != "" || infoPath != "")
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
