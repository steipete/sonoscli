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

var ssdpListenUDP = func(network string, laddr *net.UDPAddr) (ssdpUDPConn, error) {
	return net.ListenUDP(network, laddr)
}

func ssdpDiscover(ctx context.Context, report func(ssdpResult)) error {
	payload := []byte(strings.Join([]string{
		"M-SEARCH * HTTP/1.1",
		"HOST: 239.255.255.250:1900",
		`MAN: "ssdp:discover"`,
		"MX: 1",
		"ST: urn:schemas-upnp-org:device:ZonePlayer:1",
		"", "",
	}, "\r\n"))

	if err := ctx.Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil
		}
		return err
	}
	conn, err := ssdpListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero})
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	dst := &net.UDPAddr{IP: net.IPv4(239, 255, 255, 250), Port: 1900}
	nextSend := time.Now()
	interval := 300 * time.Millisecond
	if deadline, ok := ctx.Deadline(); ok {
		interval = min(interval, deadline.Sub(nextSend)/3)
	}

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
		if err := conn.SetReadDeadline(nextSend); err != nil {
			if ctx.Err() != nil {
				break
			}
			return err
		}
		n, _, err := conn.ReadFromUDP(buf)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			var nerr net.Error
			if errors.As(err, &nerr) && nerr.Timeout() {
				continue
			}
			return err
		}
		if res, ok := parseSSDPResponse(buf[:n]); ok && res.Location != "" {
			slog.Debug("ssdp: response", "location", res.Location, "usn", res.USN, "server", res.Server)
			report(res)
		}
	}

	if err := ctx.Err(); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if !sent {
		return sendErr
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
