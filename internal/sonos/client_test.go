package sonos

import (
	"cmp"
	"net/http"
	"testing"
	"time"
)

func TestNewClient(t *testing.T) {
	t.Parallel()
	for _, timeout := range []time.Duration{0, 123 * time.Millisecond, 2 * time.Second} {
		c := NewClient("192.168.1.10", timeout)
		want := cmp.Or(timeout, DefaultTimeout)
		if c.IP != "192.168.1.10" || c.Port != 1400 || c.HTTP == nil || c.HTTP.Timeout != want {
			t.Fatalf("NewClient: %+v", c)
		}
		tr, ok := c.HTTP.Transport.(*http.Transport)
		if !ok || !tr.DisableKeepAlives || tr.TLSHandshakeTimeout != want {
			t.Fatalf("transport = %+v", tr)
		}
	}
}

func TestDefaultHTTPClientBypassesProxyForPrivateIPs(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://proxy.example:8080")
	t.Setenv("http_proxy", "http://proxy.example:8080")
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")

	c := defaultHTTPClient(2 * time.Second)
	tr := c.Transport.(*http.Transport)
	if tr.Proxy == nil {
		t.Fatalf("expected Proxy func")
	}

	reqPrivate, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://192.168.1.10:1400/status", nil)
	if err != nil {
		t.Fatalf("NewRequest(private): %v", err)
	}
	proxy, err := tr.Proxy(reqPrivate)
	if err != nil {
		t.Fatalf("Proxy(private): %v", err)
	}
	if proxy != nil {
		t.Fatalf("expected nil proxy for private IP, got %v", proxy)
	}

	reqPublic, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.org/", nil)
	if err != nil {
		t.Fatalf("NewRequest(public): %v", err)
	}
	proxy, err = tr.Proxy(reqPublic)
	if err != nil {
		t.Fatalf("Proxy(public): %v", err)
	}
	if proxy == nil {
		t.Fatalf("expected proxy for public host when HTTP_PROXY is set")
	}
}

func TestGETFailureText(t *testing.T) {
	t.Parallel()
	c := &Client{IP: "192.0.2.1", HTTP: &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet {
			t.Errorf("method %s", r.Method)
		}
		resp := httpResponse(http.StatusNotFound, "  missing  ")
		resp.Status = "404 Not Found"
		return resp, nil
	})}}
	_, deviceErr := c.GetDeviceDescription(t.Context())
	_, manifestErr := fetchPresentationMapURIFromManifest(t.Context(), c.HTTP, "https://manifest.invalid")
	_, mapErr := fetchAndParsePresentationMap(t.Context(), c.HTTP, "https://map.invalid")
	for _, tc := range []struct {
		err  error
		want string
	}{
		{deviceErr, "device description: http 404 Not Found"},
		{manifestErr, "manifest: http 404 Not Found"},
		{mapErr, "presentation map: http 404 Not Found"},
	} {
		if tc.err == nil || tc.err.Error() != tc.want {
			t.Errorf("got %v, want %s", tc.err, tc.want)
		}
	}
}
