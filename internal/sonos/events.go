package sonos

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type Subscription struct {
	SID     string
	Timeout time.Duration
	URL     string
}

func parseSecondTimeout(h string) (time.Duration, bool) {
	h = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(h)), "second-")
	if h == "infinite" {
		return 0, true
	}
	secs, err := strconv.ParseInt(h, 10, 64)
	if err != nil || secs <= 0 || secs > math.MaxInt64/int64(time.Second) {
		return 0, false
	}
	return time.Duration(secs) * time.Second, true
}

func (c *Client) Subscribe(ctx context.Context, eventPath, callbackURL string, requestedTimeout time.Duration) (Subscription, error) {
	return c.subscription(ctx, "subscribe", Subscription{URL: c.baseURL() + eventPath}, callbackURL, requestedTimeout)
}

func (c *Client) Renew(ctx context.Context, sub Subscription, requestedTimeout time.Duration) (Subscription, error) {
	return c.subscription(ctx, "renew", sub, "", requestedTimeout)
}

func (c *Client) Unsubscribe(ctx context.Context, sub Subscription) error {
	_, err := c.subscription(ctx, "unsubscribe", sub, "", 0)
	return err
}

func (c *Client) subscription(ctx context.Context, op string, sub Subscription, callback string, requested time.Duration) (Subscription, error) {
	method := "SUBSCRIBE"
	if op == "unsubscribe" {
		method = "UNSUBSCRIBE"
	}
	req, err := http.NewRequestWithContext(ctx, method, sub.URL, nil)
	if err != nil {
		return Subscription{}, err
	}
	if op == "subscribe" {
		req.Header.Set("CALLBACK", "<"+callback+">")
		req.Header.Set("NT", "upnp:event")
	} else {
		req.Header.Set("SID", sub.SID)
	}
	if requested > 0 {
		req.Header.Set("TIMEOUT", fmt.Sprintf("Second-%d", int(requested.Seconds())))
	}
	resp, err := c.HTTP.Do(req) //nolint:gosec // Sonos event URL targets the selected local speaker.
	if err != nil {
		return Subscription{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if op == "unsubscribe" && resp.StatusCode == http.StatusPreconditionFailed {
		// Precondition Failed: speaker rebooted or already unsubscribed. Treat as success.
		return Subscription{}, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Subscription{}, fmt.Errorf("%s failed: %s", op, resp.Status)
	}
	if op == "subscribe" {
		sub.SID = strings.TrimSpace(resp.Header.Get("SID"))
		if sub.SID == "" {
			return Subscription{}, errors.New("subscribe response missing SID header")
		}
	}
	sub.Timeout = requested
	if timeout, ok := parseSecondTimeout(resp.Header.Get("TIMEOUT")); ok {
		sub.Timeout = timeout
	}
	return sub, nil
}

func (c *Client) SubscribeAVTransport(ctx context.Context, callbackURL string, requestedTimeout time.Duration) (Subscription, error) {
	return c.Subscribe(ctx, eventAVTransport, callbackURL, requestedTimeout)
}

func (c *Client) SubscribeRenderingControl(ctx context.Context, callbackURL string, requestedTimeout time.Duration) (Subscription, error) {
	return c.Subscribe(ctx, eventRenderingControl, callbackURL, requestedTimeout)
}
