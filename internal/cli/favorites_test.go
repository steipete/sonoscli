package cli

import (
	"strings"
	"testing"

	"github.com/steipete/sonoscli/internal/sonos"
)

func TestFavoritesOpen(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	h.office.favorites = []sonos.DIDLItem{{Title: "One", URI: "x://one"}, {Title: "Two", URI: "x://two"}}
	h.must(t, "favorites", "open", "--index", "2", "--ip", h.den.ip)
	h.expect(t, "Den GetZoneGroupState", "Office Browse FV:2 1 1", "Office SetAVTransportURI x://two", "Office Play")
	if got := h.must(t, "favorites", "open", "oNe", "--name", "Office", "--format", "json"); h.office.uri != "x://one" || !strings.Contains(got, `"title": "One"`) {
		t.Fatal(got)
	}
	h.fails(t, "favorite not found", "favorites", "open", "Three", "--name", "Office")
	h.fails(t, "favorite index out of range: 3", "favorites", "open", "--index", "3", "--name", "Office")
}
