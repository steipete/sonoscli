package sonos

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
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

	var ip string
	scanErr := ctx.Err()
	if scanErr == nil {
		ip, scanErr = scanAnySpeakerIPFunc(ctx)
	}
	if scanErr == nil {
		top, err := queryTopology(ctx, ip, timeout)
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
	matched     *Topology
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
			if !hasMember(reply.Topology, anyMember) {
				continue
			}
			collected.replies = append(collected.replies, reply.Topology)
			if match != nil && authoritative(reply.Topology) && match(reply.Topology) {
				collected.matched = &reply.Topology
				return collected
			}
		}
	}
}

func anyMember(Member) bool { return true }

func hasMember(top Topology, match func(Member) bool) bool {
	return slices.ContainsFunc(top.Groups, func(g Group) bool { return slices.ContainsFunc(g.Members, match) })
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
