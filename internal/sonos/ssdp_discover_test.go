package sonos

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

type fakeSSDPConn struct {
	sendError func(int) error
	writes    []time.Time
	reads     [][]byte
	deadline  time.Time
	closed    chan struct{}
	closeOnce sync.Once
}

func (c *fakeSSDPConn) WriteToUDP(b []byte, addr *net.UDPAddr) (int, error) {
	if addr.String() != "239.255.255.250:1900" || !strings.Contains(string(b), "M-SEARCH * HTTP/1.1") {
		return 0, fmt.Errorf("unexpected SSDP search %s %q", addr, b)
	}
	c.writes = append(c.writes, time.Now())
	if c.sendError != nil {
		if err := c.sendError(len(c.writes)); err != nil {
			return 0, err
		}
	}
	return len(b), nil
}

func (c *fakeSSDPConn) ReadFromUDP(b []byte) (int, *net.UDPAddr, error) {
	if len(c.writes) >= 2 && len(c.reads) > 0 {
		n := copy(b, c.reads[0])
		c.reads = c.reads[1:]
		return n, nil, nil
	}
	var deadline <-chan time.Time
	if !c.deadline.IsZero() {
		timer := time.NewTimer(time.Until(c.deadline))
		defer timer.Stop()
		deadline = timer.C
	}
	select {
	case <-c.closed:
		return 0, nil, net.ErrClosed
	case <-deadline:
		return 0, nil, context.DeadlineExceeded
	}
}

func (c *fakeSSDPConn) SetReadDeadline(t time.Time) error {
	c.deadline = t
	return nil
}

func (c *fakeSSDPConn) Close() error {
	c.closeOnce.Do(func() { close(c.closed) })
	return nil
}

func fakeSSDPSocket(t *testing.T, conn *fakeSSDPConn) {
	t.Helper()
	old := ssdpListenUDP
	t.Cleanup(func() { ssdpListenUDP = old })
	ssdpListenUDP = func(string, *net.UDPAddr) (ssdpUDPConn, error) { return conn, nil }
}

func TestSSDPRetriesInitialSendFailureAndStreamsReplies(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		conn := &fakeSSDPConn{
			closed: make(chan struct{}),
			sendError: func(attempt int) error {
				if attempt == 1 {
					return syscall.EHOSTUNREACH
				}
				return nil
			},
			reads: [][]byte{
				[]byte("HTTP/1.1 200 OK\r\nLOCATION: http://192.0.2.10:1400/xml/device_description.xml\r\n\r\n"),
			},
		}
		fakeSSDPSocket(t, conn)
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		defer cancel()
		var reportedAt time.Duration
		if err := ssdpDiscover(ctx, func(r ssdpResult) {
			reportedAt = time.Since(start)
			if !strings.Contains(r.Location, "192.0.2.10") {
				t.Errorf("unexpected response: %+v", r)
			}
		}); err != nil {
			t.Fatal(err)
		}
		if reportedAt != 300*time.Millisecond || len(conn.writes) != 3 ||
			conn.writes[2].Sub(conn.writes[1]) != 300*time.Millisecond || time.Since(start) != 1500*time.Millisecond {
			t.Fatalf("reported after %s, sends %v, finished after %s", reportedAt, conn.writes, time.Since(start))
		}
	})
}

func TestSSDPCancellationClosesBlockedSocket(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fakeSSDPSocket(t, &fakeSSDPConn{closed: make(chan struct{})})
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- ssdpDiscover(ctx, func(ssdpResult) {}) }()
		synctest.Wait()
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("expected cancellation, got %v", err)
		}
	})
}
