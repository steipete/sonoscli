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

	"github.com/steipete/sonoscli/internal/streamproxy"
)

type streamDaemonInfo struct {
	PID       int
	PublicURL string
	LogPath   string
	stop      func()
	health    func(context.Context) string
}

func streamDaemonCommand(configPath string) (*exec.Cmd, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return exec.Command(exe, "stream-daemon", "serve", "--config", configPath), nil //nolint:gosec // Re-executes the current binary with its generated config.
}

func (a *app) launchStreamProxyDaemon(ctx context.Context, cfg streamproxy.ServerConfig, publicURL string) (streamDaemonInfo, error) {
	cfg.HealthToken = rand.Text()

	cfg, err := cfg.Normalize(ctx)
	if err != nil {
		return streamDaemonInfo{}, err
	}

	if a.cacheErr != nil {
		return streamDaemonInfo{}, a.cacheErr
	}
	dir := filepath.Join(a.cacheDir, "stream-daemon")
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

	proc, err := a.daemonCommand(configPath)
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

func localIPForRemote(ctx context.Context, remoteAddr string) (string, error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, "udp", remoteAddr)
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

func (a *app) streamAddress(ctx context.Context, ip string) (string, error) {
	if ip = strings.TrimSpace(ip); ip != "" {
		ctx, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		if addr, err := a.localIP(ctx, net.JoinHostPort(ip, "1400")); err == nil {
			return addr, nil
		}
	}
	return firstLANAddress()
}

func firstLANAddress() (string, error) {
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

func freeTCPPort(ctx context.Context) (int, error) {
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer func() { _ = ln.Close() }()
	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(port)
}

func (a *app) streamConfig(ctx context.Context, ip string, opts streamOptions) (streamproxy.ServerConfig, string, error) {
	localIP, err := a.streamAddress(ctx, ip)
	if err != nil {
		return streamproxy.ServerConfig{}, "", err
	}
	port := opts.port
	if port == 0 {
		port, err = freeTCPPort(ctx)
		if err != nil {
			return streamproxy.ServerConfig{}, "", err
		}
	}
	return streamproxy.ServerConfig{
		Addr:       fmt.Sprintf("0.0.0.0:%d", port),
		YTDLPPath:  opts.ytDLPPath,
		FFmpegPath: opts.ffmpegPath,
		Format:     opts.mediaFormat,
		Bitrate:    opts.bitrate,
	}, fmt.Sprintf("http://%s:%d", localIP, port), nil
}
