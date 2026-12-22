package cli

import (
	"strings"
	"testing"
)

func TestPlaySpotify(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	musicServices(h)
	out := h.must(t, "play", "spotify", "--name", "De", "--enqueue", "--title", "Override", "both", "--format", "json")
	if !strings.Contains(out, `"coordinatorIP": "192.0.2.1"`) || !strings.Contains(out, `"speakerIP": "192.0.2.2"`) || !strings.Contains(out, `"enqueuedPos": 1`) || !strings.Contains(out, `"index": 0`) || !strings.Contains(h.office.queue[0].URI, "track%3aabc") || !strings.Contains(h.office.queue[0].ResMD, "Override") || h.office.state == "PLAYING" {
		t.Fatalf("%s %v", out, h.requests)
	}
	h.expect(t, "Office GetZoneGroupState", "Den GetZoneGroupState", "Den ListAvailableServices", "Den GetHouseholdID", "Den GetString", "music.test GET /pmap", "music.test search", "Office AddURIToQueue")
	h.must(t, "play", "spotify", "both", "--name", "Den", "--index", "1")
	if !strings.Contains(h.office.queue[1].URI, "album%3azzz") || h.office.track != "2" || h.office.state != "PLAYING" {
		t.Fatal(h.requests)
	}
	for query, want := range map[string]string{"empty": "no results", "qq": "not a playable Spotify ref", "song --index 1": "--index 1 out of range (results=1)", "song --index -1": "--index must be >= 0"} {
		h.fails(t, want, append([]string{"play", "spotify", "--name", "Den"}, strings.Fields(query)...)...)
	}
	h.reject("ListAvailableServices")
	h.fails(t, "upnp error 701", "play", "spotify", "query", "--name", "Den")
}
