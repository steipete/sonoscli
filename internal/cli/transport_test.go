package cli

import (
	"strings"
	"testing"
)

func TestExplicitIPWorksWithoutTopology(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	h.discoverTopology = noDiscovery(t)
	h.reject("GetZoneGroupState")
	h.must(t, "play", "--ip", h.den.ip)
	h.expect(t, "Den GetZoneGroupState", "Den Play")
}

func TestTransport(t *testing.T) {
	t.Parallel()
	for action, request := range map[string]string{"play": "Play", "pause": "Pause", "stop": "Stop", "next": "Next", "prev": "Previous"} {
		t.Run(action, func(t *testing.T) {
			t.Parallel()
			h := newHousehold(t)
			if action == "prev" {
				h.reject("Previous")
			}
			out := h.must(t, action, "--ip", h.den.ip, "--format", "json")
			if !strings.Contains(out, `"action": "`+action+`"`) || !strings.Contains(out, `"coordinatorIP": "`+h.office.ip+`"`) || !strings.Contains(out, `"ok": true`) {
				t.Fatal(out)
			}
			want := []string{"Den GetZoneGroupState", "Office " + request}
			if action == "prev" {
				want = append(want, "Office Seek REL_TIME 0:00:00")
			}
			h.expect(t, want...)
		})
	}
}
