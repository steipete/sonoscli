package cli

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/sonos"
	"github.com/steipete/sonoscli/internal/streamproxy"
	"github.com/steipete/sonoscli/internal/ytdlp"
)

type playURLTarget struct {
	client playURLClient
	ip     string
}

type playURLClient interface {
	sourceClient
	GetTransportInfo(context.Context) (sonos.TransportInfo, error)
}

type streamDaemonInfo struct {
	PID       int
	PublicURL string
	LogPath   string
	stop      func()
	health    func(context.Context) string
}

var newPlayURLTarget = func(ctx context.Context, flags *rootFlags) (playURLTarget, error) {
	c, err := coordinatorClient(ctx, flags)
	if err != nil {
		return playURLTarget{}, err
	}
	return playURLTarget{client: c, ip: c.IP}, nil
}

var (
	launchStreamDaemon = launchStreamProxyDaemon
	chooseLocalIP      = localIPForRemote
)

var streamDaemonCommand = func(configPath string) (*exec.Cmd, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return exec.Command(exe, "stream-daemon", "serve", "--config", configPath), nil //nolint:gosec // Re-executes the current binary with its generated config.
}

func newPlayURLCmd(flags *rootFlags) *cobra.Command {
	var opts singleStreamOptions
	var playlistMode bool
	var noPlaylist bool
	var playlistLimit int

	cmd := &cobra.Command{
		Use:          "play-url <url>",
		Short:        "Play a URL through a Sonos-safe local stream proxy",
		Long:         "Resolves common media pages with yt-dlp when useful, starts a short-lived local MP3 proxy, points Sonos at it, and exits the proxy when playback ends or goes idle.\n\nUnambiguous YouTube / YouTube Music playlist URLs (`?list=…` with no video id) are auto-detected and every track is enqueued. Use --playlist or --no-playlist to override the detection on ambiguous watch+playlist URLs.",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateTarget(flags); err != nil {
				return err
			}
			rawURL := strings.TrimSpace(args[0])
			if rawURL == "" {
				return errors.New("url is required")
			}

			if playlistMode && noPlaylist {
				return errors.New("--playlist and --no-playlist are mutually exclusive")
			}
			runAsPlaylist := playlistMode || (!noPlaylist && looksLikePlaylistURL(rawURL))
			if runAsPlaylist {
				return runPlayURLPlaylist(cmd, flags, rawURL, playlistRunOptions{
					YTDLPPath:   opts.ytDLPPath,
					FFmpegPath:  opts.ffmpegPath,
					MediaFormat: opts.mediaFormat,
					Bitrate:     opts.bitrate,
					Port:        opts.port,
					Limit:       playlistLimit,
				})
			}

			return runSingleStream(cmd, flags, rawURL, "play-url", opts)
		},
	}

	cmd.Flags().StringVar(&opts.resolverMode, "resolver", "auto", "Resolver mode: auto|direct|yt-dlp")
	cmd.Flags().StringVar(&opts.ytDLPPath, "yt-dlp", ytdlp.DefaultPath, "Path to yt-dlp")
	cmd.Flags().StringVar(&opts.ffmpegPath, "ffmpeg", streamproxy.DefaultFFmpegPath, "Path to ffmpeg")
	cmd.Flags().StringVar(&opts.mediaFormat, "media-format", ytdlp.DefaultFormat, "yt-dlp media format selector")
	cmd.Flags().StringVar(&opts.title, "title", "", "Override display title")
	cmd.Flags().StringVar(&opts.provider, "provider", "", "Override provider/source label")
	cmd.Flags().StringVar(&opts.bitrate, "bitrate", streamproxy.DefaultBitrate, "MP3 proxy bitrate")
	cmd.Flags().BoolVar(&playlistMode, "playlist", false, "Force playlist mode (enumerate every track and enqueue)")
	cmd.Flags().BoolVar(&noPlaylist, "no-playlist", false, "Force single-track mode for playlist URLs")
	cmd.Flags().IntVar(&playlistLimit, "playlist-limit", 0, "Maximum number of items to enqueue when in playlist mode (0 = no limit)")
	cmd.Flags().IntVar(&opts.port, "port", 0, "Local proxy port (default: random free port)")
	return cmd
}

type singleStreamOptions struct {
	resolverMode string
	ytDLPPath    string
	ffmpegPath   string
	mediaFormat  string
	title        string
	provider     string
	bitrate      string
	port         int
}

