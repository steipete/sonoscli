package sonos

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"runtime"
	"slices"
	"strings"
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
	errNoSubnetSpeaker = errors.New("no Sonos speakers found on local subnets")
	errEmptyDiscovery  = fmt.Errorf("%w; subnet scan: %w", ErrNoSpeakers, errNoSubnetSpeaker)
)

type discoverer struct {
	search  func(context.Context, func(ssdpResult)) error
	query   func(context.Context, string, time.Duration) (Topology, error)
	subnets func() ([]netip.Prefix, error)
	probe   func(context.Context, *Client, string) bool
}

func newDiscoverer() discoverer {
	return discoverer{
		search: func(ctx context.Context, report func(ssdpResult)) error {
			return ssdpDiscover(ctx, report, func() (ssdpUDPConn, error) {
				return net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero})
			})
		},
		query: func(ctx context.Context, ip string, timeout time.Duration) (Topology, error) {
			return NewClient(ip, timeout).GetTopology(ctx)
		},
		subnets: localIPv4Subnets,
		probe:   probeSpeaker,
	}
}

func DiscoverTopology(ctx context.Context, opts TopologyOptions) (Topology, error) {
	return newDiscoverer().topology(ctx, opts)
}

func Discover(ctx context.Context, opts DiscoverOptions) ([]Device, error) {
	return newDiscoverer().devices(ctx, opts)
}

func (d discoverer) topology(ctx context.Context, opts TopologyOptions) (Topology, error) {
	timeout := discoveryTimeout(opts.Timeout)
	opCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	top, _, err := d.discoverTopology(opCtx, timeout, opts.Match)
	if ctx.Err() != nil {
		return Topology{}, ctx.Err()
	}
	return top, err
}

func (d discoverer) devices(ctx context.Context, opts DiscoverOptions) ([]Device, error) {
	timeout := discoveryTimeout(opts.Timeout)
	opCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	top, responses, err := d.discoverTopology(opCtx, timeout, nil)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	devices := make(map[string]Device)
	for m := range top.members {
		if opts.IncludeInvisible || m.IsVisible {
			devices[m.IP] = Device{IP: m.IP, Name: strings.TrimSpace(m.Name), UDN: m.UUID, Location: m.Location}
		}
	}
	if err != nil {
		descriptionErr := collectDescriptions(opCtx, timeout, responses, devices)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if len(devices) == 0 && descriptionErr != nil {
			return nil, fmt.Errorf("%w; device description: %w", err, descriptionErr)
		}
		if len(devices) == 0 && !errors.Is(err, errEmptyDiscovery) {
			return nil, err
		}
	}
	out := make([]Device, 0, len(devices))
	for _, device := range devices {
		device.Name = cmp.Or(device.Name, device.IP)
		out = append(out, device)
	}
	slices.SortFunc(out, func(a, b Device) int { return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.IP, b.IP)) })
	return out, nil
}

func collectDescriptions(ctx context.Context, timeout time.Duration, responses []ssdpResult, devices map[string]Device) error {
	client := NewClient("", timeout)
	var lastErr error
	for _, r := range responses {
		if ctx.Err() != nil {
			break
		}
		device, err := client.fetchDeviceDescription(ctx, r.Location)
		if err != nil {
			lastErr = err
			continue
		}
		devices[device.IP] = device
	}
	return lastErr
}

func discoveryTimeout(timeout time.Duration) time.Duration {
	if timeout <= 0 {
		return DefaultTimeout
	}
	return timeout
}

func (d discoverer) discoverTopology(ctx context.Context, timeout time.Duration, match func(Topology) bool) (Topology, []ssdpResult, error) {
	window := 1500 * time.Millisecond
	if timeout <= 2*time.Second {
		window = timeout / 2
	}
	search := d.searchTopologies(ctx, timeout, window, match)
	if search.matched != nil {
		return search.matched.WithOwnGroups(search.replies), nil, nil
	}
	var hidden Topology
	if len(search.replies) > 0 {
		top := chooseTopology(search.replies)
		if hasMember(top, func(m Member) bool { return m.IsVisible }) {
			return top, nil, nil
		}
		hidden = top // Only an unbonded sub answered. Look for a room before settling for it.
	}

	ip, scanErr := d.scanAnySpeakerIP(ctx)
	if scanErr == nil {
		top, err := d.query(ctx, ip, timeout)
		if err == nil && hasMember(top, anyMember) {
			top.ResponderIP = ip
			return top, nil, nil
		}
		if err == nil {
			err = errors.New("empty topology")
		}
		scanErr = fmt.Errorf("get topology from %s: %w", ip, err)
	}
	if len(hidden.Groups) > 0 {
		return hidden, nil, nil
	}
	return Topology{}, search.responses, search.failure(scanErr)
}

