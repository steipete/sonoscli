package sonos

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSpeakerCurlFallback(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ method, body string }{
		{http.MethodGet, `<root><device><manufacturer>Sonos</manufacturer><roomName>Office</roomName><UDN>uuid:RINCON_123</UDN></device></root>`},
		{http.MethodPost, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><Response><ZoneGroupState>ZGS</ZoneGroupState></Response></s:Body></s:Envelope>`},
	} {
		c := &Client{IP: "192.168.0.21", HTTP: &http.Client{Transport: roundTripperFunc(timeoutRequest)}}
		c.curl = func(_ context.Context, req *http.Request, _ time.Duration) (*http.Response, error) {
			if req.Method != tc.method {
				t.Fatalf("method %s, want %s", req.Method, tc.method)
			}
			if req.Method == http.MethodPost {
				body, err := req.GetBody()
				if err != nil {
					t.Fatal(err)
				}
				raw, _ := ioReadAllLimit(body, 1<<20)
				if req.Header.Get("SOAPACTION") == "" || req.Header.Get("Content-Type") == "" || !strings.Contains(string(raw), "<u:GetZoneGroupState") {
					t.Fatalf("missing SOAP request: %v %s", req.Header, raw)
				}
			}
			return httpResponse(200, tc.body), nil
		}
		if tc.method == http.MethodGet {
			dev, err := c.GetDeviceDescription(t.Context())
			if err != nil || dev.Name != "Office" || dev.UDN != "RINCON_123" || dev.IP != c.IP {
				t.Fatalf("device %v, error %v", dev, err)
			}
		} else {
			out, err := c.soapCall(t.Context(), controlZoneGroupTopology, urnZoneGroupTopology, "GetZoneGroupState")
			if err != nil || out["ZoneGroupState"] != "ZGS" {
				t.Fatalf("topology %v, error %v", out, err)
			}
		}
	}
}

func timeoutRequest(*http.Request) (*http.Response, error) { return nil, context.DeadlineExceeded }

func TestSOAPTimeoutReplay(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		action, stage string
		replay        bool
	}{
		{"Next", "dial", true},
		{"Next", "failed write", true},
		{"Next", "pending", false},
		{"Next", "headers", false},
		{"AddURIToQueue", "sent", false},
		{"GetZoneGroupState", "sent", true},
		{"Browse", "sent", true},
		{"ListAvailableServices", "sent", true},
	} {
		t.Run(tc.action+"/"+tc.stage, func(t *testing.T) {
			t.Parallel()
			calls := 0
			c := &Client{IP: "127.0.0.1", HTTP: &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				if trace := httptrace.ContextClientTrace(req.Context()); trace != nil && tc.stage != "dial" {
					trace.GotConn(httptrace.GotConnInfo{})
					switch tc.stage {
					case "failed write":
						trace.WroteRequest(httptrace.WroteRequestInfo{Err: context.DeadlineExceeded})
					case "headers":
						trace.WroteHeaders()
						trace.WroteRequest(httptrace.WroteRequestInfo{Err: context.DeadlineExceeded})
					case "sent":
						trace.WroteRequest(httptrace.WroteRequestInfo{})
					}
				}
				return nil, context.DeadlineExceeded
			})}}
			c.curl = func(context.Context, *http.Request, time.Duration) (*http.Response, error) {
				calls++
				return httpResponse(200, ""), nil
			}
			_, err := c.soapCall(t.Context(), controlAVTransport, urnAVTransport, tc.action)
			if tc.replay {
				if err != nil || calls != 2 {
					t.Fatalf("want successful replay, got %d calls and %v", calls, err)
				}
			} else if calls != 1 || !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "may have been applied") {
				t.Fatalf("want uncertain action without replay, got %d calls and %v", calls, err)
			}
		})
	}
}

func TestRealCurlResponseFraming(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl not installed")
	}
	const body = "first chunk\r\nsecond chunk\x00end"
	for _, framing := range []string{"chunked", "Content-Length"} {
		t.Run(framing, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Proto != "HTTP/1.1" {
					t.Errorf("protocol %s", r.Proto)
				}
				w.Header().Set("Content-Type", "text/plain")
				if framing == "Content-Length" {
					w.Header().Set("Content-Length", strconv.Itoa(len(body)))
				}
				_, _ = io.WriteString(w, body[:11])
				if framing == "chunked" {
					if err := http.NewResponseController(w).Flush(); err != nil {
						t.Error(err)
					}
				}
				_, _ = io.WriteString(w, body[11:])
			}))
			t.Cleanup(srv.Close)
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := curlRoundTrip(t.Context(), req, 5*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()
			got, err := io.ReadAll(resp.Body)
			if err != nil || string(got) != body || resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/plain" {
				t.Fatalf("status %s, body %q, error %v", resp.Status, got, err)
			}
			if framing == "chunked" && !slices.Equal(resp.TransferEncoding, []string{"chunked"}) || framing == "Content-Length" && resp.ContentLength != int64(len(body)) {
				t.Errorf("framing: %v, length %d", resp.TransferEncoding, resp.ContentLength)
			}
		})
	}
}

func TestCurlRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name   string
		script string
	}{
		{
			name: "bypasses proxies",
			script: `while [ "$#" -gt 0 ]; do
  if [ "$1" = "--noproxy" ] && [ "$2" = "*" ]; then
    printf 'HTTP/1.1 200 OK\r\n\r\nhello'
    exit 0
  fi
  shift
done
printf 'missing --noproxy wildcard\n' >&2
exit 1
`,
		},
		{
			name: "ignores stderr warnings in response",
			script: `printf 'curl warning\n' >&2
printf 'HTTP/1.1 200 OK\r\n\r\nhello'
`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setFakeCurl(t, tc.script)
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://127.0.0.1/", nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := curlRoundTrip(t.Context(), req, time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()
			body, err := io.ReadAll(resp.Body)
			if err != nil || resp.StatusCode != http.StatusOK || string(body) != "hello" {
				t.Fatalf("got status %d, body %q, error %v", resp.StatusCode, body, err)
			}
		})
	}
}

func TestSoapCall_MutationCurlTimeout(t *testing.T) {
	setFakeCurl(t, "printf 'operation timed out\n' >&2\nexit 28\n")
	client := &http.Client{Transport: roundTripperFunc(timeoutRequest), Timeout: time.Second}
	_, err := (&Client{IP: "127.0.0.1", HTTP: client}).soapCall(t.Context(), controlAVTransport, urnAVTransport, "Next")
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "may have been applied") {
		t.Fatalf("expected uncertain action timeout, got %v", err)
	}
}

func setFakeCurl(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if err := os.WriteFile(filepath.Join(dir, "curl"), []byte("#!/bin/sh\n"+script), 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestCurlFallbackExcluded(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		ip  string
		err error
	}{
		{"8.8.8.8", context.DeadlineExceeded}, {"192.168.0.21", errors.New("connection refused")},
	} {
		c := &Client{IP: tc.ip, HTTP: &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) { return nil, tc.err })}}
		c.curl = func(context.Context, *http.Request, time.Duration) (*http.Response, error) {
			t.Fatal("unexpected curl fallback")
			return nil, nil
		}
		if _, err := c.GetDeviceDescription(t.Context()); !errors.Is(err, tc.err) {
			t.Errorf("%s: %v", tc.ip, err)
		}
	}
}

func TestParseCurlResponse_SkipsInterim100(t *testing.T) {
	t.Parallel()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://192.168.0.21:1400/", nil)
	raw := []byte("HTTP/1.1 100 Continue\r\n\r\nHTTP/1.1 103 Early Hints\r\n\r\nHTTP/1.1 200 OK\r\nContent-Type: text/plain\r\n\r\nok")
	resp, err := parseCurlResponse(raw, req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/plain" {
		t.Fatalf("response %s, headers %v", resp.Status, resp.Header)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(b) != "ok" {
		t.Fatalf("body: got %q, want %q", string(b), "ok")
	}
}

func TestSOAPTimeoutAfterDelivery(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"AddURIToQueue", "Browse"} {
		t.Run(action, func(t *testing.T) {
			t.Parallel()
			var received atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				received.Add(1)
				raw, err := io.ReadAll(r.Body)
				if err != nil || !strings.Contains(string(raw), "<u:"+action+" ") {
					t.Errorf("body %q, %v", raw, err)
				}
			}))
			t.Cleanup(srv.Close)
			addr := srv.Listener.Addr().(*net.TCPAddr)
			c := &Client{IP: addr.IP.String(), Port: addr.Port, HTTP: &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				resp, err := srv.Client().Transport.RoundTrip(req)
				if err != nil {
					return nil, err
				}
				_ = resp.Body.Close()
				return nil, context.DeadlineExceeded
			})}}
			c.curl = func(ctx context.Context, req *http.Request, _ time.Duration) (*http.Response, error) {
				replay := req.Clone(ctx)
				body, err := req.GetBody()
				if err != nil {
					return nil, err
				}
				replay.Body = body
				return srv.Client().Do(replay)
			}
			_, err := c.soapCall(t.Context(), controlAVTransport, urnAVTransport, action)
			if action == "Browse" {
				if err != nil || received.Load() != 2 {
					t.Fatalf("read requests %d, error %v", received.Load(), err)
				}
			} else if received.Load() != 1 || !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "action may have been applied") {
				t.Fatalf("mutation requests %d, error %v", received.Load(), err)
			}
		})
	}
}
