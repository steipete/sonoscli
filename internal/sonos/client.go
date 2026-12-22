package sonos

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"
)

// DefaultTimeout is the default timeout for discovery and speaker network calls.
const DefaultTimeout = 15 * time.Second

type Client struct {
	IP   string
	Port int
	HTTP *http.Client
	curl func(context.Context, *http.Request, time.Duration) (*http.Response, error)
}

func NewClient(ip string, timeout time.Duration) *Client {
	return &Client{
		IP:   ip,
		Port: 1400,
		HTTP: defaultHTTPClient(timeout),
	}
}

func (c *Client) baseURL() string {
	return fmt.Sprintf("http://%s:%d", c.IP, cmp.Or(c.Port, 1400))
}

func localIP(host string) bool {
	ip := net.ParseIP(host)
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}

func defaultHTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	dialer := &net.Dialer{Timeout: timeout}
	tr := &http.Transport{
		// Avoid routing local Sonos traffic via HTTP proxy env vars.
		Proxy: func(req *http.Request) (*url.URL, error) {
			if localIP(req.URL.Hostname()) {
				return nil, nil
			}
			return http.ProxyFromEnvironment(req)
		},

		DialContext:         dialer.DialContext,
		DisableKeepAlives:   true,
		ForceAttemptHTTP2:   false,
		TLSHandshakeTimeout: timeout,
	}

	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
	}
}

func getBytes(ctx context.Context, uri, resource string, limit int64, do func(*http.Request) (*http.Response, error)) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, uri, nil)
	if err != nil {
		return nil, err
	}
	resp, err := do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%s: http %s", resource, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}
