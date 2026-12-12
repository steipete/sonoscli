package sonos

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type timeoutRoundTripper struct{}

func (timeoutRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, context.DeadlineExceeded
}

type errorRoundTripper struct {
	err error
}

func (e errorRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, e.err
}

func TestFetchDeviceDescription_CurlFallbackOnTimeout(t *testing.T) {
	orig := curlRoundTripFunc
	t.Cleanup(func() { curlRoundTripFunc = orig })

	called := false
	curlRoundTripFunc = func(_ context.Context, req *http.Request, _ time.Duration) (*http.Response, error) {
		called = true
		if req.Method != http.MethodGet {
			t.Fatalf("expected GET, got %s", req.Method)
		}
		xml := `<?xml version="1.0" encoding="utf-8"?>
<root>
  <device>
    <deviceType>urn:schemas-upnp-org:device:ZonePlayer:1</deviceType>
    <manufacturer>Sonos</manufacturer>
    <roomName>Office</roomName>
    <UDN>uuid:RINCON_123</UDN>
  </device>
</root>`
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     make(http.Header),
			Body:       io.NopCloser(stringsReader(xml)),
			Request:    req,
		}, nil
	}

	hc := &http.Client{Transport: timeoutRoundTripper{}, Timeout: 200 * time.Millisecond}
	name, udn, ip, err := fetchDeviceDescription(context.Background(), hc, "http://192.168.0.21:1400/xml/device_description.xml")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !called {
		t.Fatalf("expected curl fallback to be used")
	}
	if name != "Office" {
		t.Fatalf("name: got %q, want %q", name, "Office")
	}
	if udn != "RINCON_123" {
		t.Fatalf("udn: got %q, want %q", udn, "RINCON_123")
	}
	if ip != "192.168.0.21" {
		t.Fatalf("ip: got %q, want %q", ip, "192.168.0.21")
	}
}

func TestSoapCall_CurlFallbackOnTimeout(t *testing.T) {
	orig := curlRoundTripFunc
	t.Cleanup(func() { curlRoundTripFunc = orig })

	curlRoundTripFunc = func(_ context.Context, req *http.Request, _ time.Duration) (*http.Response, error) {
		if req.Method != http.MethodPost {
			t.Fatalf("expected POST, got %s", req.Method)
		}
		if got := req.Header.Get("SOAPACTION"); got == "" {
			t.Fatalf("expected SOAPACTION header")
		}
		if got := req.Header.Get("Content-Type"); got == "" {
			t.Fatalf("expected Content-Type header")
		}
		b, _ := io.ReadAll(req.Body)
		_ = req.Body.Close()
		if !bytes.Contains(b, []byte("<u:GetZoneGroupState")) {
			t.Fatalf("expected soap body to include action, got %q", string(b))
		}

		resp := `<?xml version="1.0" encoding="utf-8"?>
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/">
  <s:Body>
    <u:GetZoneGroupStateResponse xmlns:u="urn:schemas-upnp-org:service:ZoneGroupTopology:1">
      <ZoneGroupState>ZGS</ZoneGroupState>
    </u:GetZoneGroupStateResponse>
  </s:Body>
</s:Envelope>`
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     make(http.Header),
			Body:       io.NopCloser(stringsReader(resp)),
			Request:    req,
		}, nil
	}

	hc := &http.Client{Transport: timeoutRoundTripper{}, Timeout: 200 * time.Millisecond}
	out, err := soapCall(context.Background(), hc, "http://192.168.0.21:1400/ZoneGroupTopology/Control", urnZoneGroupTopology, "GetZoneGroupState", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := out["ZoneGroupState"]; got != "ZGS" {
		t.Fatalf("ZoneGroupState: got %q, want %q", got, "ZGS")
	}
}

