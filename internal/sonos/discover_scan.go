package sonos

import (
	"context"
	"log/slog"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"time"
)

func probeSpeaker(ctx context.Context, client *Client, ip string) bool {
	if !isPortOpen(ctx, ip, 1400, 250*time.Millisecond) {
		return false
	}
	_, err := client.fetchDeviceDescription(ctx, "http://"+ip+":1400/xml/device_description.xml")
	return err == nil
}

func (d discoverer) scanAnySpeakerIP(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	subnets, err := d.subnets()
	if err != nil {
		return "", err
	}
	if len(subnets) == 0 {
		return "", errNoSubnetSpeaker
	}
	slog.Debug("discover: subnet scan start", "subnets", subnets)

	scanCtx, stop := context.WithCancel(ctx)
	defer stop()
	client := NewClient("", 2*time.Second)
	candidates := make(chan string)
	var found string
	var first sync.Once
	var wg sync.WaitGroup
	worker := func() {
		for ip := range candidates {
			if scanCtx.Err() != nil {
				return
			}
			if !d.probe(scanCtx, client, ip) {
				continue
			}
			first.Do(func() {
				found = ip
				stop()
			})
			return
		}
	}
	for range 128 {
		wg.Go(worker)
	}
	sendCandidates(scanCtx, subnets, candidates)
	close(candidates)
	wg.Wait()

	if err := ctx.Err(); err != nil {
		return "", err
	}
	if found == "" {
		return "", errNoSubnetSpeaker
	}
	return found, nil
}

func sendCandidates(ctx context.Context, subnets []netip.Prefix, candidates chan<- string) {
	seen := map[netip.Addr]bool{}
	for _, subnet := range subnets {
		for ip := subnet.Addr().Next(); subnet.Contains(ip.Next()); ip = ip.Next() {
			if seen[ip] {
				continue
			}
			seen[ip] = true
			select {
			case candidates <- ip.String():
			case <-ctx.Done():
				return
			}
		}
	}
}

func localIPv4Subnets() ([]netip.Prefix, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	return eligibleSubnets(ifaces, (*net.Interface).Addrs), nil
}

func eligibleSubnets(ifaces []net.Interface, addrsFor func(*net.Interface) ([]net.Addr, error)) []netip.Prefix {
	var local, linkLocal []netip.Prefix
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		addrs, err := addrsFor(&iface)
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(ipNet.IP)
			bits, total := ipNet.Mask.Size()
			if !ok || !ip.Unmap().Is4() || total != 32 || bits >= 31 {
				continue
			}
			ip = ip.Unmap()
			subnet := netip.PrefixFrom(ip, max(bits, 24)).Masked()
			if ip.IsLinkLocalUnicast() {
				linkLocal = append(linkLocal, subnet)
			} else {
				local = append(local, subnet)
			}
		}
	}
	if len(local) > 0 {
		return local
	}
	return linkLocal
}

func isPortOpen(ctx context.Context, ip string, port int, timeout time.Duration) bool {
	d := net.Dialer{Timeout: timeout}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(ip, strconv.Itoa(port)))
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}
