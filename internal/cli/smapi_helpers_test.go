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
	stubSonosHTTP(t, func(r *http.Request) (*http.Response, error) {
		t.Errorf("unexpected request: %s", r.URL)
		return nil, errors.New("unexpected request")
	})

	c, coordinator, err := smapiSpeaker(t.Context(), &rootFlags{Name: "De", Timeout: time.Second}, true)
	if err != nil || c.IP != testDenIP || coordinator != testCoordinatorIP || calls != 1 {
		t.Fatalf("named speaker = %v, coordinator = %s, err = %v, calls = %d", c, coordinator, err, calls)
	}
	old := discoverSpeaker
	t.Cleanup(func() { discoverSpeaker = old })
	var readNames []string
	discoverSpeaker = func(_ context.Context, _ time.Duration, name string) (string, error) {
		readNames = append(readNames, name)
		return testDenIP, nil
	}
	c, _, err = smapiSpeaker(t.Context(), &rootFlags{Timeout: time.Second}, false)
	if err != nil || c.IP != testDenIP || calls != 1 {
		t.Fatalf("unnamed speaker = %v, err = %v, calls = %d", c, err, calls)
	}
	c, _, err = smapiSpeaker(t.Context(), &rootFlags{Name: "Den", Timeout: time.Second}, false)
	if err != nil || c.IP != testDenIP || calls != 1 || len(readNames) != 2 || readNames[0] != "" || readNames[1] != "Den" {
		t.Fatalf("named service read = %v, err = %v, topology calls = %d, names = %v", c, err, calls, readNames)
	}
	c, _, err = smapiSpeaker(t.Context(), &rootFlags{IP: " " + testKitchenIP + " ", Timeout: time.Second}, false)
	if err != nil || c.IP != testKitchenIP || calls != 1 {
		t.Fatalf("explicit speaker = %v, err = %v, calls = %d", c, err, calls)
	}
}
