package sonos

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
)

func TestSubnetScanHonorsMasksAndSkipsPointToPoint(t *testing.T) {
	t.Parallel()
	ifaces := []net.Interface{
		{Index: 1, Flags: net.FlagUp | net.FlagPointToPoint},
		{Index: 2, Flags: net.FlagUp | net.FlagLoopback},
		{Index: 3, Flags: net.FlagUp},
	}
	addr := func(ip string, bits int) *net.IPNet {
		return &net.IPNet{IP: net.ParseIP(ip), Mask: net.CIDRMask(bits, 32)}
	}
	onlyLinkLocal := false
	addrsFor := func(iface *net.Interface) ([]net.Addr, error) {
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

	got := eligibleSubnets(ifaces, addrsFor)
	want := []netip.Prefix{netip.MustParsePrefix("192.0.2.4/30"), netip.MustParsePrefix("203.0.113.0/24")}
	if !slices.Equal(got, want) {
		t.Fatalf("localIPv4Subnets = %v, want %v", got, want)
	}
	var mu sync.Mutex
	var probed []string
	d := discoverer{subnets: func() ([]netip.Prefix, error) { return got, nil }}
	d.probe = func(_ context.Context, _ *Client, ip string) bool {
		mu.Lock()
		defer mu.Unlock()
		if want[0].Contains(netip.MustParseAddr(ip)) {
			probed = append(probed, ip)
		} else if !want[1].Contains(netip.MustParseAddr(ip)) {
			t.Errorf("probed outside candidate subnets: %s", ip)
		}
		return false
	}
	if _, err := d.scanAnySpeakerIP(t.Context()); !errors.Is(err, errNoSubnetSpeaker) {
		t.Fatalf("scan error = %v", err)
	}
	slices.Sort(probed)
	if !slices.Equal(probed, []string{"192.0.2.5", "192.0.2.6"}) {
		t.Fatalf("narrow subnet probes = %v", probed)
	}
	onlyLinkLocal = true
	got = eligibleSubnets(ifaces, addrsFor)
	if !slices.Equal(got, []netip.Prefix{netip.MustParsePrefix("169.254.30.0/24")}) {
		t.Fatalf("link-local fallback = %v", got)
	}
}

func TestSubnetScanCancelsRemainingProbesWhenSpeakerFound(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		const speaker = "192.0.2.2"
		probeStarted, probeCanceled := make(chan struct{}), make(chan struct{})
		var d discoverer
		d.scanFor(speaker)
		d.probe = func(ctx context.Context, _ *Client, ip string) bool {
			if ip == speaker {
				<-probeStarted
				return true
			}
			close(probeStarted)
			<-ctx.Done()
			close(probeCanceled)
			return false
		}
		got, err := d.scanAnySpeakerIP(t.Context())
		if err != nil || got != speaker {
			t.Fatalf("scan = %q, %v", got, err)
		}
		<-probeCanceled
	})
}
