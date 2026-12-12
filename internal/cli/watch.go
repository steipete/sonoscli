package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/sonos"
)

const (
	watchLeaseDuration      = 30 * time.Minute
	watchRetryMin           = time.Second
	watchRetryMax           = 30 * time.Second
	watchUnsubscribeTimeout = 2 * time.Second
	watchNotifyLimit        = 1 << 20
	watchEventBuffer        = 128
	watchRetiredService     = "retired"
)

type watchEvent struct {
	Time       time.Time         `json:"time"`
	Service    string            `json:"service"`
	SID        string            `json:"sid"`
	Seq        string            `json:"seq"`
	Vars       map[string]string `json:"vars"`
	NowPlaying *sonos.DIDLItem   `json:"nowPlaying,omitempty"`
}

type watchLease struct {
	service   string
	subscribe func(context.Context, string, time.Duration) (sonos.Subscription, error)
	sub       sonos.Subscription
}

type watchSubscriptions struct {
	client      *sonos.Client
	callbackURL string
	leases      []watchLease
	cancel      context.CancelFunc
	workers     sync.WaitGroup
	events      chan watchEvent
	messages    chan string

	mu           sync.Mutex
	sidToService map[string]string
	subscribing  int
	pending      []watchEvent
}

func newWatchSubscriptions(c *sonos.Client, callbackURL string) *watchSubscriptions {
	return &watchSubscriptions{
		client:      c,
		callbackURL: callbackURL,
		leases: []watchLease{
			{service: "avtransport", subscribe: c.SubscribeAVTransport},
			{service: "renderingcontrol", subscribe: c.SubscribeRenderingControl},
		},
		events:       make(chan watchEvent, watchEventBuffer),
		messages:     make(chan string, 4),
		sidToService: make(map[string]string),
	}
}

func (s *watchSubscriptions) start(ctx context.Context) error {
	ctx, s.cancel = context.WithCancel(ctx)
	for i := range s.leases {
		lease := &s.leases[i]
		if err := s.subscribe(ctx, lease); err != nil {
			return err
		}
		s.workers.Go(func() { s.maintain(ctx, lease) })
	}
	return nil
}

func (s *watchSubscriptions) subscribe(ctx context.Context, lease *watchLease) error {
	s.mu.Lock()
	s.subscribing++
	s.mu.Unlock()

	sub, err := lease.subscribe(ctx, s.callbackURL, watchLeaseDuration)

	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil {
		if old := lease.sub; old.SID != "" && old.SID != sub.SID {
			// A renewal can fail while the old lease is still alive; without this the
			// speaker would deliver every event twice until that lease expires.
			s.sidToService[old.SID] = watchRetiredService
			s.workers.Go(func() {
				ctx, cancel := context.WithTimeout(ctx, watchUnsubscribeTimeout)
				defer cancel()
				_ = s.client.Unsubscribe(ctx, old)
			})
		}
		s.sidToService[sub.SID] = lease.service
		lease.sub = sub
	}
	s.subscribing--
	remaining := s.pending[:0]
	for _, ev := range s.pending {
		if !s.publish(ev) {
			remaining = append(remaining, ev)
		}
	}
	clear(s.pending[len(remaining):])
	s.pending = remaining
	return err
}

func (s *watchSubscriptions) maintain(ctx context.Context, lease *watchLease) {
	delay := lease.sub.Timeout / 2
	backoff := watchRetryMin
	interrupted := false
	for delay > 0 {
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}

		if !interrupted {
			sub, err := s.client.Renew(ctx, lease.sub, watchLeaseDuration)
			if err == nil {
				lease.sub = sub
				delay = sub.Timeout / 2
				continue
			}
			if !s.report(ctx, fmt.Sprintf("watch: %s subscription interrupted: %v", lease.service, err)) {
				return
			}
			interrupted = true
		}

		if err := s.subscribe(ctx, lease); err != nil {
			delay = backoff
			backoff = min(backoff*2, watchRetryMax)
			continue
		}

		if !s.report(ctx, fmt.Sprintf("watch: %s subscription recovered", lease.service)) {
			return
		}
		interrupted = false
		backoff = watchRetryMin
		delay = lease.sub.Timeout / 2
	}
}

func (s *watchSubscriptions) report(ctx context.Context, message string) bool {
	if ctx.Err() != nil {
		return false
	}
	select {
	case <-ctx.Done():
		return false
	case s.messages <- message:
		return true
	}
}

func (s *watchSubscriptions) close() {
	s.cancel()
	s.workers.Wait()

	ctx, cancel := context.WithTimeout(context.Background(), watchUnsubscribeTimeout)
	defer cancel()
	var requests sync.WaitGroup
	for _, lease := range s.leases {
		if lease.sub.SID != "" {
			requests.Go(func() { _ = s.client.Unsubscribe(ctx, lease.sub) })
		}
	}
	requests.Wait()
}

