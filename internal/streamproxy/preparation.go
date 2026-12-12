package streamproxy

import (
	"context"
	"errors"
	"log"
	"os"
	"sync"
	"time"

	"github.com/steipete/sonoscli/internal/ytdlp"
)

type trackPreparation struct {
	mu      sync.Mutex
	current *extraction
}

type extraction struct {
	done chan struct{}
	path string
}

func (p *trackPreparation) prepare(ctx context.Context, runner ytdlp.Runner, source Source) *extraction {
	if !source.UseYTDLP || ctx.Err() != nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.current == nil {
		attempt := &extraction{done: make(chan struct{})}
		p.current = attempt
		go attempt.run(ctx, runner, source, 20*time.Second)
	}
	return p.current
}

func (p *trackPreparation) wait(ctx context.Context, attempt *extraction) string {
	if attempt == nil {
		return ""
	}
	select {
	case <-ctx.Done():
		return ""
	case <-attempt.done:
	}
	if attempt.path == "" {
		// A request uses the failed result before later requests can retry.
		p.mu.Lock()
		if p.current == attempt {
			p.current = nil
		}
		p.mu.Unlock()
	}
	return attempt.path
}

func (a *extraction) run(ctx context.Context, runner ytdlp.Runner, source Source, timeout time.Duration) {
	defer close(a.done)
	info := source.InfoJSON
	if len(info) == 0 {
		resolveCtx, cancel := context.WithTimeout(ctx, timeout)
		resolved, err := runner.Resolve(resolveCtx, source.URL)
		cancel()
		if err != nil {
			log.Printf("prepare yt-dlp source %q: %v", source.URL, err)
			return
		}
		info = resolved.InfoJSON
	}
	file, err := os.CreateTemp("", "sonoscli-info-*.json")
	if err != nil {
		log.Printf("create yt-dlp info file: %v", err)
		return
	}
	_, writeErr := file.Write(info)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		_ = os.Remove(file.Name())
		log.Printf("save yt-dlp info file: %v", err)
		return
	}
	a.path = file.Name()
}

// Call after stopping handlers so no new attempts can start.
func (p *trackPreparation) remove() {
	if attempt := p.current; attempt != nil {
		<-attempt.done
		if attempt.path != "" {
			_ = os.Remove(attempt.path)
		}
	}
}
