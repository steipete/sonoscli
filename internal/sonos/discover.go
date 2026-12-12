package sonos

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"runtime"
	"slices"
	"sort"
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
	errNoSubnetSpeaker         = errors.New("no Sonos speakers found on local subnets")
	errEmptyDiscovery          = fmt.Errorf("%w; subnet scan: %w", ErrNoSpeakers, errNoSubnetSpeaker)
	ssdpDiscoverFunc           = ssdpDiscover
	scanAnySpeakerIPFunc       = scanAnySpeakerIP
	fetchDeviceDescriptionFunc = fetchDeviceDescription
	queryTopology              = func(ctx context.Context, ip string, timeout time.Duration) (Topology, error) {
		return NewClient(ip, timeout).GetTopology(ctx)
	}
)

func DiscoverTopology(ctx context.Context, opts TopologyOptions) (Topology, error) {
	timeout := discoveryTimeout(opts.Timeout)
	opCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	top, _, err := discoverTopology(opCtx, timeout, opts.Match)
	if ctx.Err() != nil {
		return Topology{}, ctx.Err()
	}
	return top, err
}

func Discover(ctx context.Context, opts DiscoverOptions) ([]Device, error) {
	timeout := discoveryTimeout(opts.Timeout)
	opCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	top, responses, err := discoverTopology(opCtx, timeout, nil)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	devices := make(map[string]Device)
	if err == nil {
		for _, g := range top.Groups {
			for _, m := range g.Members {
				if opts.IncludeInvisible || m.IsVisible {
					devices[m.IP] = Device{IP: m.IP, Name: strings.TrimSpace(m.Name), UDN: m.UUID, Location: m.Location}
				}
			}
		}
	} else {
		httpClient := defaultHTTPClient(timeout)
		var descriptionErr error
		for _, r := range responses {
			if opCtx.Err() != nil {
				break
			}
			name, udn, ip, err := fetchDeviceDescriptionFunc(opCtx, httpClient, r.Location)
			if err != nil {
				descriptionErr = err
			} else if ip != "" {
				devices[ip] = Device{IP: ip, Name: name, UDN: udn, Location: r.Location}
			}
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if len(devices) == 0 {
			if descriptionErr != nil {
				return nil, fmt.Errorf("%w; device description: %w", err, descriptionErr)
			}
			if !errors.Is(err, errEmptyDiscovery) {
				return nil, err
			}
		}
	}

	out := make([]Device, 0, len(devices))
	for _, d := range devices {
		d.Name = cmp.Or(d.Name, d.IP)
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

func discoveryTimeout(timeout time.Duration) time.Duration {
	if timeout <= 0 {
		return DefaultTimeout
	}
	return timeout
}

func discoverTopology(ctx context.Context, timeout time.Duration, match func(Topology) bool) (Topology, []ssdpResult, error) {
	window := 1500 * time.Millisecond
	if timeout <= 2*time.Second {
		window = timeout / 2
	}
	search := searchTopologies(ctx, timeout, window, match)
	if len(search.replies) > 0 {
		return chooseTopology(search.replies), nil, nil
	}

	var ip string
	scanErr := ctx.Err()
	if scanErr == nil {
		ip, scanErr = scanAnySpeakerIPFunc(ctx)
	}
	if scanErr == nil {
		top, err := queryTopology(ctx, ip, timeout)
		if err == nil && hasTopologyMembers(top) {
			top.ResponderIP = ip
			return top, nil, nil
		}
		if err == nil {
			err = errors.New("empty topology")
		}
		scanErr = fmt.Errorf("get topology from %s: %w", ip, err)
	}
	if search.err == nil && search.topologyErr == nil && errors.Is(scanErr, errNoSubnetSpeaker) {
		return Topology{}, search.responses, errEmptyDiscovery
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
	return Topology{}, search.responses, fmt.Errorf("%w; subnet scan: %w", err, scanErr)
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
		top  Topology
		ip   netip.Addr
		set  string
		size int
	}
	counts := make(map[string]int)
	votes := make([]vote, 0, len(replies))
	for _, top := range replies {
		var members []string
		for _, g := range top.Groups {
			for _, m := range g.Members {
				members = append(members, cmp.Or(m.UUID, m.IP))
			}
		}
		slices.Sort(members)
		members = slices.Compact(members)
		set := strings.Join(members, "\x00")
		counts[set]++
		ip, _ := netip.ParseAddr(top.ResponderIP)
		votes = append(votes, vote{top, ip.Unmap(), set, len(members)})
	}

	return slices.MaxFunc(votes, func(a, b vote) int {
		if order := cmp.Or(cmp.Compare(counts[a.set], counts[b.set]), cmp.Compare(a.size, b.size)); order != 0 {
			return order
		}
		if a.ip.IsValid() && b.ip.IsValid() {
			return b.ip.Compare(a.ip)
		}
		if a.ip.IsValid() {
			return 1
		}
		if b.ip.IsValid() {
			return -1
		}
		return cmp.Compare(b.top.ResponderIP, a.top.ResponderIP)
	}).top
}
