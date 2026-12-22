package cli

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestSpotifyQueue(t *testing.T) {
	t.Parallel()
	for _, cmd := range []string{"open", "enqueue"} {
		h := newHousehold(t)
		out := h.must(t, cmd, "spotify:track:abc", "--title", "Song", "--ip", h.den.ip, "--format", "json")
		if !strings.Contains(out, `"pos": 1`) || !strings.Contains(out, `"action": "`+cmd+`"`) || len(h.office.queue) != 1 || !strings.Contains(h.office.queue[0].ResMD, "Song") || (h.office.state == "PLAYING") != (cmd == "open") {
			t.Fatalf("%s %v", out, h.requests)
		}
	}
}

func TestEnqueueTimeoutDoesNotRetry(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	h.override["AddURIToQueue"] = func(*http.Request, string) (*http.Response, error) { return nil, context.DeadlineExceeded }
	h.fails(t, "deadline exceeded", "open", "spotify:track:abc", "--ip", h.den.ip)
	h.expect(t, "Den GetZoneGroupState", "Office AddURIToQueue")
}
