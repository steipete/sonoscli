package sonos

import (
	"context"
	"encoding/xml"
	"errors"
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
	answered    map[string]bool   // rooms that reported their own group
}

func (c *Client) GetTopology(ctx context.Context) (Topology, error) {
	resp, err := c.soapCall(ctx, controlZoneGroupTopology, urnZoneGroupTopology, "GetZoneGroupState")
	if err != nil {
		return Topology{}, err
	}
	zgs := resp["ZoneGroupState"]
	if zgs == "" {
		return Topology{}, errors.New("zone group state missing in response")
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
		t.Groups = append(t.Groups, g.group(t.ByIP))
	}
	return t, nil
}

func (g zgsGroup) group(byIP map[string]Member) Group {
	group := Group{ID: g.ID, Members: make([]Member, 0, len(g.Members))}
	add := func(m zgsMember, coordinator string) {
		member, ok := toMember(coordinator, m)
		if !ok {
			return
		}
		if member.IsCoordinator {
			group.Coordinator = member
		}
		group.Members = append(group.Members, member)
		byIP[member.IP] = member
	}
	for _, m := range g.Members {
		add(m, g.Coordinator)
		// Satellites cannot be coordinators.
		for _, sat := range m.Satellites {
			add(sat, "")
		}
	}
	// Fallback: if we didn't find coordinator by UUID, pick first member.
	if group.Coordinator.UUID == "" && len(group.Members) > 0 {
		group.Coordinator = group.Members[0]
		group.Coordinator.IsCoordinator = true
	}
	return group
}

func toMember(groupCoordinatorUUID string, m zgsMember) (Member, bool) {
	ip, err := hostToIP(m.Location)
	if err != nil || ip == "" {
		return Member{}, false
	}
	return Member{
		Name:      m.ZoneName,
		IP:        ip,
		UUID:      m.UUID,
		Location:  m.Location,
		IsVisible: m.Invisible != "1", IsCoordinator: groupCoordinatorUUID != "" && m.UUID == groupCoordinatorUUID,
	}, true
}

func (t Topology) members(yield func(Member) bool) {
	for _, g := range t.Groups {
		for _, m := range g.Members {
			if !yield(m) {
				return
			}
		}
	}
}

func (t Topology) FindRoom(nameOrIP string) (Member, error) {
	name := strings.TrimSpace(nameOrIP)
	needle := strings.ToLower(name)
	var best Member
	var bestRank int
	var matches []string
	for m := range t.members {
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
	return hasMember(t, func(m Member) bool { return m.IsVisible && strings.EqualFold(m.Name, name) })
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
// After a join or leave, other speakers can report the old group for several seconds.
func (t Topology) WithOwnGroups(views []Topology) Topology {
	members := make(map[string]Member)
	ids := make(map[string]string)
	coordinators := make(map[string]string)
	for _, g := range t.Groups {
		ids[g.Coordinator.IP] = g.ID
		for _, m := range g.Members {
			members[m.IP] = m
			if m.IsVisible {
				coordinators[m.IP] = g.Coordinator.IP
			}
		}
	}

	updated := false
	assign := func(ip, coord string) {
		updated = updated || coordinators[ip] != coord
		coordinators[ip] = coord
	}
	answered := maps.Clone(t.answered)
	if answered == nil {
		answered = make(map[string]bool)
	}
	for _, view := range views {
		ip := view.ResponderIP
		own, _ := view.GroupForIP(ip)
		coord := own.Coordinator.IP
		if !authoritative(view) || !members[ip].IsVisible || !members[coord].IsVisible {
			continue
		}
		answered[ip] = true
		assign(ip, coord)
		if ip == coord && own.ID != "" {
			updated = updated || ids[ip] != own.ID
			ids[ip] = own.ID
		}
	}
	for ip := range answered {
		// A room's own word about its coordinator beats hearsay about that coordinator.
		if coord := coordinators[ip]; !answered[coord] {
			assign(coord, coord)
		}
	}
	t.answered = answered
	if !updated {
		return t
	}

	return t.regroup(members, ids, coordinators)
}

func (g Group) visibleRooms() map[string]Member {
	rooms := make(map[string]Member)
	for _, m := range g.Members {
		if room := rooms[m.Name]; m.IsVisible && (room.IP == "" || roomBefore(m, room)) {
			rooms[m.Name] = m
		}
	}
	return rooms
}

func (t Topology) regroup(members map[string]Member, ids, coordinators map[string]string) Topology {
	resolved := make(map[string]string, len(coordinators))
	for ip := range coordinators {
		resolved[ip] = resolveGroupCoordinator(ip, coordinators)
	}

	out := Topology{ByIP: make(map[string]Member, len(members)), ResponderIP: t.ResponderIP, answered: t.answered}
	groupIndex := make(map[string]int)
	for _, g := range t.Groups {
		baseCoordinator := g.Coordinator.IP
		rooms := g.visibleRooms()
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
