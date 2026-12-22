package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/steipete/sonoscli/internal/sonos"
)

func TestGroupJoinRefreshesDestination(t *testing.T) {
	t.Parallel()
	for _, ip := range []bool{false, true} {
		t.Run(fmt.Sprintf("ip=%t", ip), func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				h := newHousehold(t)
				stale := h.topologyXML()
				h.den.coordinator = h.den.uuid
				h.override["GetZoneGroupState"] = func(r *http.Request, _ string) (*http.Response, error) {
					host := r.URL.Hostname()
					if host == h.den.ip || (!ip && host == h.kitchen.ip) {
						<-time.After(20 * time.Millisecond)
					}
					if host == h.den.ip {
						return nil, nil
					}
					return soap("GetZoneGroupState", "<ZoneGroupState>"+html.EscapeString(stale)+"</ZoneGroupState>"), nil
				}
				args := []string{"group", "join", "--to", "De", "--name", "Kitchen"}
				if ip {
					h.discoverTopology = noDiscovery(t)
					args = append(args, "--ip", h.kitchen.ip)
				}
				start := time.Now()
				h.must(t, args...)
				if time.Since(start) != 20*time.Millisecond || h.kitchen.coordinator != h.den.uuid {
					t.Fatalf("join after %s: %v", time.Since(start), h.requests)
				}
				if !ip {
					h.requests = h.requests[1:]
				}
				slices.Sort(h.requests)
				h.expect(t, "Den GetZoneGroupState", "Kitchen GetZoneGroupState", "Kitchen SetAVTransportURI x-rincon:RINCON_2")
			})
		})
	}
}

func TestGroupChanges(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	h.discoverTopology = noDiscovery(t)
	h.fails(t, "required flag", "group", "join", "--ip", h.den.ip)
	h.must(t, "group", "unjoin", "--ip", h.den.ip)
	if h.den.coordinator != h.den.uuid {
		t.Fatal(h.requests)
	}
	h.must(t, "group", "join", "--ip", h.den.ip, "--to", "Office")
	out := h.must(t, "group", "join", "--ip", h.den.ip, "--to", "Office", "--format", "json")
	if !strings.Contains(out, `"skipped": true`) {
		t.Fatal(out)
	}
	h.rooms = append(h.rooms, &room{name: "Kitchen", ip: "192.0.2.4", uuid: "bonded", coordinator: h.kitchen.uuid, hidden: true})
	h.requests = nil
	h.must(t, "group", "party", "--ip", h.office.ip, "--to", "De")
	h.expect(t, "Office GetZoneGroupState", "Kitchen SetAVTransportURI x-rincon:RINCON_1")
	if got := h.must(t, "group", "status", "--ip", h.office.ip); strings.Count(got, "Group:") != 1 {
		t.Fatal(got)
	}
}

func TestGroupBreakup(t *testing.T) {
	t.Parallel()
	for _, cmd := range []string{"solo", "dissolve"} {
		t.Run(cmd, func(t *testing.T) {
			t.Parallel()
			h := newHousehold(t)
			h.rooms = append(h.rooms, &room{name: "Den", ip: "192.0.2.4", uuid: "bonded", coordinator: h.office.uuid, hidden: true})
			discover := h.discoverTopology
			h.discoverTopology = func(ctx context.Context, opts sonos.TopologyOptions) (sonos.Topology, error) {
				if opts.Match != nil {
					t.Error("must collect household replies before breakup")
				}
				return discover(ctx, opts)
			}
			out := h.must(t, "group", cmd, "--name", "Den", "--format", "json")
			if !strings.Contains(out, `"results"`) || strings.Contains(out, `"target": {`) != (cmd == "solo") {
				t.Fatal(out)
			}
			first, last := "Den", "Office"
			if cmd == "solo" {
				first, last = last, first
			}
			const leave = " BecomeCoordinatorOfStandaloneGroup"
			h.expect(t, "Office GetZoneGroupState", first+leave, last+leave)
		})
	}
}

func TestGroupStatus(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	h.rooms = append(h.rooms, &room{name: "Sub", ip: "192.0.2.4", uuid: "sub", coordinator: "sub", hidden: true})
	h.den.hidden = true
	discover := h.discoverTopology
	h.discoverTopology = func(ctx context.Context, opts sonos.TopologyOptions) (sonos.Topology, error) {
		if opts.Match != nil {
			t.Fatal("group status should collect all replies")
		}
		top, err := discover(ctx, opts)
		top.Groups = append(top.Groups, sonos.Group{ID: "empty"})
		return top, err
	}
	if out := h.must(t, "group", "status"); strings.Contains(out, "Sub") || strings.Contains(out, "Den") || strings.Count(out, "Group:") != 2 {
		t.Fatal(out)
	}
	if out := h.must(t, "group", "status", "--all", "--format", "tsv"); !strings.Contains(out, "Sub") || !strings.Contains(out, "Den") {
		t.Fatal(out)
	}
	for _, all := range []bool{true, false} {
		args := []string{"group", "status", "--format", "json", "--name", "Den"}
		want := 2
		if all {
			args = append(args, "--all")
			want = 4
		}
		got := h.must(t, args...)
		var top sonos.Topology
		if err := json.Unmarshal([]byte(got), &top); err != nil || len(top.Groups) != want || strings.Contains(got, `"members": null`) || (!all && top.Groups[0].Coordinator.Name != "Kitchen") || (all && !strings.Contains(got, `"members": []`)) {
			t.Fatal(got)
		}
		slices.Reverse(h.rooms)
		if other := h.must(t, args...); other != got {
			t.Fatalf("order changed: %s vs %s", got, other)
		}
	}
	h.office.hidden = true
	h.kitchen.hidden = true
	if out := h.must(t, "group", "status", "--format", "json"); !strings.Contains(out, `"groups": []`) {
		t.Fatal(out)
	}
}
