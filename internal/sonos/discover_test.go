package sonos

import (
	"context"
	"errors"
	"net"
	"net/http"
	"reflect"
	"testing"
	"time"
)

func TestDiscoverReturnsSortedTopologyDevices(t *testing.T) {
	const ip = "192.0.2.10"
	stubTopologyDiscovery(t, respondFrom(ip), func(_ context.Context, _ string, timeout time.Duration) (Topology, error) {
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
		devices, err := Discover(context.Background(), DiscoverOptions{IncludeInvisible: all})
		if err != nil {
			t.Fatal(err)
		}
		want := []Device{{IP: "192.0.2.12", Name: "192.0.2.12"}, {IP: ip, Name: "Office"}}
		if all {
			want = append(want, Device{IP: "192.0.2.11", Name: "Sub"})
		}
		if !reflect.DeepEqual(devices, want) {
			t.Fatalf("all=%t: got %v, want %v", all, devices, want)
		}
	}
}

func TestDiscoverFallsBackToDeviceDescriptions(t *testing.T) {
	const ip = "192.0.2.10"
	stubTopologyDiscovery(t, respondFrom(ip), func(context.Context, string, time.Duration) (Topology, error) {
		return Topology{}, errors.New("topology unavailable")
	})
	scanAnySpeakerIPFunc = func(context.Context) (string, error) { return "", errNoSubnetSpeaker }
	oldFetch := fetchDeviceDescriptionFunc
	t.Cleanup(func() { fetchDeviceDescriptionFunc = oldFetch })
	fetchDeviceDescriptionFunc = func(_ context.Context, _ *http.Client, location string) (string, string, string, error) {
		if location != "http://"+ip+":1400/xml/device_description.xml" {
			t.Fatalf("unexpected location %q", location)
		}
		return "Office", "RINCON_OFFICE1400", ip, nil
	}
	devices, err := Discover(context.Background(), DiscoverOptions{})
	if err != nil || len(devices) != 1 || devices[0].Name != "Office" {
		t.Fatalf("Discover = %v, %v", devices, err)
	}
	for _, name := range []string{"", "oFFice", "off"} {
		speaker, err := DiscoverSpeaker(t.Context(), DefaultTimeout, name)
		if err != nil || speaker != ip {
			t.Fatalf("DiscoverSpeaker(%q) = %s, %v", name, speaker, err)
		}
	}
}

func TestDiscoverEmptyWithoutTransportError(t *testing.T) {
	stubTopologyDiscovery(t, respondFrom(), nil)
	scanAnySpeakerIPFunc = func(context.Context) (string, error) { return "", errNoSubnetSpeaker }
	devices, err := Discover(context.Background(), DiscoverOptions{})
	if err != nil || devices == nil || len(devices) != 0 {
		t.Fatalf("Discover = %#v, %v", devices, err)
	}
}

func TestIsPortOpen(t *testing.T) {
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

func TestDiscoverScansWhenSSDPListsOnlyInvisibleRooms(t *testing.T) {
	orphan := Member{IP: "192.0.2.5", Name: "Sub"}
	den := Member{IP: "192.0.2.10", Name: "Den", IsVisible: true}
	stubTopologyDiscovery(t, respondFrom(orphan.IP), func(_ context.Context, ip string, _ time.Duration) (Topology, error) {
		if ip == orphan.IP {
			return testTopology(orphan), nil
		}
		return testTopology(den), nil
	})
	scans := 0
	scanAnySpeakerIPFunc = func(context.Context) (string, error) {
		scans++
		return den.IP, nil
	}

	devices, err := Discover(t.Context(), DiscoverOptions{})
	if err != nil || len(devices) != 1 || devices[0].IP != den.IP || scans != 1 {
		t.Fatalf("Discover = %v, %v, scans=%d", devices, err, scans)
	}
	devices, err = Discover(t.Context(), DiscoverOptions{IncludeInvisible: true})
	if err != nil || len(devices) != 1 || devices[0].IP != orphan.IP || scans != 1 {
		t.Fatalf("Discover --all = %v, %v, scans=%d", devices, err, scans)
	}
	speaker, err := DiscoverSpeaker(t.Context(), DefaultTimeout, "")
	if err != nil || speaker != den.IP || scans != 2 {
		t.Fatalf("DiscoverSpeaker = %s, %v, scans=%d", speaker, err, scans)
	}
}