func (search topologySearch) failure(scanErr error) error {
	if search.err == nil && search.topologyErr == nil && errors.Is(scanErr, errNoSubnetSpeaker) {
		return errEmptyDiscovery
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
	return fmt.Errorf("%w; subnet scan: %w", err, scanErr)
}

type topologyReply struct {
	Topology
	err error
}

type topologySearch struct {
	replies     []Topology
	matched     *Topology
	responses   []ssdpResult
	err         error
	topologyErr error
}

func (d discoverer) searchTopologies(ctx context.Context, timeout, window time.Duration, match func(Topology) bool) topologySearch {
	queryCtx, cancelQueries := context.WithCancel(ctx)
	defer cancelQueries()
	ssdpCtx, cancelSSDP := context.WithTimeout(ctx, window)
	defer cancelSSDP()

	results := make(chan ssdpResult)
	searchDone := make(chan error, 1)

	go func() {
		searchDone <- d.search(ssdpCtx, func(r ssdpResult) {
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
			go d.queryResponder(queryCtx, ip, timeout, replies)
		case err := <-searchDone:
			collected.err = err
			searchDone = nil
			grace = time.After(250 * time.Millisecond)
		case <-grace:
			graceExpired = true
			grace = nil
		case reply := <-replies:
			pending--
			if collected.accept(reply, match) {
				return collected
			}
		}
	}
}

func (d discoverer) queryResponder(ctx context.Context, ip string, timeout time.Duration, replies chan<- topologyReply) {
	top, err := d.query(ctx, ip, timeout)
	top.ResponderIP = ip
	select {
	case replies <- topologyReply{Topology: top, err: err}:
	case <-ctx.Done():
	}
}

func (s *topologySearch) accept(reply topologyReply, match func(Topology) bool) bool {
	if reply.err != nil {
		slog.Debug("discover: topology query failed", "ip", reply.ResponderIP, "err", reply.err)
		if s.topologyErr == nil {
			s.topologyErr = fmt.Errorf("get topology from %s: %w", reply.ResponderIP, reply.err)
		}
		return false
	}
	if !hasMember(reply.Topology, anyMember) {
		return false
	}
	s.replies = append(s.replies, reply.Topology)
	if match != nil && authoritative(reply.Topology) && match(reply.Topology) {
		s.matched = &reply.Topology
		return true
	}
	return false
}

func anyMember(Member) bool { return true }

func hasMember(top Topology, match func(Member) bool) bool {
	for m := range top.members {
		if match(m) {
			return true
		}
	}
	return false
}

// authoritative reports whether the topology came from a room that is itself part of it.
func authoritative(top Topology) bool {
	return hasMember(top, func(m Member) bool { return m.IsVisible && m.IP == top.ResponderIP })
}

// chooseTopology takes the view most speakers agree on, not the largest one: an
// unbonded, invisible speaker can report rooms that are long gone. Every room that
// answered then settles its own group; the vote covers the silent ones.
func chooseTopology(replies []Topology) Topology {
	candidates := slices.DeleteFunc(slices.Clone(replies), func(t Topology) bool { return !authoritative(t) })
	if len(candidates) == 0 {
		candidates = replies
	}
	votes := make(map[string]int)
	for _, top := range candidates {
		votes[top.memberKey()]++
		votes[top.groupingKey()]++
	}
	base := slices.MaxFunc(candidates, func(a, b Topology) int {
		return cmp.Or(
			cmp.Compare(votes[a.memberKey()], votes[b.memberKey()]),
			cmp.Compare(len(a.ByIP), len(b.ByIP)),
			cmp.Compare(votes[a.groupingKey()], votes[b.groupingKey()]),
			cmp.Compare(b.ResponderIP, a.ResponderIP),
		)
	})
	return base.WithOwnGroups(replies)
}

func (t Topology) memberKey() string {
	return t.key(func(_ Group, m Member) string { return m.IP })
}

func (t Topology) groupingKey() string {
	return t.key(func(g Group, m Member) string { return m.IP + " in " + g.Coordinator.IP })
}

func (t Topology) key(describe func(Group, Member) string) string {
	var parts []string
	for _, g := range t.Groups {
		for _, m := range g.Members {
			parts = append(parts, describe(g, m))
		}
	}
	slices.Sort(parts)
	return strings.Join(parts, "\n")
}
