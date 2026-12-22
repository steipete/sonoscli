package cli

import (
	"testing"

	"github.com/steipete/sonoscli/internal/sonos"
)

func TestQueue(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	h.office.queue = []sonos.DIDLItem{{Title: "One"}, {Title: "Two", URI: "x://two"}}
	if got := h.must(t, "queue", "list", "--start", "1", "--limit", "1", "--ip", h.den.ip, "--format", "tsv"); got != "2\tTwo\tx://two\n" {
		t.Fatal(got)
	}
	h.must(t, "queue", "play", "2", "--ip", h.den.ip)
	h.expect(t, "Den GetZoneGroupState", "Office Browse Q:0 1 1", "Den GetZoneGroupState", "Office GET /xml/device_description.xml", "Office SetAVTransportURI x-rincon-queue:RINCON_1#0", "Office Seek TRACK_NR 2", "Office Play")
	h.must(t, "queue", "remove", "1", "--name", "Den")
	if len(h.office.queue) != 1 || h.office.queue[0].Title != "Two" {
		t.Fatal(h.office.queue)
	}
	h.must(t, "queue", "clear", "--name", "Den")
	if len(h.office.queue) != 0 {
		t.Fatal(h.office.queue)
	}
	h.reject("Browse")
	h.fails(t, "upnp error 701", "queue", "list", "--ip", h.office.ip)
	h.fails(t, "pos must be an integer", "queue", "play", "two", "--name", "Den")
}
