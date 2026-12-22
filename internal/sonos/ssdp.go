package sonos

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"strings"
	"time"
)

type ssdpResult struct {
	Location string
	USN      string
	ST       string
	Server   string
}

type ssdpUDPConn interface {
	WriteToUDP(b []byte, addr *net.UDPAddr) (int, error)
	ReadFromUDP(b []byte) (int, *net.UDPAddr, error)
	SetReadDeadline(t time.Time) error
	Close() error
}

func ssdpDiscover(ctx context.Context, report func(ssdpResult), open func() (ssdpUDPConn, error)) error {
	if err := ctx.Err(); err != nil {
		return ssdpContextError(ctx)
	}
	conn, err := open()
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	return searchSSDP(ctx, conn, report)
}

func ssdpContextError(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil
	}
	return ctx.Err()
}

func searchSSDP(ctx context.Context, conn ssdpUDPConn, report func(ssdpResult)) error {
	payload := []byte(strings.Join([]string{
		"M-SEARCH * HTTP/1.1",
		"HOST: 239.255.255.250:1900",
		`MAN: "ssdp:discover"`,
		"MX: 1",
		"ST: urn:schemas-upnp-org:device:ZonePlayer:1",
		"", "",
	}, "\r\n"))

	dst := &net.UDPAddr{IP: net.IPv4(239, 255, 255, 250), Port: 1900}
	nextSend := time.Now()
	interval := ssdpInterval(ctx, nextSend)

	var sends int
	var sent bool
	var sendErr error
	buf := make([]byte, 64*1024)
	for ctx.Err() == nil {
		if sends < 3 && !time.Now().Before(nextSend) {
			sends++
			if _, err := conn.WriteToUDP(payload, dst); err != nil {
				slog.Debug("ssdp: M-SEARCH send failed", "attempt", sends, "err", err)
				sendErr = errors.Join(sendErr, err)
			} else {
				slog.Debug("ssdp: sent M-SEARCH", "attempt", sends, "dst", dst)
				sent = true
			}
			nextSend = time.Now().Add(interval)
		}
		if sends == 3 && !sent {
			break
		}

		if sends == 3 {
			nextSend = time.Time{}
		}
		if err := readSSDP(conn, nextSend, buf, report); err != nil {
			if ctx.Err() != nil {
				break
			}
			return err
		}
	}
	if err := ssdpContextError(ctx); err != nil {
		return err
	}
	if !sent {
		return sendErr
	}
	return nil
}

func ssdpInterval(ctx context.Context, start time.Time) time.Duration {
	const interval = 300 * time.Millisecond
	if deadline, ok := ctx.Deadline(); ok {
		return min(interval, deadline.Sub(start)/3)
	}
	return interval
}

func readSSDP(conn ssdpUDPConn, deadline time.Time, buf []byte, report func(ssdpResult)) error {
	if err := conn.SetReadDeadline(deadline); err != nil {
		return err
	}
	n, _, err := conn.ReadFromUDP(buf)
	if err != nil {
		if nerr, ok := errors.AsType[net.Error](err); ok && nerr.Timeout() {
			return nil
		}
		return err
	}
	if res, ok := parseSSDPResponse(buf[:n]); ok && res.Location != "" {
		slog.Debug("ssdp: response", "location", res.Location, "usn", res.USN, "server", res.Server)
		report(res)
	}
	return nil
}

func parseSSDPResponse(b []byte) (ssdpResult, bool) {
	// SSDP responses are HTTP-like with CRLF line endings.
	s := bufio.NewScanner(bytes.NewReader(b))
	s.Split(bufio.ScanLines)

	// First line should be "HTTP/1.1 200 OK"
	if !s.Scan() {
		return ssdpResult{}, false
	}
	first := strings.TrimSpace(s.Text())
	if !strings.HasPrefix(first, "HTTP/") {
		return ssdpResult{}, false
	}

	headers := map[string]string{}
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if line == "" {
			break
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		headers[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
	}

	return ssdpResult{
		Location: headers["location"],
		USN:      headers["usn"],
		ST:       headers["st"],
		Server:   headers["server"],
	}, true
}

func hostToIP(location string) (string, error) {
	u, err := url.Parse(location)
	if err != nil {
		return "", err
	}
	host := u.Hostname()
	if host == "" {
		return "", fmt.Errorf("location host missing: %q", location)
	}
	return host, nil
}
