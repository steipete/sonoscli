package streamproxy

import (
	"context"
	"io"
	"time"
)

type mediaResult struct {
	media *mediaStream
	audio io.Reader
	err   error
}

type leadInReader struct {
	ctx      context.Context
	ready    <-chan mediaResult
	result   mediaResult
	silence  []byte
	chunk    []byte
	interval time.Duration
	timer    *time.Timer
	real     bool
}

func (r *leadInReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if r.ready != nil && len(r.chunk) == 0 {
		var tick <-chan time.Time
		if r.timer != nil {
			tick = r.timer.C
		}
		select {
		case <-r.ctx.Done():
			return 0, r.ctx.Err()
		case result := <-r.ready:
			r.setMedia(result)
		case <-tick:
			// Prefer audio that became ready while the timer was firing.
			select {
			case result := <-r.ready:
				r.setMedia(result)
			default:
				r.chunk = r.silence
				r.timer.Reset(r.interval)
			}
		}
	}
	if len(r.chunk) > 0 {
		n := copy(p, r.chunk)
		r.chunk = r.chunk[n:]
		return n, nil
	}
	if r.result.err != nil {
		return 0, r.result.err
	}
	n, err := r.result.audio.Read(p)
	r.real = r.real || n > 0
	return n, err
}

func (r *leadInReader) setMedia(result mediaResult) {
	r.result = result
	r.ready = nil
	if r.timer != nil {
		r.timer.Stop()
	}
}

// Cancel the request first so a worker waiting for preparation or stdout can exit.
func (r *leadInReader) stop() {
	if r.ready != nil {
		r.setMedia(<-r.ready)
	}
	if r.result.media != nil {
		r.result.media.stop()
	}
}

type playbackWriter struct {
	io.Writer
	input *leadInReader
	srv   *Server
	first bool
	sent  bool
}

func (w *playbackWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if n > 0 && w.input.real && !w.sent {
		w.sent = true
		w.srv.mu.Lock()
		w.srv.played = w.srv.played || w.first // the speaker may prefetch later tracks
		w.srv.mu.Unlock()
	}
	return n, err
}