func TestSoapCall_ReplayAfterResponseTimeout(t *testing.T) {
	for _, action := range []string{"AddURIToQueue", "GetZoneGroupState", "Browse", "ListAvailableServices"} {
		t.Run(action, func(t *testing.T) {
			var received atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if _, err := io.Copy(io.Discard, r.Body); err != nil {
					t.Error(err)
					return
				}
				if received.Add(1) == 1 {
					<-r.Context().Done()
					return
				}
				_, _ = io.WriteString(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><Response/></s:Body></s:Envelope>`)
			}))
			t.Cleanup(srv.Close)

			orig := curlRoundTripFunc
			t.Cleanup(func() { curlRoundTripFunc = orig })
			curlRoundTripFunc = func(ctx context.Context, req *http.Request, _ time.Duration) (*http.Response, error) {
				replay := req.Clone(ctx)
				body, err := req.GetBody()
				if err != nil {
					return nil, err
				}
				replay.Body = body
				return srv.Client().Do(replay)
			}

			transport := &http.Transport{ResponseHeaderTimeout: 200 * time.Millisecond}
			t.Cleanup(transport.CloseIdleConnections)
			client := &http.Client{Transport: transport}
			_, err := soapCall(t.Context(), client, srv.URL, urnAVTransport, action, nil)
			if action == "AddURIToQueue" {
				var timeout interface{ Timeout() bool }
				if !errors.As(err, &timeout) || !timeout.Timeout() || !strings.Contains(err.Error(), "may have been applied") {
					t.Errorf("expected uncertain action timeout, got %v", err)
				}
				if got := received.Load(); got != 1 {
					t.Errorf("received %d requests, want 1", got)
				}
				return
			}
			if err != nil {
				t.Errorf("read-only call failed: %v", err)
			}
			if got := received.Load(); got != 2 {
				t.Errorf("received %d requests, want 2", got)
			}
		})
	}
}

func TestSoapCall_MutationFallbackBeforeSend(t *testing.T) {
	for _, gotConn := range []bool{false, true} {
		name := "dial timeout"
		if gotConn {
			name = "write timeout"
		}
		t.Run(name, func(t *testing.T) {
			orig := curlRoundTripFunc
			t.Cleanup(func() { curlRoundTripFunc = orig })
			calls := 0
			curlRoundTripFunc = func(context.Context, *http.Request, time.Duration) (*http.Response, error) {
				calls++
				return httpResponse(http.StatusOK, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><Response/></s:Body></s:Envelope>`), nil
			}
			client := &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				if trace := httptrace.ContextClientTrace(req.Context()); gotConn && trace != nil {
					trace.GotConn(httptrace.GotConnInfo{})
					trace.WroteRequest(httptrace.WroteRequestInfo{Err: context.DeadlineExceeded})
				}
				return nil, context.DeadlineExceeded
			})}
			_, err := soapCall(t.Context(), client, "http://127.0.0.1/", urnAVTransport, "Next", nil)
			if err != nil || calls != 1 {
				t.Fatalf("got %d fallback calls and %v, want one successful fallback", calls, err)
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
	client := &http.Client{Transport: timeoutRoundTripper{}, Timeout: time.Second}
	_, err := soapCall(t.Context(), client, "http://127.0.0.1/", urnAVTransport, "Next", nil)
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

func TestDoRequest_NoFallbackForPublicIP(t *testing.T) {
	orig := curlRoundTripFunc
	t.Cleanup(func() { curlRoundTripFunc = orig })

	curlRoundTripFunc = func(context.Context, *http.Request, time.Duration) (*http.Response, error) {
		t.Fatalf("curl fallback should not be used for public IP")
		return nil, nil
	}

	hc := &http.Client{Transport: timeoutRoundTripper{}, Timeout: 10 * time.Millisecond}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://8.8.8.8/", nil)
	resp, err := doRequest(context.Background(), hc, req)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if err == nil {
		t.Fatalf("expected error")
	}
}

func TestDoRequest_NoFallbackForNonTimeoutError(t *testing.T) {
	orig := curlRoundTripFunc
	t.Cleanup(func() { curlRoundTripFunc = orig })

	curlRoundTripFunc = func(context.Context, *http.Request, time.Duration) (*http.Response, error) {
		t.Fatalf("curl fallback should not be used for non-timeout errors")
		return nil, nil
	}

	hc := &http.Client{Transport: errorRoundTripper{err: errors.New("connection refused")}, Timeout: 10 * time.Millisecond}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://192.168.0.21:1400/", nil)
	resp, err := doRequest(context.Background(), hc, req)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if err == nil {
		t.Fatalf("expected error")
	}
}

func TestParseCurlResponse_ParsesHeadersAndBody(t *testing.T) {
	req, _ := http.NewRequest(http.MethodGet, "http://192.168.0.21:1400/", nil)
	raw := []byte("HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\nX-Test: 1\r\n\r\nhello")
	resp, err := parseCurlResponse(raw, req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("StatusCode: got %d, want %d", resp.StatusCode, 200)
	}
	if got := resp.Header.Get("Content-Type"); got != "text/plain" {
		t.Fatalf("Content-Type: got %q, want %q", got, "text/plain")
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(b) != "hello" {
		t.Fatalf("body: got %q, want %q", string(b), "hello")
	}
}

func TestParseCurlResponse_SkipsInterim100(t *testing.T) {
	req, _ := http.NewRequest(http.MethodPost, "http://192.168.0.21:1400/", nil)
	raw := []byte("HTTP/1.1 100 Continue\r\n\r\nHTTP/1.1 200 OK\r\nContent-Type: text/plain\r\n\r\nok")
	resp, err := parseCurlResponse(raw, req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("StatusCode: got %d, want %d", resp.StatusCode, 200)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(b) != "ok" {
		t.Fatalf("body: got %q, want %q", string(b), "ok")
	}
}

func stringsReader(s string) io.Reader {
	return bytes.NewReader([]byte(s))
}
