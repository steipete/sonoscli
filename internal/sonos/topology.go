package sonos

import (
	"context"
	"encoding/xml"
	"fmt"
	"maps"
	"net"
	"slices"
	"strings"
)

type Member struct {
	Name          string `json:"name"`
	IP            string `json:"ip"`
	UUID          string `json:"uuid"`
	Location      string `json:"location"`
	IsVisible     bool   `json:"isVisible"`
	IsCoordinator bool   `json:"isCoordinator"`
}

type Group struct {
	ID          string   `json:"id"`
	Coordinator Member   `json:"coordinator"`
	Members     []Member `json:"members"`
}

type Topology struct {
	Groups      []Group           `json:"groups"`
	ByIP        map[string]Member `json:"-"`
	ResponderIP string            `json:"-"`
	ownGroups   *ownGroupState
}

type ownGroupState struct {
	base    Topology
	reports map[string]ownGroupReport
}

type ownGroupReport struct{ coordinator, id string }

func (c *Client) GetTopology(ctx context.Context) (Topology, error) {
	resp, err := c.soapCall(ctx, controlZoneGroupTopology, urnZoneGroupTopology, "GetZoneGroupState", nil)
	if err != nil {
		return Topology{}, err
	}
	zgs := resp["ZoneGroupState"]
	if zgs == "" {
		return Topology{}, fmt.Errorf("zone group state missing in response")
	}
	top, err := parseZoneGroupStateXML(zgs)
	top.ResponderIP = c.IP
	return top, err
}

type zgsEnvelope struct {
	ZoneGroups *struct {
		Groups []zgsGroup `xml:"ZoneGroup"`
	} `xml:"ZoneGroups"`
	Groups []zgsGroup `xml:"ZoneGroup"`
}

type zgsGroup struct {
	Coordinator string      `xml:"Coordinator,attr"`
	ID          string      `xml:"ID,attr"`
	Members     []zgsMember `xml:"ZoneGroupMember"`
}

type zgsMember struct {
	ZoneName  string `xml:"ZoneName,attr"`
	Location  string `xml:"Location,attr"`
	UUID      string `xml:"UUID,attr"`
	Invisible string `xml:"Invisible,attr"`
	// Home-theater satellites appear nested under a ZoneGroupMember.
	// Some firmwares also use nested members for bonded devices.
	Satellites []zgsMember `xml:"Satellite"`
}

func parseZoneGroupStateXML(payload string) (Topology, error) {
	var env zgsEnvelope
	if err := xml.Unmarshal([]byte(payload), &env); err != nil {
		return Topology{}, err
	}

	groups := env.Groups
	if env.ZoneGroups != nil && len(env.ZoneGroups.Groups) > 0 {
		groups = env.ZoneGroups.Groups
	}

	t := Topology{ByIP: map[string]Member{}}

	for _, g := range groups {
		members := make([]Member, 0, len(g.Members))
		var coordinator Member
		for _, m := range g.Members {
			mem, ok := toMember(g.Coordinator, m)
			if ok {
				if mem.IsCoordinator {
					coordinator = mem
				}
				members = append(members, mem)
				t.ByIP[mem.IP] = mem
			}

			// Include nested satellites (and other nested members) if present.
			for _, sat := range m.Satellites {
				smem, ok := toMember("", sat)
				if !ok {
					continue
				}
				// Satellites cannot be coordinators.
				smem.IsCoordinator = false
				members = append(members, smem)
				t.ByIP[smem.IP] = smem
			}
		}

		// Fallback: if we didn't find coordinator by UUID, pick first member.
		if coordinator.UUID == "" && len(members) > 0 {
			coordinator = members[0]
			coordinator.IsCoordinator = true
		}

		t.Groups = append(t.Groups, Group{
			ID:          g.ID,
			Coordinator: coordinator,
			Members:     members,
		})
	}

	return t, nil
}

func toMember(groupCoordinatorUUID string, m zgsMember) (Member, bool) {
	ip, err := hostToIP(m.Location)
	if err != nil || ip == "" {
		return Member{}, false
	}
	mem := Member{
		Name:      m.ZoneName,
		IP:        ip,
		UUID:      m.UUID,
		Location:  m.Location,
		IsVisible: m.Invisible != "1",
	}
	if groupCoordinatorUUID != "" {
		mem.IsCoordinator = mem.UUID == groupCoordinatorUUID
	}
	return mem, true
}

