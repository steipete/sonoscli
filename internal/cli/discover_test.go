package cli

import (
	"strings"
	"testing"
)

func TestDiscover(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	h.kitchen.hidden = true
	if got := h.must(t, "discover"); strings.Contains(got, "Kitchen") || !strings.Contains(got, "Office\t192.0.2.1\tRINCON_1") {
		t.Fatal(got)
	}
	if got := h.must(t, "discover", "--all", "--format", "json"); !strings.Contains(got, `"name": "Kitchen"`) || !strings.Contains(got, h.kitchen.ip) {
		t.Fatal(got)
	}
	h.rooms = nil
	h.fails(t, "no speakers found", "discover")
	if got := h.must(t, "discover", "--format", "json"); got != "[]\n" {
		t.Fatal(got)
	}
}

func TestRoomListingsKeepOneTSVRowPerRoom(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	h.office.name = "Office\tOne\nTwo\rThree"
	for cmd, n := range map[string]int{"discover": 3, "group status": 6} {
		got := h.must(t, append(strings.Fields(cmd), "--format", "tsv")...)
		if strings.Count(got, "\n") != 3 || !strings.Contains(got, "Office One Two Three") {
			t.Fatalf("%q", got)
		}
		for line := range strings.SplitSeq(strings.TrimSpace(got), "\n") {
			if strings.Count(line, "\t") != n-1 {
				t.Fatalf("%q", line)
			}
		}
	}
}
