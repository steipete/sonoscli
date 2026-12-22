package sonos

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"
)

func TestSubscribeRenewUnsubscribe(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	handle := func(expectedSID string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case "SUBSCRIBE":
				if r.Header.Get("SID") != "" {
					// renew
					w.Header().Set("TIMEOUT", "Second-120")
					w.WriteHeader(http.StatusOK)
					return
				}
				// initial subscribe
				if r.Header.Get("NT") != "upnp:event" {
					t.Errorf("NT: %q", r.Header.Get("NT"))
				}
				if r.Header.Get("CALLBACK") == "" {
					t.Errorf("missing CALLBACK")
				}
				w.Header().Set("SID", expectedSID)
				w.Header().Set("TIMEOUT", "Second-60")
				w.WriteHeader(http.StatusOK)
			case "UNSUBSCRIBE":
				if r.Header.Get("SID") != expectedSID {
					t.Errorf("SID: %q", r.Header.Get("SID"))
				}
				w.WriteHeader(http.StatusPreconditionFailed)
			default:
				t.Errorf("method: %s", r.Method)
			}
		}
	}

	mux.HandleFunc(eventAVTransport, handle("uuid:sub-1"))
	mux.HandleFunc(eventRenderingControl, handle("uuid:sub-rc"))

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())

	c := &Client{
		IP:   u.Hostname(),
		Port: port,
		HTTP: srv.Client(),
	}

	sub, err := c.SubscribeAVTransport(t.Context(), "http://127.0.0.1:12345/notify", 10*time.Second)
	if err != nil {
		t.Fatalf("SubscribeAVTransport: %v", err)
	}
	if sub.SID != "uuid:sub-1" || sub.Timeout != 60*time.Second {
		t.Fatalf("unexpected subscription: %+v", sub)
	}

	sub2, err := c.Renew(t.Context(), sub, 30*time.Second)
	if err != nil {
		t.Fatalf("Renew: %v", err)
	}
	if sub2.Timeout != 120*time.Second {
		t.Fatalf("renew timeout: %s", sub2.Timeout)
	}

	// 412 should be treated as success.
	if err := c.Unsubscribe(t.Context(), sub2); err != nil {
		t.Fatalf("Unsubscribe: %v", err)
	}

	subRC, err := c.SubscribeRenderingControl(t.Context(), "http://127.0.0.1:12345/notify", 0)
	if err != nil {
		t.Fatalf("SubscribeRenderingControl: %v", err)
	}
	if subRC.SID != "uuid:sub-rc" {
		t.Fatalf("unexpected rc subscription: %+v", subRC)
	}
	if err := c.Unsubscribe(t.Context(), subRC); err != nil {
		t.Fatalf("Unsubscribe(rc): %v", err)
	}
}

func TestSubscriptionWithoutGrantedTimeout(t *testing.T) {
	t.Parallel()
	const requested = 30 * time.Minute
	c := &Client{IP: "127.0.0.1", HTTP: &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Sid": []string{"uuid:sub"}},
			Body:       http.NoBody,
		}, nil
	})}}
	sub, err := c.SubscribeAVTransport(t.Context(), "http://127.0.0.1:12345/notify", requested)
	if err != nil || sub.Timeout != requested {
		t.Fatalf("SubscribeAVTransport = %+v, %v; want requested lease", sub, err)
	}
	sub, err = c.Renew(t.Context(), sub, requested)
	if err != nil || sub.Timeout != requested {
		t.Fatalf("Renew = %+v, %v; want requested lease", sub, err)
	}
}

func TestParseSecondTimeout(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   string
		ok   bool
		secs int
	}{
		{"Second-30", true, 30},
		{"second-86400", true, 86400},
		{"INFINITE", true, 0},
		{" Second-infinite ", true, 0},
		{"", false, 0},
		{"Second-x", false, 0},
		{"Second-0", false, 0},
		{"Second--1", false, 0},
		{"Second-9223372036854775807", false, 0},
	}
	for _, c := range cases {
		d, ok := parseSecondTimeout(c.in)
		if ok != c.ok {
			t.Fatalf("parseSecondTimeout(%q) ok=%v want %v", c.in, ok, c.ok)
		}
		if ok && c.secs > 0 && int(d.Seconds()) != c.secs {
			t.Fatalf("parseSecondTimeout(%q) secs=%d want %d", c.in, int(d.Seconds()), c.secs)
		}
	}
}

func TestSubscriptionFailureText(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		code   int
		status string
	}{
		{http.StatusOK, "200 OK"}, {http.StatusBadRequest, "400 Bad Request"},
	} {
		c := &Client{IP: "192.0.2.1", HTTP: &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
			resp := httpResponse(tc.code, "")
			resp.Status = tc.status
			return resp, nil
		})}}
		sub := Subscription{URL: c.baseURL() + eventAVTransport, SID: "uuid:sub"}
		_, err := c.SubscribeAVTransport(t.Context(), "http://127.0.0.1/notify", time.Minute)
		if tc.code == http.StatusOK {
			if err == nil || err.Error() != "subscribe response missing SID header" {
				t.Errorf("missing SID: %v", err)
			}
			continue
		}
		_, renewErr := c.Renew(t.Context(), sub, time.Minute)
		for op, got := range map[string]error{"subscribe": err, "renew": renewErr, "unsubscribe": c.Unsubscribe(t.Context(), sub)} {
			if got == nil || got.Error() != op+" failed: "+tc.status {
				t.Errorf("%s: %v", op, got)
			}
		}
	}
}