func (t Topology) FindRoom(nameOrIP string) (Member, error) {
	name := strings.TrimSpace(nameOrIP)
	needle := strings.ToLower(name)
	var best Member
	var bestRank int
	var matches []string
	for _, g := range t.Groups {
		for _, m := range g.Members {
			if name != "" && m.IP == name {
				return m, nil
			}
			if name == "" || !m.IsVisible {
				continue
			}
			rank := 0
			switch {
			case m.Name == name:
				rank = 3
			case strings.EqualFold(m.Name, name):
				rank = 2
			case strings.Contains(strings.ToLower(m.Name), needle):
				rank = 1
				matches = append(matches, m.Name)
			}
			if rank > bestRank || rank != 0 && rank == bestRank && roomBefore(m, best) {
				best, bestRank = m, rank
			}
		}
	}
	if net.ParseIP(name) != nil {
		return Member{}, fmt.Errorf("speaker ip not found in topology: %s", name)
	}
	if bestRank == 1 && len(matches) > 1 {
		slices.Sort(matches)
		return Member{}, fmt.Errorf("ambiguous speaker name %q; matches: %s", name, strings.Join(matches, ", "))
	}
	if bestRank > 0 {
		return best, nil
	}
	return Member{}, fmt.Errorf("speaker name not found in topology: %s", name)
}

func roomBefore(a, b Member) bool {
	if a.Name != b.Name {
		return a.Name < b.Name
	}
	if a.IsCoordinator != b.IsCoordinator {
		return a.IsCoordinator
	}
	return a.IP < b.IP
}

func (t Topology) HasRoomName(name string) bool {
	for _, g := range t.Groups {
		for _, m := range g.Members {
			if m.IsVisible && strings.EqualFold(m.Name, name) {
				return true
			}
		}
	}
	return false
}

func (t Topology) GroupForIP(ip string) (Group, bool) {
	for _, g := range t.Groups {
		for _, m := range g.Members {
			if m.IP == ip {
				return g, true
			}
		}
	}
	return Group{}, false
}

// WithOwnGroups updates each visible room's group from that room's own reply.
func (t Topology) WithOwnGroups(views []Topology) Topology {
	if len(views) == 0 {
		return t
	}
	// A follow-up reply can change an intermediate coordinator in a resolved chain.
	base := t
	reports := make(map[string]ownGroupReport)
	if t.ownGroups != nil {
		base = t.ownGroups.base
		reports = maps.Clone(t.ownGroups.reports)
	}
	members := make(map[string]Member)
	ids := make(map[string]string)
	coordinators := make(map[string]string)
	for _, g := range base.Groups {
		ids[g.Coordinator.IP] = g.ID
		for _, m := range g.Members {
			members[m.IP] = m
			if m.IsVisible {
				coordinators[m.IP] = g.Coordinator.IP
			}
		}
	}

	for _, view := range views {
		ip := view.ResponderIP
		if !members[ip].IsVisible || !authoritative(view) {
			continue
		}
		g, _ := view.GroupForIP(ip)
		coord := g.Coordinator.IP
		if !members[coord].IsVisible {
			continue
		}
		reports[ip] = ownGroupReport{coordinator: coord, id: g.ID}
	}
	updated := false
	for ip, report := range reports {
		coord := report.coordinator
		updated = updated || coordinators[ip] != coord
		coordinators[ip] = coord
		if ip == coord && report.id != "" {
			updated = updated || ids[ip] != report.id
			ids[ip] = report.id
		}
	}
	if !updated {
		return base
	}

	resolved := make(map[string]string, len(coordinators))
	for ip := range coordinators {
		resolved[ip] = resolveGroupCoordinator(ip, coordinators)
	}

	out := Topology{ByIP: make(map[string]Member, len(members)), ResponderIP: t.ResponderIP}
	groupIndex := make(map[string]int)
	changed := false
	for _, g := range base.Groups {
		baseCoordinator := g.Coordinator.IP
		rooms := make(map[string]Member)
		for _, m := range g.Members {
			if room := rooms[m.Name]; m.IsVisible && (room.IP == "" || roomBefore(m, room)) {
				rooms[m.Name] = m
			}
		}
		for _, m := range g.Members {
			coord, ok := resolved[m.IP]
			if !ok {
				coord = baseCoordinator
				if room := rooms[m.Name]; room.IP != "" {
					coord = resolved[room.IP]
				} else if next, ok := resolved[baseCoordinator]; ok {
					coord = next
				}
			}
			changed = changed || coord != baseCoordinator || ids[coord] != g.ID
			i, ok := groupIndex[coord]
			if !ok {
				i = len(out.Groups)
				groupIndex[coord] = i
				leader := members[coord]
				leader.IsCoordinator = leader.IP != ""
				out.Groups = append(out.Groups, Group{ID: ids[coord], Coordinator: leader})
			}
			m.IsCoordinator = m.IP == coord
			out.Groups[i].Members = append(out.Groups[i].Members, m)
			out.ByIP[m.IP] = m
		}
	}
	if !changed {
		out = base
	}
	out.ownGroups = &ownGroupState{base: base, reports: reports}
	return out
}

func resolveGroupCoordinator(ip string, coordinators map[string]string) string {
	coord := ip
	for range len(coordinators) + 1 {
		next, ok := coordinators[coord]
		if !ok || next == coord {
			return coord
		}
		coord = next
	}
	// A cycle has no coordinator to follow.
	return ip
}