func runSingleStream(cmd *cobra.Command, flags *rootFlags, rawURL, action string, opts singleStreamOptions) error {
	ctx := cmd.Context()
	resolver := streamproxy.Resolver{YTDLPPath: opts.ytDLPPath, Format: opts.mediaFormat}
	src, err := resolver.Resolve(ctx, rawURL, opts.resolverMode)
	if err != nil {
		return err
	}
	if strings.TrimSpace(opts.title) != "" {
		src.Title = strings.TrimSpace(opts.title)
	}
	if strings.TrimSpace(opts.provider) != "" {
		src.Provider = strings.TrimSpace(opts.provider)
	}

	target, err := newPlayURLTarget(ctx, flags)
	if err != nil {
		return err
	}

	localIP, err := chooseLocalIP(target.ip)
	if err != nil {
		return err
	}
	listenPort := opts.port
	if listenPort == 0 {
		listenPort, err = freeTCPPort()
		if err != nil {
			return err
		}
	}

	proxyPath := privateStreamPath("Sonos%20CLI.mp3")
	publicURL := fmt.Sprintf("http://%s:%d%s", localIP, listenPort, proxyPath)
	cfg := streamproxy.ServerConfig{
		Source:      src,
		Addr:        fmt.Sprintf("0.0.0.0:%d", listenPort),
		Path:        proxyPath,
		YTDLPPath:   opts.ytDLPPath,
		FFmpegPath:  opts.ffmpegPath,
		Format:      opts.mediaFormat,
		Bitrate:     opts.bitrate,
		IdleTimeout: 20 * time.Second,
	}
	daemon, err := launchStreamDaemon(ctx, cfg, publicURL)
	if err != nil {
		return err
	}
	playing := false
	defer func() {
		if !playing {
			daemon.stop()
		}
	}()

	meta := sonos.BuildStreamProxyMeta(src.DisplayTitle(), src.DisplayProvider())
	uri := publicURL
	if err := target.client.SetAVTransportURI(ctx, uri, meta); err != nil {
		return err
	}
	if err := target.client.Play(ctx); err != nil {
		return err
	}
	state, err := waitForStreamPlayback(ctx, target.client.GetTransportInfo, daemon)
	if err != nil {
		return err
	}
	playing = true

	out := map[string]any{
		"title":     src.DisplayTitle(),
		"provider":  src.DisplayProvider(),
		"sourceUrl": rawURL,
		"publicUrl": daemon.PublicURL,
		"uri":       uri,
		"pid":       daemon.PID,
		"logPath":   daemon.LogPath,
		"state":     state,
	}
	if action == "play-youtube" {
		out["formatId"] = src.FormatID
		out["ext"] = src.Ext
		out["acodec"] = src.ACodec
	} else {
		out["useYTDLP"] = src.UseYTDLP
	}
	return writeOK(cmd, flags, action, out)
}

// privateStreamPath keeps other devices on the network from guessing the stream:
// yt-dlp may be configured with cookies for private media.
func privateStreamPath(name string) string {
	return "/" + rand.Text() + "/" + name
}

func waitForStreamPlayback(ctx context.Context, getTransportInfo func(context.Context) (sonos.TransportInfo, error), daemon streamDaemonInfo) (string, error) {
	pollCtx, cancel := context.WithTimeout(ctx, 50*time.Second) // outlasts the proxy's limit for a silent source
	defer cancel()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	var state string
	stopped := false
	for pollCtx.Err() == nil {
		select {
		case <-pollCtx.Done():
		case <-ticker.C:
		}
		if pollCtx.Err() != nil {
			break
		}

		info, err := getTransportInfo(pollCtx)
		if pollCtx.Err() != nil {
			break
		}
		if err != nil {
			return state, ctx.Err()
		}
		state = info.State
		nowStopped := state == "STOPPED" || state == "NO_MEDIA_PRESENT"
		health := streamproxy.HealthWaiting
		if (state == "PLAYING" || (stopped && nowStopped)) && daemon.health != nil {
			health = daemon.health(pollCtx)
		}
		switch state {
		case "PLAYING":
			if health == streamproxy.HealthPlaying || health == streamproxy.HealthComplete {
				return state, ctx.Err()
			}
		case "STOPPED", "NO_MEDIA_PRESENT":
			if stopped {
				if health == streamproxy.HealthComplete {
					return state, ctx.Err()
				}
				if err := ctx.Err(); err != nil {
					return state, err
				}
				return state, fmt.Errorf("speaker stopped before audio started (daemon log: %s)", daemon.LogPath)
			}
		}
		stopped = nowStopped
	}
	if ctx.Err() != nil || state == "PLAYING" || state == "TRANSITIONING" {
		return state, ctx.Err()
	}
	return state, fmt.Errorf("speaker did not start playback (state %q, daemon log: %s)", state, daemon.LogPath)
}

