package sonos

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type DiscoverOptions struct {
	Timeout          time.Duration
	IncludeInvisible bool
}

type TopologyOptions struct {
	Timeout time.Duration
	Match   func(Topology) bool
}

var ErrNoSpeakers = errors.New("no speakers found")

var (
	errNoSubnetSpeaker         = errors.New("no Sonos speakers found on local subnets")
	errEmptyDiscovery          = fmt.Errorf("%w; subnet scan: %w", ErrNoSpeakers, errNoSubnetSpeaker)
	ssdpDiscoverFunc           = ssdpDiscover
	scanAnySpeakerIPFunc       = scanAnySpeakerIP
	fetchDeviceDescriptionFunc = fetchDeviceDescription
	queryTopology              = func(ctx context.Context, ip string, timeout time.Duration) (Topology, error) {
		return NewClient(ip, timeout).GetTopology(ctx)
	}
	localIPv4SubnetsFunc = localIPv4Subnets
	isPortOpenFunc       = isPortOpen
	netInterfacesFunc    = net.Interfaces
	ifaceAddrsFunc       = func(iface net.Interface) ([]net.Addr, error) { return iface.Addrs() }
)

func DiscoverTopology(ctx context.Context, opts TopologyOptions) (Topology, error) {
	timeout := discoveryTimeout(opts.Timeout)
	opCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	top, _, err := discoverTopology(opCtx, timeout, opts.Match, false)
	if ctx.Err() != nil {
		return Topology{}, ctx.Err()
	}
	return top, err
}

