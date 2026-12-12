package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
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
	return topologyResponse(testRoomTopology())
}

func topologyResponse(top sonos.Topology) *http.Response {
	var zgs strings.Builder
	zgs.WriteString("<ZoneGroupState><ZoneGroups>")
	for _, g := range top.Groups {
		_, _ = fmt.Fprintf(&zgs, `<ZoneGroup Coordinator=%q ID=%q>`, g.Coordinator.UUID, g.ID)
		for _, m := range g.Members {
			_, _ = fmt.Fprintf(&zgs, `<ZoneGroupMember ZoneName=%q UUID=%q Location="http://%s:1400/xml/device_description.xml" />`,
				m.Name, m.UUID, m.IP)
		}
		zgs.WriteString("</ZoneGroup>")
	}
	zgs.WriteString("</ZoneGroups></ZoneGroupState>")
	return httpResponse(200, soapActionResponse("urn:schemas-upnp-org:service:ZoneGroupTopology:1",
		"GetZoneGroupState", "<ZoneGroupState><![CDATA["+zgs.String()+"]]></ZoneGroupState>"))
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

func TestPlayByNameRefreshesGroup(t *testing.T) {
	for _, tt := range []struct {
		name, coordinator string
		elapsed           time.Duration
	}{
		{"own reply", testKitchenIP, 0},
		{"no reply", testCoordinatorIP, 2 * time.Second},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				stale := testRoomTopology()
				stale.ResponderIP = testCoordinatorIP
				stubCLITopology(t, stale)
				fresh := testRoomTopology()
				den := fresh.Groups[0].Members[1]
				fresh.Groups[0].Members = fresh.Groups[0].Members[:1]
				fresh.Groups[1].Members = append(fresh.Groups[1].Members, den)

				var calls []string
				stubSonosHTTP(t, func(r *http.Request) (*http.Response, error) {
					ip := r.URL.Hostname()
					_, action, _ := strings.Cut(strings.Trim(r.Header.Get("SOAPACTION"), `"`), "#")
					calls = append(calls, action+" "+ip)
					if action == "GetZoneGroupState" {
						if tt.elapsed > 0 {
							<-r.Context().Done()
							return nil, r.Context().Err()
						}
						return topologyResponse(fresh), nil
					}
					return httpResponse(200, soapActionResponse("urn:schemas-upnp-org:service:AVTransport:1", "Play", "")), nil
				})

				orig := loadAppConfig
				t.Cleanup(func() { loadAppConfig = orig })
				loadAppConfig = func() (appconfig.Config, error) { return appconfig.Config{}, nil }
				cmd, _, err := newRootCmd()
				if err != nil {
					t.Fatal(err)
				}
				cmd.SetArgs([]string{"play", "--name", "Den"})
				cmd.SetOut(newDiscardWriter())
				start := time.Now()
				if err := cmd.ExecuteContext(t.Context()); err != nil {
					t.Fatal(err)
				}
				want := []string{"GetZoneGroupState " + testDenIP, "Play " + tt.coordinator}
				if !slices.Equal(calls, want) || time.Since(start) != tt.elapsed {
					t.Fatalf("calls = %v after %s, want %v after %s", calls, time.Since(start), want, tt.elapsed)
				}
			})
		})
	}
}

func TestFollowUpKeepsTheFirstSpeakersOwnWord(t *testing.T) {
	room := func(name, ip string) sonos.Member {
		return sonos.Member{Name: name, IP: ip, UUID: "RINCON_" + name, Location: "http://" + ip + ":1400/xml/device_description.xml", IsVisible: true}
	}
	den, kitchen, office := room("Den", "192.0.2.1"), room("Kitchen", "192.0.2.2"), room("Office", "192.0.2.3")
	// Kitchen answered first and says that it follows Office. Den still names Kitchen.
	stubCLITopology(t, sonos.Topology{ResponderIP: kitchen.IP, Groups: []sonos.Group{
		{ID: "office", Coordinator: office, Members: []sonos.Member{office, kitchen}},
		{ID: "den", Coordinator: den, Members: []sonos.Member{den}},
	}})
	stubSonosHTTP(t, func(*http.Request) (*http.Response, error) {
		return topologyResponse(sonos.Topology{Groups: []sonos.Group{
			{ID: "kitchen", Coordinator: kitchen, Members: []sonos.Member{kitchen, den}},
			{ID: "office", Coordinator: office, Members: []sonos.Member{office}},
		}}), nil
	})
	speaker, coordinator, err := resolveRoomIPs(t.Context(), &rootFlags{Name: "Den", Timeout: time.Second})
	if err != nil || speaker != den.IP || coordinator != office.IP {
		t.Fatalf("Den resolves to %s under %s, %v; want %s under %s", speaker, coordinator, err, den.IP, office.IP)
	}
}