// publish holds unknown SIDs while a SUBSCRIBE response can still identify them.
// The caller holds s.mu.
func (s *watchSubscriptions) publish(ev watchEvent) bool {
	ev.Service = s.sidToService[ev.SID]
	switch ev.Service {
	case watchRetiredService:
		return true
	case "":
		if s.subscribing > 0 {
			return false
		}
		ev.Service = "unknown"
	}
	select {
	case s.events <- ev:
	default:
	}
	return true
}

func (s *watchSubscriptions) notify(w http.ResponseWriter, r *http.Request) {
	if r.Method != "NOTIFY" {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, watchNotifyLimit))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	vars, err := sonos.ParseEvent(body)
	if err != nil {
		vars["parse_error"] = err.Error()
	}
	ev := watchEvent{
		Time: time.Now().UTC(),
		SID:  strings.TrimSpace(r.Header.Get("SID")),
		Seq:  strings.TrimSpace(r.Header.Get("SEQ")),
		Vars: vars,
	}
	s.mu.Lock()
	if !s.publish(ev) && len(s.pending) < watchEventBuffer {
		s.pending = append(s.pending, ev)
	}
	s.mu.Unlock()
	w.WriteHeader(http.StatusOK)
}

func listenIPForRemote(remoteIP string) (string, error) {
	conn, err := net.Dial("udp", net.JoinHostPort(remoteIP, "1900"))
	if err != nil {
		return "", err
	}
	defer func() { _ = conn.Close() }()
	udpAddr, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok || udpAddr.IP == nil {
		return "", errors.New("could not determine local listen ip")
	}
	return udpAddr.IP.String(), nil
}

func newWatchCmd(flags *rootFlags) *cobra.Command {
	var duration time.Duration

	cmd := &cobra.Command{
		Use:          "watch",
		Short:        "Watch live Sonos events",
		Long:         "Subscribes to AVTransport and RenderingControl events and prints changes as they arrive (Ctrl+C or SIGTERM to stop). Requires that Sonos speakers can reach your machine on the chosen callback port (firewall may prompt).",
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			if duration > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, duration)
				defer cancel()
			}

			c, err := coordinatorClient(ctx, flags)
			if err != nil {
				return err
			}
			listenIP, err := listenIPForRemote(c.IP)
			if err != nil {
				return err
			}
			ln, err := net.Listen("tcp", net.JoinHostPort(listenIP, "0"))
			if err != nil {
				return err
			}

			callbackURL := "http://" + ln.Addr().String() + "/notify"
			subs := newWatchSubscriptions(c, callbackURL)
			mux := http.NewServeMux()
			mux.HandleFunc("/notify", subs.notify)
			srv := &http.Server{
				Handler:           mux,
				ReadHeaderTimeout: 5 * time.Second,
			}
			go func() { _ = srv.Serve(ln) }()
			defer func() { _ = srv.Close() }()

			defer subs.close()
			if err := subs.start(ctx); err != nil {
				if ctx.Err() != nil {
					return nil
				}
				return err
			}

			if !isJSON(flags) && !isTSV(flags) {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Watching events (callback %s). Press Ctrl+C to stop.\n", callbackURL)
			}
			for {
				select {
				case <-ctx.Done():
					return nil
				case message := <-subs.messages:
					_, _ = fmt.Fprintln(cmd.ErrOrStderr(), message)
				case ev := <-subs.events:
					writeWatchEvent(cmd, flags, ev)
				}
			}
		},
	}

	cmd.Flags().DurationVar(&duration, "duration", 0, "Stop after this duration (0 = until Ctrl+C or SIGTERM)")
	return cmd
}

var watchTSVEscaper = strings.NewReplacer("\t", " ", "\r", " ", "\n", " ")

func writeWatchEvent(cmd *cobra.Command, flags *rootFlags, ev watchEvent) {
	if isJSON(flags) {
		if item, ok := sonos.ParseNowPlaying(ev.Vars["current_track_meta_data"]); ok {
			ev.NowPlaying = &item
		}
		_ = writeJSONLine(cmd, ev)
		return
	}

	keys := slices.Sorted(maps.Keys(ev.Vars))
	if isTSV(flags) {
		for _, k := range keys {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\t%s\t%s\t%s\n", ev.Time.Format(time.RFC3339Nano), ev.Service, ev.SID, k, watchTSVEscaper.Replace(ev.Vars[k]))
		}
		return
	}

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		value := ev.Vars[k]
		if strings.HasPrefix(strings.TrimSpace(value), "<") && strings.Contains(value, "DIDL-Lite") {
			item, _ := sonos.ParseNowPlaying(value)
			var fields []string
			for _, field := range []string{item.Title, item.Artist, item.Album} {
				if field != "" {
					fields = append(fields, field)
				}
			}
			value = strings.Join(fields, " / ")
		}
		parts = append(parts, fmt.Sprintf("%s=%s", k, value))
	}
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s [%s] %s\n", ev.Time.Format(time.RFC3339), ev.Service, strings.Join(parts, " "))
}
