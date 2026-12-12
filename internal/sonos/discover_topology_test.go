package sonos

import (
	"context"
	"errors"
	"net"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

func stubTopologyDiscovery(t *testing.T, search func(context.Context, func(ssdpResult)) error, query func(context.Context, string, time.Duration) (Topology, error)) {
	t.Helper()
	oldSearch, oldScan, oldQuery := ssdpDiscoverFunc, scanAnySpeakerIPFunc, queryTopology
	t.Cleanup(func() {
		ssdpDiscoverFunc, scanAnySpeakerIPFunc, queryTopology = oldSearch, oldScan, oldQuery
	})
	ssdpDiscoverFunc = search
	queryTopology = query
	scanAnySpeakerIPFunc = func(context.Context) (string, error) {
		t.Error("unexpected subnet scan")
		return "", errNoSubnetSpeaker
	}
}

func respondFrom(ips ...string) func(context.Context, func(ssdpResult)) error {
	return func(_ context.Context, report func(ssdpResult)) error {
		for _, ip := range ips {
			report(ssdpResult{Location: "http://" + ip + ":1400/xml/device_description.xml"})
		}
		return nil
	}
}

func testTopology(members ...Member) Topology {
	return Topology{Groups: []Group{{Members: members}}}
}

func TestDiscoverTopologyReturnsEarlyOnlyFromAuthoritativeResponder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const orphanIP = "192.0.2.5"
		const denIP = "192.0.2.10"
		orphan := Member{IP: orphanIP, Name: "Sub"}
		den := Member{IP: denIP, Name: "Den", IsVisible: true}
		ghost := Member{IP: "192.0.2.13", Name: "Ghost", IsVisible: true}
		firstAnswer := make(chan struct{})
		stubTopologyDiscovery(t, func(ctx context.Context, report func(ssdpResult)) error {
			_ = respondFrom(orphanIP)(ctx, report)
			<-firstAnswer
			time.Sleep(10 * time.Millisecond)
			_ = respondFrom(denIP)(ctx, report)
			<-ctx.Done()
			return nil
		}, func(_ context.Context, ip string, _ time.Duration) (Topology, error) {
			if ip == orphanIP {
				close(firstAnswer)
				return testTopology(orphan, den, ghost), nil
			}
			return testTopology(den, orphan), nil
		})

		start := time.Now()
		top, err := DiscoverTopology(t.Context(), TopologyOptions{
			Match: func(top Topology) bool { return top.HasRoomName("den") },
		})
		if err != nil || top.ResponderIP != denIP || time.Since(start) != 10*time.Millisecond {
			t.Fatalf("DiscoverTopology = %+v, %v after %s", top, err, time.Since(start))
		}
	})
}

func TestDiscoverTopologyPrefersAgreementOverLargerSet(t *testing.T) {
	den := Member{IP: "192.0.2.10", Name: "Den", IsVisible: true}
	kitchen := Member{IP: "192.0.2.11", Name: "Kitchen", IsVisible: true}
	office := Member{IP: "192.0.2.12", Name: "Office", IsVisible: true}
	living := Member{IP: "192.0.2.14", Name: "Living Room", IsVisible: true}
	orphan := Member{IP: "192.0.2.5", Name: "Sub"}
	ghost := Member{IP: "192.0.2.13", Name: "Ghost", IsVisible: true}
	stable := testTopology(den, kitchen, office, living, orphan)
	stale := testTopology(ghost, office, den, kitchen, living, orphan)
	var mu sync.Mutex
	calls := map[string]int{}
	stubTopologyDiscovery(t, respondFrom(orphan.IP, den.IP, kitchen.IP, office.IP, office.IP),
		func(_ context.Context, ip string, _ time.Duration) (Topology, error) {
			mu.Lock()
			defer mu.Unlock()
			calls[ip]++
			if ip == orphan.IP || ip == office.IP {
				return stale, nil
			}
			return stable, nil
		})

	top, err := DiscoverTopology(t.Context(), TopologyOptions{})
	if err != nil || top.ResponderIP != den.IP {
		t.Fatalf("DiscoverTopology = %+v, %v", top, err)
	}
	if _, err := top.FindRoom("Ghost"); err == nil {
		t.Fatal("stale members survived the vote")
	}
	if calls[office.IP] != 1 {
		t.Fatalf("duplicate responder queried %d times", calls[office.IP])
	}
}

