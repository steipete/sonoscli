package sonos

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

func TestDiscoverReturnsSortedTopologyDevices(t *testing.T) {
	t.Parallel()
	const ip = "192.0.2.10"
	d := stubTopologyDiscovery(t, respondFrom(ip), func(_ context.Context, _ string, timeout time.Duration) (Topology, error) {
		if timeout != DefaultTimeout {
			return Topology{}, errors.New("wrong default timeout")
		}
		return testTopology(
			Member{IP: ip, Name: "Office", IsVisible: true},
			Member{IP: "192.0.2.11", Name: "Sub"},
			Member{IP: "192.0.2.12", IsVisible: true},
		), nil
	})

	for _, all := range []bool{false, true} {
		devices, err := d.devices(t.Context(), DiscoverOptions{IncludeInvisible: all})
		if err != nil {
			t.Fatal(err)
		}
		want := []Device{{IP: "192.0.2.12", Name: "192.0.2.12"}, {IP: ip, Name: "Office"}}
		if all {
			want = append(want, Device{IP: "192.0.2.11", Name: "Sub"})
		}
		if !slices.Equal(devices, want) {
			t.Fatalf("all=%t: got %v, want %v", all, devices, want)
		}
	}
}

func TestDiscoverFallsBackToDeviceDescriptions(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/xml/device_description.xml" {
			t.Errorf("unexpected location %q", r.URL)
		}
		_, _ = io.WriteString(w, `<root><device><manufacturer>Sonos</manufacturer><roomName>Office</roomName><UDN>uuid:RINCON_OFFICE1400</UDN></device></root>`)
	}))
	t.Cleanup(srv.Close)
	location := srv.URL + "/xml/device_description.xml"
	d := stubTopologyDiscovery(t, func(_ context.Context, report func(ssdpResult)) error {
		report(ssdpResult{Location: location})
		return nil
	}, func(context.Context, string, time.Duration) (Topology, error) {
		return Topology{}, errors.New("topology unavailable")
	})
	d.subnets = noSubnets
	devices, err := d.devices(t.Context(), DiscoverOptions{})
	if err != nil || !slices.Equal(devices, []Device{{IP: "127.0.0.1", Name: "Office", UDN: "RINCON_OFFICE1400", Location: location}}) {
		t.Fatalf("Discover = %v, %v", devices, err)
	}
}

func TestDiscoverEmptyWithoutTransportError(t *testing.T) {
	t.Parallel()
	d := stubTopologyDiscovery(t, respondFrom(), nil)
	d.subnets = noSubnets
	devices, err := d.devices(t.Context(), DiscoverOptions{})
	if err != nil || devices == nil || len(devices) != 0 {
		t.Fatalf("Discover = %#v, %v", devices, err)
	}
}

func TestIsPortOpen(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if !isPortOpen(t.Context(), "127.0.0.1", port, 200*time.Millisecond) {
		t.Error("expected port open")
	}
	_ = ln.Close()
	if isPortOpen(t.Context(), "127.0.0.1", port, 50*time.Millisecond) {
		t.Fatal("expected port closed after close")
	}
}

func TestDiscoverFiltersInvisibleOnlyTopology(t *testing.T) {
	t.Parallel()
	orphan := Member{IP: "192.0.2.5", Name: "Sub"}
	d := stubTopologyDiscovery(t, respondFrom(orphan.IP), func(context.Context, string, time.Duration) (Topology, error) {
		return testTopology(orphan), nil
	})
	d.subnets = noSubnets

	devices, err := d.devices(t.Context(), DiscoverOptions{})
	if err != nil || devices == nil || len(devices) != 0 {
		t.Fatalf("Discover = %#v, %v", devices, err)
	}
	devices, err = d.devices(t.Context(), DiscoverOptions{IncludeInvisible: true})
	if err != nil || len(devices) != 1 || devices[0].IP != orphan.IP {
		t.Fatalf("Discover --all = %v, %v", devices, err)
	}
}