func Discover(ctx context.Context, opts DiscoverOptions) ([]Device, error) {
	top, devices, err := discoverDevices(ctx, TopologyOptions{Timeout: opts.Timeout}, !opts.IncludeInvisible)
	if err != nil {
		return nil, err
	}
	for _, g := range top.Groups {
		for _, m := range g.Members {
			if opts.IncludeInvisible || m.IsVisible {
				devices[m.IP] = Device{IP: m.IP, Name: strings.TrimSpace(m.Name), UDN: m.UUID, Location: m.Location}
			}
		}
	}

	out := make([]Device, 0, len(devices))
	for _, d := range devices {
		if d.Name == "" {
			d.Name = d.IP
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name == out[j].Name {
			return out[i].IP < out[j].IP
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func DiscoverSpeaker(ctx context.Context, timeout time.Duration, name string) (string, error) {
	opts := TopologyOptions{Timeout: timeout}
	if name != "" {
		opts.Match = func(top Topology) bool { return top.HasRoomName(name) }
	}
	top, devices, err := discoverDevices(ctx, opts, true)
	if err != nil {
		return "", err
	}
	if name != "" {
		if len(devices) > 0 {
			members := make([]Member, 0, len(devices))
			for _, d := range devices {
				members = append(members, Member{Name: d.Name, IP: d.IP, IsVisible: true})
			}
			top = Topology{Groups: []Group{{Members: members}}}
		}
		if top.ResponderIP == "" && len(devices) == 0 {
			return "", ErrNoSpeakers
		}
		room, err := top.FindRoom(name)
		return room.IP, err
	}
	if top.ResponderIP != "" {
		return top.ResponderIP, nil
	}
	var speakerIP string
	for ip := range devices {
		if speakerIP == "" || ip < speakerIP {
			speakerIP = ip
		}
	}
	if speakerIP == "" {
		return "", ErrNoSpeakers
	}
	return speakerIP, nil
}

func discoverDevices(ctx context.Context, opts TopologyOptions, visibleOnly bool) (Topology, map[string]Device, error) {
	timeout := discoveryTimeout(opts.Timeout)
	opCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	top, responses, err := discoverTopology(opCtx, timeout, opts.Match, visibleOnly)
	if ctx.Err() != nil {
		return Topology{}, nil, ctx.Err()
	}
	devices := make(map[string]Device)
	if err == nil {
		return top, devices, nil
	}

	httpClient := defaultHTTPClient(timeout)
	var descriptionErr error
	for _, response := range responses {
		if opCtx.Err() != nil {
			break
		}
		ip, _ := hostToIP(response.Location)
		if _, knownInvisible := top.GroupForIP(ip); knownInvisible {
			continue
		}
		name, udn, ip, err := fetchDeviceDescriptionFunc(opCtx, httpClient, response.Location)
		if err != nil {
			descriptionErr = err
		} else if ip != "" {
			devices[ip] = Device{IP: ip, Name: name, UDN: udn, Location: response.Location}
		}
	}
	if ctx.Err() != nil {
		return Topology{}, nil, ctx.Err()
	}
	if len(devices) == 0 {
		if descriptionErr != nil {
			return Topology{}, nil, fmt.Errorf("%w; device description: %w", err, descriptionErr)
		}
		if !errors.Is(err, errEmptyDiscovery) {
			return Topology{}, nil, err
		}
	}
	return Topology{}, devices, nil
}

func discoveryTimeout(timeout time.Duration) time.Duration {
	if timeout <= 0 {
		return DefaultTimeout
	}
	return timeout
}

func discoverTopology(ctx context.Context, timeout time.Duration, match func(Topology) bool, visibleOnly bool) (Topology, []ssdpResult, error) {
	window := 1500 * time.Millisecond
	if timeout <= 2*time.Second {
		window = timeout / 2
	}
	search := searchTopologies(ctx, timeout, window, match)
	var invisible Topology
	if len(search.replies) > 0 {
		top := chooseTopology(search.replies)
		if !visibleOnly || hasVisibleMember(top) {
			return top, nil, nil
		}
		invisible = top
	}
	var ip string
	scanErr := ctx.Err()
	if scanErr == nil {
		ip, scanErr = scanAnySpeakerIPFunc(ctx)
	}
	if scanErr == nil {
		top, err := queryTopology(ctx, ip, timeout)
		if err == nil && hasTopologyMembers(top) {
			if !visibleOnly || hasVisibleMember(top) {
				top.ResponderIP = ip
				return top, nil, nil
			}
			invisible.Groups = slices.Concat(invisible.Groups, top.Groups)
			scanErr = errNoSubnetSpeaker
		} else {
			if err == nil {
				err = errors.New("empty topology")
			}
			scanErr = fmt.Errorf("get topology from %s: %w", ip, err)
		}
	}
	if search.err == nil && search.topologyErr == nil && errors.Is(scanErr, errNoSubnetSpeaker) {
		return invisible, search.responses, errEmptyDiscovery
	}
	err := ErrNoSpeakers
	if search.err != nil {
		err = fmt.Errorf("%w: SSDP: %w", err, search.err)
		if runtime.GOOS == "darwin" && errors.Is(search.err, syscall.EHOSTUNREACH) {
			err = fmt.Errorf("%w (check System Settings > Privacy & Security > Local Network)", err)
		}
	}
	if search.topologyErr != nil {
		err = fmt.Errorf("%w; %w", err, search.topologyErr)
	}
	return invisible, search.responses, fmt.Errorf("%w; subnet scan: %w", err, scanErr)
}

type topologyReply struct {
	Topology
	err error
}

type topologySearch struct {
	replies     []Topology
	responses   []ssdpResult
	err         error
	topologyErr error
}

func searchTopologies(ctx context.Context, timeout, window time.Duration, match func(Topology) bool) topologySearch {
	queryCtx, cancelQueries := context.WithCancel(ctx)
	defer cancelQueries()
	ssdpCtx, cancelSSDP := context.WithTimeout(ctx, window)
	defer cancelSSDP()

	results := make(chan ssdpResult)
	searchDone := make(chan error, 1)
	search := ssdpDiscoverFunc
	go func() {
		searchDone <- search(ssdpCtx, func(r ssdpResult) {
			select {
			case results <- r:
			case <-ssdpCtx.Done():
			}
		})
	}()

	var collected topologySearch
	replies := make(chan topologyReply)
	seen := map[string]bool{}
	pending := 0
	var grace <-chan time.Time
	graceExpired := false
	for {
		if searchDone == nil && (pending == 0 || graceExpired && len(collected.replies) > 0) {
			return collected
		}
		select {
		case <-ctx.Done():
			return collected
		case r := <-results:
			ip, err := hostToIP(r.Location)
			if err != nil || seen[ip] {
				continue
			}
			seen[ip] = true
			collected.responses = append(collected.responses, r)
			pending++
			query := queryTopology
			go func() {
				top, err := query(queryCtx, ip, timeout)
				top.ResponderIP = ip
				select {
				case replies <- topologyReply{Topology: top, err: err}:
				case <-queryCtx.Done():
				}
			}()
		case err := <-searchDone:
			collected.err = err
			searchDone = nil
			if pending > 0 {
				timer := time.NewTimer(250 * time.Millisecond)
				defer timer.Stop()
				grace = timer.C
			}
		case <-grace:
			graceExpired = true
			grace = nil
		case reply := <-replies:
			pending--
			if reply.err != nil {
				slog.Debug("discover: topology query failed", "ip", reply.ResponderIP, "err", reply.err)
				if collected.topologyErr == nil {
					collected.topologyErr = fmt.Errorf("get topology from %s: %w", reply.ResponderIP, reply.err)
				}
				continue
			}
			if !hasTopologyMembers(reply.Topology) {
				continue
			}
			collected.replies = append(collected.replies, reply.Topology)
			if match != nil && authoritative(reply.Topology) && match(reply.Topology) {
				collected.replies = []Topology{reply.Topology}
				return collected
			}
		}
	}
}

func hasTopologyMembers(top Topology) bool {
	for _, g := range top.Groups {
		if len(g.Members) > 0 {
			return true
		}
	}
	return false
}

func hasVisibleMember(top Topology) bool {
	for _, g := range top.Groups {
		for _, m := range g.Members {
			if m.IsVisible {
				return true
			}
		}
	}
	return false
}

func authoritative(top Topology) bool {
	for _, g := range top.Groups {
		for _, m := range g.Members {
			if m.IP == top.ResponderIP && m.IsVisible {
				return true
			}
		}
	}
	return false
}

func chooseTopology(replies []Topology) Topology {
	// An invisible, unbonded speaker can report a stale topology with extra rooms.
	var visibleReplies []Topology
	for _, top := range replies {
		if authoritative(top) {
			visibleReplies = append(visibleReplies, top)
		}
	}
	if len(visibleReplies) > 0 {
		replies = visibleReplies
	}
	if len(replies) == 1 {
		return replies[0]
	}
	type vote struct {
		set      string
		grouping string
		size     int
	}
	setCounts := make(map[string]int)
	groupingCounts := make(map[string]int)
	votes := make([]vote, 0, len(replies))
	for _, top := range replies {
		var members, assignments []string
		for _, g := range top.Groups {
			coordinator := memberID(g.Coordinator)
			for _, m := range g.Members {
				id := memberID(m)
				members = append(members, id)
				assignments = append(assignments, id+"\x00"+coordinator)
			}
		}
		slices.Sort(members)
		members = slices.Compact(members)
		slices.Sort(assignments)
		set := strings.Join(members, "\x00")
		grouping := strings.Join(slices.Compact(assignments), "\x01")
		setCounts[set]++
		groupingCounts[grouping]++
		votes = append(votes, vote{set, grouping, len(members)})
	}

	best := 0
	for i, candidate := range votes {
		current := votes[best]
		switch {
		case setCounts[candidate.set] != setCounts[current.set]:
			if setCounts[candidate.set] > setCounts[current.set] {
				best = i
			}
		case candidate.size != current.size:
			if candidate.size > current.size {
				best = i
			}
		case groupingCounts[candidate.grouping] != groupingCounts[current.grouping]:
			if groupingCounts[candidate.grouping] > groupingCounts[current.grouping] {
				best = i
			}
		case replies[i].ResponderIP < replies[best].ResponderIP:
			best = i
		}
	}
	return replies[best]
}

func memberID(m Member) string {
	if m.UUID != "" {
		return m.UUID
	}
	return m.IP
}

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
