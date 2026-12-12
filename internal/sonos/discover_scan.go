package sonos

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"time"
)

var (
	localIPv4SubnetsFunc = localIPv4Subnets
	isPortOpenFunc       = isPortOpen
	netInterfacesFunc    = net.Interfaces
	ifaceAddrsFunc       = func(iface net.Interface) ([]net.Addr, error) { return iface.Addrs() }
)

func scanAnySpeakerIP(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	subnets, err := localIPv4SubnetsFunc()
	if err != nil {
		return "", err
	}
	if len(subnets) == 0 {
		return "", errNoSubnetSpeaker
	}
	slog.Debug("discover: subnet scan start", "subnets", subnets)

	scanCtx, stop := context.WithCancel(ctx)
	defer stop()
	httpClient := defaultHTTPClient(2 * time.Second)
	candidates := make(chan string)
	found := make(chan string, 1)
	var wg sync.WaitGroup
	for range 128 {
		wg.Go(func() {
			for ip := range candidates {
				if scanCtx.Err() != nil {
					return
				}
				if !isPortOpenFunc(scanCtx, ip, 1400, 250*time.Millisecond) {
					continue
				}
				location := fmt.Sprintf("http://%s:1400/xml/device_description.xml", ip)
				if _, _, _, err := fetchDeviceDescriptionFunc(scanCtx, httpClient, location); err != nil {
					continue
				}
				select {
				case found <- ip:
					stop()
				default:
				}
				return
			}
		})
	}

	seen := map[netip.Addr]bool{}
Scan:
	for _, subnet := range subnets {
		for ip := subnet.Addr().Next(); subnet.Contains(ip.Next()); ip = ip.Next() {
			if seen[ip] {
				continue
			}
			seen[ip] = true
			select {
			case candidates <- ip.String():
			case <-scanCtx.Done():
				break Scan
			}
		}
	}
	close(candidates)
	wg.Wait()

	if err := ctx.Err(); err != nil {
		return "", err
	}
	select {
	case ip := <-found:
		return ip, nil
	default:
		return "", errNoSubnetSpeaker
	}
}

func localIPv4Subnets() ([]netip.Prefix, error) {
	ifaces, err := netInterfacesFunc()
	if err != nil {
		return nil, err
	}
	var local, linkLocal []netip.Prefix
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		addrs, err := ifaceAddrsFunc(iface)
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
		return local, nil
	}
	return linkLocal, nil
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
