package cli

import (
	"context"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/steipete/sonoscli/internal/sonos"
)

func noDiscovery(t *testing.T) func(context.Context, sonos.TopologyOptions) (sonos.Topology, error) {
	return func(context.Context, sonos.TopologyOptions) (sonos.Topology, error) {
		t.Error("explicit IP triggered discovery")
		return sonos.Topology{}, sonos.ErrNoSpeakers
	}
}

func TestResolveTargetCoordinatorByNameUsesOneTopology(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	h.discoverTopology = func(ctx context.Context, opts sonos.TopologyOptions) (sonos.Topology, error) {
		top, err := h.newClient(h.den.ip, opts.Timeout).GetTopology(ctx)
		if opts.Match == nil || opts.Match(top) != (h.flags.Name == "dEn") {
			t.Error("expected early return only for exact room name")
		}
		return top, err
	}
	for _, name := range []string{"dEn", "De"} {
		h.requests = nil
		h.must(t, "play", "--name", name)
		h.expect(t, "Den GetZoneGroupState", "Office Play")
	}
}

func TestPlayByNameRefreshesGroup(t *testing.T) {
	t.Parallel()
	for _, delay := range []time.Duration{0, 2 * time.Second} {
		t.Run(delay.String(), func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				h := newHousehold(t)
				stale, err := h.newClient(h.office.ip, time.Second).GetTopology(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				h.discoverTopology = func(context.Context, sonos.TopologyOptions) (sonos.Topology, error) { return stale, nil }
				h.den.coordinator = h.kitchen.uuid
				want := "Kitchen"
				if delay > 0 {
					want = "Office"
					h.override["GetZoneGroupState"] = func(r *http.Request, _ string) (*http.Response, error) {
						<-r.Context().Done()
						return nil, r.Context().Err()
					}
				}
				start := time.Now()
				h.must(t, "play", "--name", "Den")
				h.expect(t, "Office GetZoneGroupState", "Den GetZoneGroupState", want+" Play")
				if time.Since(start) != delay {
					t.Fatal(time.Since(start))
				}
			})
		})
	}
}

func TestFollowUpKeepsTheFirstSpeakersOwnWord(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	h.kitchen.coordinator = h.office.uuid
	h.den.coordinator = h.den.uuid
	// Kitchen answered first and says that it follows Office. Den still names Kitchen.
	top, err := h.newClient(h.kitchen.ip, time.Second).GetTopology(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	h.discoverTopology = func(context.Context, sonos.TopologyOptions) (sonos.Topology, error) { return top, nil }
	h.kitchen.coordinator = h.kitchen.uuid
	h.den.coordinator = h.kitchen.uuid
	h.must(t, "play", "--name", "Den")
	h.expect(t, "Kitchen GetZoneGroupState", "Den GetZoneGroupState", "Office Play")
}