func launchStreamProxyDaemon(ctx context.Context, cfg streamproxy.ServerConfig, publicURL string) (streamDaemonInfo, error) {
	cfg.HealthToken = rand.Text()

	cfg, err := cfg.Normalize(ctx)
	if err != nil {
		return streamDaemonInfo{}, err
	}

	dir, err := streamProxyDir()
	if err != nil {
		return streamDaemonInfo{}, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return streamDaemonInfo{}, err
	}

	configFile, err := os.CreateTemp(dir, "stream-*.json")
	if err != nil {
		return streamDaemonInfo{}, err
	}
	configPath := configFile.Name()
	defer func() { _ = os.Remove(configPath) }()
	if err := json.NewEncoder(configFile).Encode(cfg); err != nil {
		_ = configFile.Close()
		return streamDaemonInfo{}, err
	}
	if err := configFile.Close(); err != nil {
		return streamDaemonInfo{}, err
	}

	proc, err := streamDaemonCommand(configPath)
	if err != nil {
		return streamDaemonInfo{}, err
	}
	logPath := filepath.Join(dir, "streamd.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600) //nolint:gosec // logPath is created under the user's cache directory.
	if err != nil {
		return streamDaemonInfo{}, err
	}
	defer func() { _ = logFile.Close() }()

	proc.Stdout = logFile
	proc.Stderr = logFile
	detachProcess(proc)
	if err := proc.Start(); err != nil {
		return streamDaemonInfo{}, err
	}
	procExited := make(chan error, 1)
	reaped := make(chan struct{})
	go func() {
		procExited <- proc.Wait()
		close(reaped)
	}()
	stop := func() {
		// SIGTERM lets the daemon end its ffmpeg and yt-dlp processes. Windows can only kill.
		if proc.Process.Signal(syscall.SIGTERM) == nil {
			select {
			case <-reaped:
				return
			case <-time.After(3 * time.Second):
			}
		}
		_ = proc.Process.Kill()
		<-reaped
	}

	healthURL, err := streamProxyHealthURL(publicURL, cfg.HealthToken)
	if err != nil {
		stop()
		return streamDaemonInfo{}, err
	}
	if err := waitForStreamProxy(ctx, healthURL, procExited, 5*time.Second); err != nil {
		stop()
		return streamDaemonInfo{}, err
	}

	health := func(ctx context.Context) string { return streamProxyHealth(ctx, healthURL) }
	return streamDaemonInfo{PID: proc.Process.Pid, PublicURL: publicURL, LogPath: logPath, stop: stop, health: health}, nil
}

func streamProxyHealth(ctx context.Context, healthURL string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
	if err != nil {
		return streamproxy.HealthWaiting
	}
	client := &http.Client{
		Timeout:       500 * time.Millisecond,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req) //nolint:gosec // URL points to the local, token-protected proxy.
	if err != nil {
		return streamproxy.HealthWaiting
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(len(streamproxy.HealthComplete)+1)))
	if err == nil && resp.StatusCode == http.StatusOK {
		switch string(body) {
		case streamproxy.HealthPlaying:
			return streamproxy.HealthPlaying
		case streamproxy.HealthComplete:
			return streamproxy.HealthComplete
		}
	}
	return streamproxy.HealthWaiting
}

func streamProxyDir() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "sonoscli", "stream-daemon"), nil
}

func streamProxyHealthURL(publicURL, token string) (string, error) {
	u, err := url.Parse(publicURL)
	if err != nil {
		return "", err
	}
	u.Path = streamproxy.HealthPath
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	if token != "" {
		q := u.Query()
		q.Set(streamproxy.HealthTokenQuery, token)
		u.RawQuery = q.Encode()
	}
	return u.String(), nil
}

func waitForStreamProxy(ctx context.Context, healthURL string, procExited <-chan error, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 500 * time.Millisecond}
	for time.Now().Before(deadline) {
		select {
		case err := <-procExited:
			return streamProxyExitedError(err)
		default:
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodHead, healthURL, nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req) //nolint:gosec // URL points to the local proxy URL this process just generated.
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				select {
				case err := <-procExited:
					return streamProxyExitedError(err)
				case <-time.After(150 * time.Millisecond):
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}
		}
		select {
		case err := <-procExited:
			return streamProxyExitedError(err)
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
	return fmt.Errorf("stream proxy did not start at %s", healthURL)
}

func streamProxyExitedError(err error) error {
	if err == nil {
		return errors.New("stream proxy exited before readiness")
	}
	return fmt.Errorf("stream proxy exited before readiness: %w", err)
}

func localIPForRemote(remoteIP string) (string, error) {
	remoteIP = strings.TrimSpace(remoteIP)
	if remoteIP != "" {
		conn, err := net.DialTimeout("udp", net.JoinHostPort(remoteIP, "1400"), time.Second)
		if err == nil {
			defer func() { _ = conn.Close() }()
			if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok && addr.IP != nil {
				return addr.IP.String(), nil
			}
		}
	}

	ifaces, err := net.Interfaces()
	if err != nil {
		return "", err
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipNet.IP.To4()
			if ip != nil {
				return ip.String(), nil
			}
		}
	}
	return "", errors.New("could not determine a LAN IP for the stream proxy")
}

func freeTCPPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer func() { _ = ln.Close() }()
	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return 0, err
	}
	return n, nil
}
