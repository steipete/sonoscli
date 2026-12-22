package cli

import (
	"strings"
	"testing"
)

func TestSources(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ args, uri string }{
		{"play-uri --radio --title Music https://example.com/audio", "x-rincon-mp3radio://example.com/audio"},
		{"linein", "x-rincon-stream:RINCON_2"},
		{"linein --from Kit", "x-rincon-stream:RINCON_3"},
		{"tv", "x-sonos-htastream:RINCON_2:spdif"},
	} {
		t.Run(tc.args, func(t *testing.T) {
			t.Parallel()
			h := newHousehold(t)
			h.discoverTopology = noDiscovery(t)
			h.must(t, append([]string{"--ip", h.den.ip}, strings.Fields(tc.args)...)...)
			h.expect(t, "Den GetZoneGroupState", "Office SetAVTransportURI "+tc.uri, "Office Play")
			if strings.HasPrefix(tc.args, "play-uri") && !strings.Contains(h.office.meta, "Music") {
				t.Fatal(h.office.meta)
			}
		})
	}
}