func TestDiscoverTopologyMatchAppliesEarlierReplies(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		den := Member{IP: "192.0.2.10", Name: "Den", IsVisible: true}
		kitchen := Member{IP: "192.0.2.11", Name: "Kitchen", IsVisible: true}
		stubTopologyDiscovery(t, respondFrom(den.IP, kitchen.IP),
			func(_ context.Context, ip string, _ time.Duration) (Topology, error) {
				if ip == den.IP {
					return ownView(den, ownGroup("den", den, den)), nil
				}
				time.Sleep(time.Millisecond)
				return ownView(kitchen, ownGroup("kitchen", kitchen, kitchen, den)), nil
			})
		top, err := DiscoverTopology(t.Context(), TopologyOptions{
			Match: func(top Topology) bool { return top.HasRoomName("Kitchen") },
		})
		group, found := top.GroupForIP(den.IP)
		if err != nil || top.ResponderIP != kitchen.IP || !found || group.Coordinator.IP != den.IP {
			t.Fatalf("DiscoverTopology = %+v, %v, want Kitchen's reply with Den coordinating itself", top, err)
		}
	})
}

func TestDiscoverTopologyWaitsOnlyForGraceWhenAResponderHangs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const hangingIP = "192.0.2.10"
		const goodIP = "192.0.2.11"
		hangingCanceled := make(chan struct{})
		stubTopologyDiscovery(t, func(ctx context.Context, report func(ssdpResult)) error {
			_ = respondFrom(hangingIP, goodIP)(ctx, report)
			<-ctx.Done()
			return nil
		}, func(ctx context.Context, ip string, _ time.Duration) (Topology, error) {
			if ip == hangingIP {
				<-ctx.Done()
				close(hangingCanceled)
				return Topology{}, ctx.Err()
			}
			return testTopology(Member{IP: goodIP, IsVisible: true}), nil
		})

		start := time.Now()
		top, err := DiscoverTopology(t.Context(), TopologyOptions{})
		if err != nil || top.ResponderIP != goodIP || time.Since(start) != 1750*time.Millisecond {
			t.Fatalf("DiscoverTopology = %+v, %v after %s", top, err, time.Since(start))
		}
		<-hangingCanceled
	})
}

func TestDiscoverTopologyKeepsWaitingWithoutAReplyAfterGrace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const ip = "192.0.2.10"
		stubTopologyDiscovery(t, func(ctx context.Context, report func(ssdpResult)) error {
			_ = respondFrom(ip)(ctx, report)
			<-ctx.Done()
			return nil
		}, func(context.Context, string, time.Duration) (Topology, error) {
			time.Sleep(800 * time.Millisecond)
			return testTopology(Member{IP: ip, IsVisible: true}), nil
		})
		top, err := DiscoverTopology(t.Context(), TopologyOptions{Timeout: time.Second})
		if err != nil || top.ResponderIP != ip {
			t.Fatalf("DiscoverTopology = %+v, %v", top, err)
		}
	})
}

func TestDiscoverTopologyFallsBackWhenEverySSDPSendFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const ip = "192.0.2.10"
		conn := &fakeSSDPConn{closed: make(chan struct{}), sendError: func(int) error { return syscall.EHOSTUNREACH }}
		fakeSSDPSocket(t, conn)
		stubTopologyDiscovery(t, ssdpDiscover, func(_ context.Context, gotIP string, _ time.Duration) (Topology, error) {
			if gotIP != ip {
				return Topology{}, errors.New("wrong scanned IP")
			}
			return testTopology(Member{IP: ip, Name: "Den", IsVisible: true}), nil
		})
		scanAnySpeakerIPFunc = func(context.Context) (string, error) { return ip, nil }

		top, err := DiscoverTopology(t.Context(), TopologyOptions{})
		if err != nil || top.ResponderIP != ip || len(conn.writes) != 3 {
			t.Fatalf("DiscoverTopology = %+v, %v, sends=%d", top, err, len(conn.writes))
		}
	})
}

func TestDiscoverTopologyTotalFailureAttachesTransportErrors(t *testing.T) {
	scanErr := errors.New("interface enumeration failed")
	sendErr := &net.OpError{Op: "write", Net: "udp", Err: syscall.EHOSTUNREACH}
	stubTopologyDiscovery(t, func(context.Context, func(ssdpResult)) error { return sendErr }, nil)
	scanAnySpeakerIPFunc = func(context.Context) (string, error) { return "", scanErr }

	_, err := DiscoverTopology(t.Context(), TopologyOptions{})
	if !errors.Is(err, ErrNoSpeakers) || !errors.Is(err, sendErr) || !errors.Is(err, scanErr) {
		t.Fatalf("missing wrapped errors: %v", err)
	}
	for _, want := range []string{"no speakers found", "SSDP", sendErr.Error(), "subnet scan", scanErr.Error()} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not contain %q", err, want)
		}
	}
	if runtime.GOOS == "darwin" && !strings.Contains(err.Error(), "System Settings > Privacy & Security > Local Network") {
		t.Fatalf("missing macOS hint: %v", err)
	}
}

