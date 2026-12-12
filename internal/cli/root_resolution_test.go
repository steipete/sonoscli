package cli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/steipete/sonoscli/internal/appconfig"
	"github.com/steipete/sonoscli/internal/sonos"
)

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func httpResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Status:     "200 OK",
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestExecute_Version(t *testing.T) {
	oldArgs := os.Args
	oldStdout := os.Stdout
	oldLoad := loadAppConfig
	t.Cleanup(func() {
		os.Args = oldArgs
		os.Stdout = oldStdout
		loadAppConfig = oldLoad
	})

	loadAppConfig = func() (appconfig.Config, error) {
		return appconfig.Config{DefaultRoom: "Office", Format: "plain"}, nil
	}

	r, w, _ := os.Pipe()
	os.Stdout = w
	os.Args = []string{"sonos", "--version"}

	err := Execute()
	_ = w.Close()
	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	_ = r.Close()

	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(buf.String(), "sonos ") {
		t.Fatalf("unexpected output: %q", buf.String())
	}
}

const (
	testDenIP         = "192.0.2.10"
	testCoordinatorIP = "192.0.2.11"
	testKitchenIP     = "192.0.2.12"
)

func testRoomTopology() sonos.Topology {
	den := sonos.Member{Name: "Den", IP: testDenIP, UUID: "RINCON_DEN1400", IsVisible: true}
	coordinator := sonos.Member{Name: "Living Room", IP: testCoordinatorIP, UUID: "RINCON_COORD1400", IsVisible: true, IsCoordinator: true}
	kitchen := sonos.Member{Name: "Kitchen", IP: testKitchenIP, UUID: "RINCON_KITCHEN1400", IsVisible: true}
	return sonos.Topology{ResponderIP: testDenIP, Groups: []sonos.Group{
		{ID: "G1", Coordinator: coordinator, Members: []sonos.Member{coordinator, den}},
		{ID: "G2", Coordinator: kitchen, Members: []sonos.Member{kitchen}},
	}}
}

func testTopologyResponse() *http.Response {
	zgs := `<ZoneGroupState><ZoneGroups><ZoneGroup Coordinator="RINCON_COORD1400" ID="G1">` +
		`<ZoneGroupMember ZoneName="Living Room" UUID="RINCON_COORD1400" Location="http://` + testCoordinatorIP + `:1400/xml/device_description.xml" />` +
		`<ZoneGroupMember ZoneName="Den" UUID="RINCON_DEN1400" Location="http://` + testDenIP + `:1400/xml/device_description.xml" />` +
		`</ZoneGroup><ZoneGroup Coordinator="RINCON_KITCHEN1400" ID="G2">` +
		`<ZoneGroupMember ZoneName="Kitchen" UUID="RINCON_KITCHEN1400" Location="http://` + testKitchenIP + `:1400/xml/device_description.xml" />` +
		`</ZoneGroup></ZoneGroups></ZoneGroupState>`
	return httpResponse(200, soapActionResponse("urn:schemas-upnp-org:service:ZoneGroupTopology:1",
		"GetZoneGroupState", "<ZoneGroupState><![CDATA["+zgs+"]]></ZoneGroupState>"))
}

func stubCLITopology(t *testing.T, top sonos.Topology) {
	t.Helper()
	old := discoverTopology
	t.Cleanup(func() { discoverTopology = old })
	discoverTopology = func(context.Context, sonos.TopologyOptions) (sonos.Topology, error) { return top, nil }
}

func stubSonosHTTP(t *testing.T, rt roundTripperFunc) {
	t.Helper()
	old := newSonosClient
	t.Cleanup(func() { newSonosClient = old })
	newSonosClient = func(ip string, timeout time.Duration) *sonos.Client {
		return &sonos.Client{IP: ip, Port: 1400, HTTP: &http.Client{Timeout: timeout, Transport: rt}}
	}
}

func stubDirectTopology(t *testing.T, ip string) {
	t.Helper()
	stubCLITopology(t, sonos.Topology{})
	discoverTopology = func(context.Context, sonos.TopologyOptions) (sonos.Topology, error) {
		t.Error("explicit IP must bypass discovery")
		return sonos.Topology{}, sonos.ErrNoSpeakers
	}
	stubSonosHTTP(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Hostname() != ip || !strings.Contains(r.Header.Get("SOAPACTION"), "#GetZoneGroupState") {
			t.Errorf("unexpected topology request: %s %s", r.URL, r.Header.Get("SOAPACTION"))
			return httpResponse(500, ""), nil
		}
		return testTopologyResponse(), nil
	})
}

func TestResolveTargetCoordinatorByIP(t *testing.T) {
	stubDirectTopology(t, testDenIP)
	c, err := coordinatorClient(t.Context(), &rootFlags{IP: testDenIP, Timeout: time.Second})
	if err != nil || c.IP != testCoordinatorIP {
		t.Fatalf("coordinatorClient = %+v, %v", c, err)
	}
}

func TestResolveTargetCoordinatorByNameUsesOneTopology(t *testing.T) {
	top := testRoomTopology()
	stubCLITopology(t, top)
	calls := 0
	discoverTopology = func(_ context.Context, opts sonos.TopologyOptions) (sonos.Topology, error) {
		calls++
		if opts.Match == nil || opts.Match(top) != (calls == 1) {
			t.Errorf("unexpected fast-path match for call %d", calls)
		}
		return top, nil
	}
	stubSonosHTTP(t, func(r *http.Request) (*http.Response, error) {
		t.Errorf("unexpected second topology request to %s", r.URL)
		return httpResponse(500, ""), nil
	})
	orig := sonosDiscover
	t.Cleanup(func() { sonosDiscover = orig })
	sonosDiscover = func(context.Context, sonos.DiscoverOptions) ([]sonos.Device, error) {
		t.Error("named command fell back to device discovery")
		return nil, sonos.ErrNoSpeakers
	}

	for _, name := range []string{"dEn", "De"} {
		c, err := coordinatorClient(t.Context(), &rootFlags{Name: name, Timeout: time.Second})
		if err != nil || c.IP != testCoordinatorIP {
			t.Fatalf("coordinatorClient(%q) = %+v, %v", name, c, err)
		}
	}
	if calls != 2 {
		t.Fatalf("topology calls = %d, want one per command", calls)
	}
}
