package sonos

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"reflect"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestSubnetScanHonorsMasksAndSkipsPointToPoint(t *testing.T) {
	oldIfaces, oldAddrs, oldPort := netInterfacesFunc, ifaceAddrsFunc, isPortOpenFunc
	t.Cleanup(func() {
		netInterfacesFunc, ifaceAddrsFunc, isPortOpenFunc = oldIfaces, oldAddrs, oldPort
	})

	netInterfacesFunc = func() ([]net.Interface, error) {
		return []net.Interface{
			{Index: 1, Flags: net.FlagUp | net.FlagPointToPoint},
			{Index: 2, Flags: net.FlagUp | net.FlagLoopback},
			{Index: 3, Flags: net.FlagUp},
		}, nil
	}
	addr := func(ip string, bits int) *net.IPNet {
		return &net.IPNet{IP: net.ParseIP(ip), Mask: net.CIDRMask(bits, 32)}
	}
	onlyLinkLocal := false
	ifaceAddrsFunc = func(iface net.Interface) ([]net.Addr, error) {
		switch iface.Index {
		case 1:
			return []net.Addr{addr("198.51.100.5", 24)}, nil
		case 2:
			return []net.Addr{addr("127.0.0.1", 24)}, nil
		default:
			linkLocal := addr("169.254.30.5", 16)
			if onlyLinkLocal {
				return []net.Addr{linkLocal}, nil
			}
			return []net.Addr{
				linkLocal,
				addr("192.0.2.5", 30),
				addr("192.0.2.30", 31),
				addr("192.0.2.100", 32),
				addr("203.0.113.10", 16),
			}, nil
		}
	}

	got, err := localIPv4Subnets()
	want := []netip.Prefix{netip.MustParsePrefix("192.0.2.4/30"), netip.MustParsePrefix("203.0.113.0/24")}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("localIPv4Subnets = %v, %v, want %v", got, err, want)
	}
	var mu sync.Mutex
	var probed []string
	isPortOpenFunc = func(_ context.Context, ip string, _ int, _ time.Duration) bool {
		mu.Lock()
		defer mu.Unlock()
		if want[0].Contains(netip.MustParseAddr(ip)) {
			probed = append(probed, ip)
		} else if !want[1].Contains(netip.MustParseAddr(ip)) {
			t.Errorf("probed outside candidate subnets: %s", ip)
		}
		return false
	}
	if _, err := scanAnySpeakerIP(t.Context()); !errors.Is(err, errNoSubnetSpeaker) {
		t.Fatalf("scan error = %v", err)
	}
	slices.Sort(probed)
	if !slices.Equal(probed, []string{"192.0.2.5", "192.0.2.6"}) {
		t.Fatalf("narrow subnet probes = %v", probed)
	}
	onlyLinkLocal = true
	got, err = localIPv4Subnets()
	if err != nil || !slices.Equal(got, []netip.Prefix{netip.MustParsePrefix("169.254.30.0/24")}) {
		t.Fatalf("link-local fallback = %v, %v", got, err)
	}
}

func TestSubnetScanCancelsRemainingProbesWhenSpeakerFound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		oldLocal, oldPort, oldFetch := localIPv4SubnetsFunc, isPortOpenFunc, fetchDeviceDescriptionFunc
		t.Cleanup(func() {
			localIPv4SubnetsFunc, isPortOpenFunc, fetchDeviceDescriptionFunc = oldLocal, oldPort, oldFetch
		})
		const speaker = "192.0.2.2"
		probeStarted, probeCanceled := make(chan struct{}), make(chan struct{})
		localIPv4SubnetsFunc = func() ([]netip.Prefix, error) {
			return []netip.Prefix{netip.MustParsePrefix("192.0.2.0/30")}, nil
		}
		isPortOpenFunc = func(ctx context.Context, ip string, _ int, _ time.Duration) bool {
			if ip == speaker {
				<-probeStarted
				return true
			}
			close(probeStarted)
			<-ctx.Done()
			close(probeCanceled)
			return false
		}
		fetchDeviceDescriptionFunc = func(context.Context, *http.Client, string) (string, string, string, error) {
			return "Den", "RINCON_DEN", speaker, nil
		}
		got, err := scanAnySpeakerIP(t.Context())
		if err != nil || got != speaker {
			t.Fatalf("scan = %q, %v", got, err)
		}
		<-probeCanceled
	})
}
