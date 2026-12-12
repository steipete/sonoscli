package cli

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/steipete/sonoscli/internal/sonos"
)

func TestSMAPISpeakerResolvesRoomAndCoordinator(t *testing.T) {
	stubCLITopology(t, testRoomTopology())
	calls := 0
	discoverTopology = func(context.Context, sonos.TopologyOptions) (sonos.Topology, error) {
		calls++
		return testRoomTopology(), nil
	}

	target, err := resolveSMAPITarget(t.Context(), &rootFlags{Name: "De", Timeout: time.Second})
	if err != nil || target.speaker.IP != testDenIP || target.coordinatorIP != testCoordinatorIP || calls != 1 {
		t.Fatalf("named target = %+v, err = %v, calls = %d", target, err, calls)
	}
}

func TestSMAPISpeakerUsesFirstAuthoritativeResponderWithoutTarget(t *testing.T) {
	stubCLITopology(t, sonos.Topology{})
	discoverTopology = func(_ context.Context, opts sonos.TopologyOptions) (sonos.Topology, error) {
		top := sonos.Topology{ResponderIP: testDenIP}
		if opts.Match == nil || !opts.Match(top) {
			t.Error("untargeted SMAPI should accept any authoritative topology")
		}
		return top, nil
	}

	target, err := resolveSMAPITarget(t.Context(), &rootFlags{Timeout: time.Second})
	if err != nil || target.speaker.IP != testDenIP {
		t.Fatalf("untargeted speaker = %+v, err = %v", target, err)
	}
}

func TestSMAPISpeakerFallsBackToExplicitIP(t *testing.T) {
	stubDirectTopology(t, testKitchenIP)
	stubSonosHTTP(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Hostname() != testKitchenIP {
			t.Errorf("unexpected topology request: %s", r.URL)
		}
		return nil, errors.New("topology unavailable")
	})

	target, err := resolveSMAPITarget(t.Context(), &rootFlags{IP: " " + testKitchenIP + " ", Timeout: time.Second})
	if err != nil || target.speaker.IP != testKitchenIP || target.coordinatorIP != testKitchenIP {
		t.Fatalf("explicit target = %+v, err = %v", target, err)
	}
}