func TestDiscoverTopologyCallerCancellationStopsSearchAndQueries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := make(chan struct{})
		queryCanceled, searchCanceled := make(chan struct{}), make(chan struct{})
		stubTopologyDiscovery(t, func(ctx context.Context, report func(ssdpResult)) error {
			_ = respondFrom("192.0.2.10")(ctx, report)
			<-ctx.Done()
			close(searchCanceled)
			return ctx.Err()
		}, func(ctx context.Context, _ string, _ time.Duration) (Topology, error) {
			close(started)
			<-ctx.Done()
			close(queryCanceled)
			return Topology{}, ctx.Err()
		})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go func() {
			<-started
			cancel()
		}()
		if _, err := DiscoverTopology(ctx, TopologyOptions{}); !errors.Is(err, context.Canceled) {
			t.Fatalf("expected cancellation, got %v", err)
		}
		<-queryCanceled
		<-searchCanceled
	})
}

func TestDiscoverTopologyUsesOwnGroupDespiteStaleMajority(t *testing.T) {
	den := Member{IP: "192.0.2.12", Name: "Den", IsVisible: true}
	kitchen := Member{IP: "192.0.2.11", Name: "Kitchen", IsVisible: true}
	office := Member{IP: "192.0.2.13", Name: "Office", IsVisible: true}
	stable := ownView(den, ownGroup("den", den, den), ownGroup("kitchen", kitchen, kitchen, office))
	stale := ownView(kitchen, ownGroup("kitchen", kitchen, kitchen, den, office))
	stubTopologyDiscovery(t, respondFrom(den.IP, kitchen.IP, office.IP),
		func(_ context.Context, ip string, _ time.Duration) (Topology, error) {
			if ip == den.IP {
				return stable, nil
			}
			return stale, nil
		})
	top, err := DiscoverTopology(t.Context(), TopologyOptions{})
	group, found := top.GroupForIP(den.IP)
	if err != nil || !found || group.Coordinator.IP != den.IP || top.ResponderIP != kitchen.IP {
		t.Fatalf("Den group = %+v, found=%t, error=%v, want Den's own grouping", group, found, err)
	}
}

func TestDiscoverTopologyScansWhenOnlyAHiddenSpeakerAnswers(t *testing.T) {
	den := Member{IP: "192.0.2.10", Name: "Den", IsVisible: true}
	sub := Member{IP: "192.0.2.5", Name: "Sub"}
	stubTopologyDiscovery(t, respondFrom(sub.IP),
		func(_ context.Context, ip string, _ time.Duration) (Topology, error) {
			if ip == sub.IP {
				return testTopology(sub), nil
			}
			return testTopology(den, sub), nil
		})

	scanAnySpeakerIPFunc = func(context.Context) (string, error) { return den.IP, nil }
	top, err := DiscoverTopology(t.Context(), TopologyOptions{})
	if err != nil || top.ResponderIP != den.IP {
		t.Fatalf("DiscoverTopology = %+v, %v, want the scanned room", top, err)
	}

	scanAnySpeakerIPFunc = func(context.Context) (string, error) { return "", errNoSubnetSpeaker }
	top, err = DiscoverTopology(t.Context(), TopologyOptions{})
	if err != nil || top.ResponderIP != sub.IP {
		t.Fatalf("DiscoverTopology = %+v, %v, want the hidden speaker as a last resort", top, err)
	}
}

func TestDiscoverTopologyUsesMajorityForASilentRoom(t *testing.T) {
	attic := Member{IP: "192.0.2.10", Name: "Attic", IsVisible: true}
	kitchen := Member{IP: "192.0.2.11", Name: "Kitchen", IsVisible: true}
	office := Member{IP: "192.0.2.12", Name: "Office", IsVisible: true}
	silent := Member{IP: "192.0.2.13", Name: "Den", IsVisible: true}
	atticGroup, officeGroup := ownGroup("attic", attic, attic), ownGroup("office", office, office)
	stubTopologyDiscovery(t, respondFrom(attic.IP, kitchen.IP, office.IP),
		func(_ context.Context, ip string, _ time.Duration) (Topology, error) {
			switch ip {
			case attic.IP: // lowest address, outdated
				return ownView(attic, atticGroup, ownGroup("kitchen", kitchen, kitchen), officeGroup, ownGroup("den", silent, silent)), nil
			case kitchen.IP:
				return ownView(kitchen, atticGroup, ownGroup("kitchen", kitchen, kitchen, silent), officeGroup), nil
			default:
				return ownView(office, atticGroup, ownGroup("kitchen", kitchen, kitchen, silent), officeGroup), nil
			}
		})
	top, err := DiscoverTopology(t.Context(), TopologyOptions{})
	group, _ := top.GroupForIP(silent.IP)
	if err != nil || group.Coordinator.IP != kitchen.IP {
		t.Fatalf("silent room grouped under %+v, %v, want the group two of three speakers report", group.Coordinator, err)
	}
}
