package sonos

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"
)

const (
	requestUnsent int32 = iota
	requestWriting
	requestPossiblySent
)

func (c *Client) doRequest(req *http.Request, readOnly bool) (*http.Response, error) {
	ctx := req.Context()
	var writeState atomic.Int32
	if !readOnly {
		trace := &httptrace.ClientTrace{
			GotConn:      func(httptrace.GotConnInfo) { writeState.CompareAndSwap(requestUnsent, requestWriting) },
			WroteHeaders: func() { writeState.Store(requestPossiblySent) },
			WroteRequest: func(info httptrace.WroteRequestInfo) {
				if info.Err == nil {
					writeState.Store(requestPossiblySent)
				} else {
					writeState.CompareAndSwap(requestWriting, requestUnsent)
				}
			},
		}
		req = req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
	}

	resp, err := c.HTTP.Do(req) //nolint:gosec // Primary client request is built from validated Sonos URLs.
	if err == nil {
		return resp, nil
	}
	// A timeout can return while a write is pending, and a failed write can leave partial data.
	if writeState.Load() != requestUnsent && isTimeoutLike(err) {
		return nil, actionMayHaveBeenApplied(err)
	}
	if !shouldCurlFallback(req, err) {
		return nil, err
	}

	timeout := fallbackTimeout(ctx, c.HTTP.Timeout)
	curl := c.curl
	if curl == nil {
		curl = curlRoundTrip
	}
	curlResp, curlErr := curl(ctx, req, timeout)
	if curlErr != nil {
		err = fmt.Errorf("%w (curl fallback failed: %w)", err, curlErr)
		const curlTimeoutExitCode = 28
		exitErr, ok := errors.AsType[*exec.ExitError](curlErr)
		curlTimedOut := ok && exitErr.ExitCode() == curlTimeoutExitCode
		if !readOnly && (curlTimedOut || isTimeoutLike(curlErr) || errors.Is(ctx.Err(), context.DeadlineExceeded)) {
			return nil, actionMayHaveBeenApplied(err)
		}
		return nil, err
	}
	return curlResp, nil
}

func actionMayHaveBeenApplied(err error) error {
	return fmt.Errorf("action may have been applied: %w", err)
}

func fallbackTimeout(ctx context.Context, clientTimeout time.Duration) time.Duration {
	timeout := clientTimeout
	if dl, ok := ctx.Deadline(); ok {
		remain := time.Until(dl)
		if remain > 0 && (timeout <= 0 || remain < timeout) {
			timeout = remain
		}
	}
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	return timeout
}

func shouldCurlFallback(req *http.Request, err error) bool {
	return (req.URL.Scheme == "http" || req.URL.Scheme == "https") && localIP(req.URL.Hostname()) && isTimeoutLike(err)
}

func isTimeoutLike(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	if netErr, ok := errors.AsType[net.Error](err); ok && netErr.Timeout() {
		return true
	}
	// Go's http client often wraps timeouts as a string like:
	// "context deadline exceeded (Client.Timeout exceeded while awaiting headers)"
	msg := err.Error()
	return strings.Contains(msg, "Client.Timeout exceeded") || strings.Contains(msg, "timeout")
}

func curlRoundTrip(ctx context.Context, req *http.Request, timeout time.Duration) (*http.Response, error) {
	curlPath, err := exec.LookPath("curl")
	if err != nil {
		return nil, err
	}

	var body []byte
	if req.GetBody != nil {
		rc, err := req.GetBody()
		if err != nil {
			return nil, err
		}
		body, err = io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			return nil, err
		}
	}

	seconds := fmt.Sprintf("%.3f", timeout.Seconds())
	args := []string{
		"--disable",
		"--silent",
		"--show-error",
		"--raw", "--http1.1", "--include",
		"--noproxy", "*",
		"--max-time", seconds,
		"--connect-timeout", seconds,
		"--request", req.Method,
	}

	// Forward headers (best-effort).
	for k, vals := range req.Header {
		for _, v := range vals {
			args = append(args, "--header", k+": "+v)
		}
	}

	// Avoid 100-continue behavior.
	args = append(args, "--header", "Expect:")

	if len(body) > 0 {
		args = append(args, "--data-binary", "@-")
	}
	args = append(args, req.URL.String())

	cmd := exec.CommandContext(ctx, curlPath, args...) //nolint:gosec // curl path is resolved once and args mirror the validated HTTP request.
	if len(body) > 0 {
		cmd.Stdin = bytes.NewReader(body)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("curl: %w: %s", err, strings.TrimSpace(stderr.String()))
	}

	return parseCurlResponse(out, req)
}

func parseCurlResponse(out []byte, req *http.Request) (*http.Response, error) {
	r := bufio.NewReader(bytes.NewReader(out))
	for {
		resp, err := http.ReadResponse(r, req)
		if err != nil {
			return nil, err
		}
		// Skip interim responses (e.g. 100 Continue).
		if resp.StatusCode < 100 || resp.StatusCode >= 200 || resp.StatusCode == http.StatusSwitchingProtocols {
			return resp, nil
		}
		_ = resp.Body.Close()
	}
}
