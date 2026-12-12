package sonos

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
)

func TestParseZoneGroupStateXML(t *testing.T) {
	payload := `
<ZoneGroupState>
  <ZoneGroups>
    <ZoneGroup Coordinator="RINCON_ABC1400" ID="RINCON_ABC1400:1">
      <ZoneGroupMember ZoneName="Kitchen" UUID="RINCON_ABC1400" Location="http://192.168.1.10:1400/xml/device_description.xml" Invisible="0" />
      <ZoneGroupMember ZoneName="Living Room" UUID="RINCON_DEF1400" Location="http://192.168.1.11:1400/xml/device_description.xml" Invisible="0">
        <Satellite ZoneName="Master Bathroom" UUID="RINCON_MBA1400" Location="http://192.168.1.12:1400/xml/device_description.xml" Invisible="0" />
      </ZoneGroupMember>
    </ZoneGroup>
  </ZoneGroups>
</ZoneGroupState>`

	top, err := parseZoneGroupStateXML(payload)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if len(top.Groups) != 1 {
		t.Fatalf("groups: %d", len(top.Groups))
	}
	if top.Groups[0].Coordinator.IP != "192.168.1.10" {
		t.Fatalf("coordinator ip: %q", top.Groups[0].Coordinator.IP)
	}
	if g, ok := top.GroupForIP("192.168.1.11"); !ok || g.Coordinator.Name != "Kitchen" {
		t.Fatalf("GroupForIP: %v %+v", ok, g)
	}
	if mem, err := top.FindRoom("Master Bathroom"); err != nil || mem.IP != "192.168.1.12" {
		t.Fatalf("satellite parse: %v %+v", err, mem)
	}
}

func TestParseZoneGroupStateXML_NamePrefersVisibleOverSatellite(t *testing.T) {
	payload := `
	<ZoneGroupState>
	  <ZoneGroups>
	    <ZoneGroup Coordinator="RINCON_ABC1400" ID="RINCON_ABC1400:1">
	      <ZoneGroupMember ZoneName="Kitchen" UUID="RINCON_ABC1400" Location="http://192.168.1.10:1400/xml/device_description.xml" Invisible="0" />
	      <ZoneGroupMember ZoneName="Living Room" UUID="RINCON_DEF1400" Location="http://192.168.1.11:1400/xml/device_description.xml" Invisible="0">
	        <Satellite ZoneName="Living Room" UUID="RINCON_SAT1400" Location="http://192.168.1.12:1400/xml/device_description.xml" Invisible="1" />
	      </ZoneGroupMember>
	    </ZoneGroup>
	  </ZoneGroups>
	</ZoneGroupState>`

	top, err := parseZoneGroupStateXML(payload)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	mem, err := top.FindRoom("Living Room")
	if err != nil {
		t.Fatal(err)
	}
	if mem.IP != "192.168.1.11" || !mem.IsVisible {
		t.Fatalf("expected visible member (192.168.1.11) but got %+v", mem)
	}
}

func TestFindRoom(t *testing.T) {
	top := testTopology(
		Member{Name: "den", IP: "192.0.2.11", IsVisible: true},
		Member{Name: "Den", IP: "192.0.2.12", IsVisible: true},
		Member{Name: "Living Room", IP: "192.0.2.13", IsVisible: true},
		Member{Name: "Living Sub", IP: "192.0.2.14"},
		Member{Name: "Kitchen", IP: "192.0.2.15", IsVisible: true},
		Member{Name: "Outdoor Kitchen", IP: "192.0.2.16", IsVisible: true},
	)
	for _, tt := range []struct {
		input, ip, message string
	}{
		{input: "192.0.2.14", ip: "192.0.2.14"},
		{input: "den", ip: "192.0.2.11"},
		{input: " DEN ", ip: "192.0.2.12"},
		{input: "liv", ip: "192.0.2.13"},
		{input: "Living Sub", message: "speaker name not found in topology: Living Sub"},
		{input: "kit", message: `ambiguous speaker name "kit"; matches: Kitchen, Outdoor Kitchen`},
		{input: "192.0.2.20", message: "speaker ip not found in topology: 192.0.2.20"},
	} {
		t.Run(tt.input, func(t *testing.T) {
			room, err := top.FindRoom(tt.input)
			if tt.message == "" {
				if err != nil || room.IP != tt.ip {
					t.Fatalf("FindRoom = %+v, %v, want IP %s", room, err, tt.ip)
				}
			} else if err == nil || err.Error() != tt.message {
				t.Fatalf("FindRoom returned %v, want %q", err, tt.message)
			}
		})
	}
}

func ownGroup(id string, coordinator Member, members ...Member) Group {
	coordinator.IsCoordinator = true
	for i := range members {
		members[i].IsCoordinator = members[i].IP == coordinator.IP
	}
	return Group{ID: id, Coordinator: coordinator, Members: members}
}

func ownView(responder Member, groups ...Group) Topology {
	top := Topology{ResponderIP: responder.IP, Groups: groups, ByIP: make(map[string]Member)}
	for _, g := range groups {
		for _, m := range g.Members {
			top.ByIP[m.IP] = m
		}
	}
	return top
}

func TestTopologyWithOwnGroups(t *testing.T) {
	a := Member{IP: "192.0.2.1", Name: "A", IsVisible: true}
	b := Member{IP: "192.0.2.2", Name: "B", IsVisible: true}
	c := Member{IP: "192.0.2.3", Name: "C", IsVisible: true}
	stereo := Member{IP: "192.0.2.4", Name: "A"}
	satellite := Member{IP: "192.0.2.5", Name: "A"}
	sub := Member{IP: "192.0.2.6", Name: "Sub"}
	ghost := Member{IP: "192.0.2.7", Name: "Ghost", IsVisible: true}
	ag, bg, cg := ownGroup("a", a, a), ownGroup("b", b, b), ownGroup("c", c, c)
	standalone := ownView(b, ag, bg, cg)
	grouped := ownView(b, ownGroup("b", b, a, b), cg)
	aJoinedB := ownView(a, ownGroup("b", b, a, b), cg)
	bJoinedC := ownView(b, ag, ownGroup("c", c, b, c))
	aLeft := ownView(a, ownGroup("a-new", a, a), bg, cg)
	for _, tt := range []struct {
		name  string
		base  Topology
		views []Topology
		want  Topology
	}{
		{"just joined", standalone, []Topology{aJoinedB, standalone, ownView(c, ag, bg, cg)}, grouped},
		{
			"just left", grouped,
			[]Topology{aLeft, grouped, ownView(c, ownGroup("b", b, a, b), cg)},
			ownView(b, ownGroup("a-new", a, a), bg, cg),
		},
		{
			"coordinator left", ownView(a, ownGroup("a", a, a, b, c)),
			[]Topology{aLeft, ownView(b, ownGroup("b-new", b, b, c)), ownView(c, ownGroup("b-new", b, b, c))},
			ownView(a, ownGroup("a-new", a, a), ownGroup("b-new", b, b, c)),
		},
		{"chain", standalone, []Topology{aJoinedB, bJoinedC}, ownView(b, ownGroup("c", c, a, b, c))},
		{
			"own word beats hearsay about a silent coordinator", ownView(c, ag, ownGroup("c", c, b, c)),
			[]Topology{aJoinedB},
			ownView(c, ownGroup("", b, a, b), cg),
		},
		{
			"cycle", grouped,
			[]Topology{aJoinedB, ownView(b, ownGroup("a", a, a, b))},
			ownView(b, ownGroup("", a, a), bg, cg),
		},
		{"missing own views", grouped, []Topology{ownView(c, ag, bg, cg)}, grouped},
		{"nonresponding member follows its coordinator", grouped, []Topology{bJoinedC}, ownView(b, ownGroup("c", c, a, b, c))},
		{
			"bonded rooms and orphan sub",
			ownView(b, ownGroup("b", b, stereo, satellite, a, b), cg, ownGroup("sub", sub, sub)),
			[]Topology{aLeft, ownView(sub, ag, bg, cg, ownGroup("stale", sub, sub))},
			ownView(b, ownGroup("a-new", a, stereo, satellite, a), bg, cg, ownGroup("sub", sub, sub)),
		},
		{
			"ghosts from stale replies", standalone,
			[]Topology{ownView(b, ownGroup("ghost", ghost, ghost, b), ag, cg), ownView(ghost, ownGroup("ghost", ghost, ghost, c)), aJoinedB},
			grouped,
		},
		{
			"only the coordinator can update its ID", grouped,
			[]Topology{ownView(a, ownGroup("b-wrong", b, a, b), cg), ownView(b, ownGroup("b-new", b, a, b))},
			ownView(b, ownGroup("b-new", b, a, b), cg),
		},
		{"no-op", ownView(b, cg, bg, ag), []Topology{standalone}, ownView(b, cg, bg, ag)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			original := ownView(Member{IP: tt.base.ResponderIP}, slices.Clone(tt.base.Groups)...)
			for i := range original.Groups {
				original.Groups[i].Members = slices.Clone(original.Groups[i].Members)
			}
			got := tt.base.WithOwnGroups(tt.views)
			got.answered = nil
			if reflect.DeepEqual(tt.want, tt.base) && !reflect.DeepEqual(got, tt.base) {
				t.Fatalf("no-op changed the base: %+v", got)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("WithOwnGroups = %+v, want %+v", got, tt.want)
			}
			reversed := slices.Clone(tt.views)
			slices.Reverse(reversed)
			got = tt.base.WithOwnGroups(reversed)
			got.answered = nil
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("WithOwnGroups reversed = %+v, want %+v", got, tt.want)
			}
			if !reflect.DeepEqual(tt.base, original) {
				t.Fatalf("base was modified: %+v, want %+v", tt.base, original)
			}
		})
	}
}

func TestTopologyWithOwnGroupsKeepsLinksForFollowUp(t *testing.T) {
	a := Member{IP: "192.0.2.1", Name: "A", IsVisible: true}
	b := Member{IP: "192.0.2.2", Name: "B", IsVisible: true}
	c := Member{IP: "192.0.2.3", Name: "C", IsVisible: true}
	base := ownView(c, ownGroup("c", c, a, b, c))
	first := base.WithOwnGroups([]Topology{ownView(a, ownGroup("b", b, a, b))})
	group, ok := first.GroupForIP(a.IP)
	if !ok || group.Coordinator.IP != b.IP {
		t.Fatalf("first reply grouped A under %+v, want B as A says itself", group.Coordinator)
	}
	final := first.WithOwnGroups([]Topology{ownView(b, ownGroup("b", b, a, b))})
	final.answered = nil
	want := ownView(c, ownGroup("b", b, a, b), ownGroup("c", c, c))
	if !reflect.DeepEqual(final, want) {
		t.Fatalf("WithOwnGroups after follow-up = %+v, want %+v", final, want)
	}
}

func TestResolveGroupCoordinatorLongChain(t *testing.T) {
	links := map[string]string{"10": "10"}
	for i := range 10 {
		links[fmt.Sprint(i)] = fmt.Sprint(i + 1)
	}
	if got := resolveGroupCoordinator("0", links); got != "10" {
		t.Fatalf("resolved coordinator = %s, want 10", got)
	}
}

func TestTopologyWithOwnGroupsRemembersWhoAnswered(t *testing.T) {
	a := Member{IP: "192.0.2.1", Name: "A", IsVisible: true}
	b := Member{IP: "192.0.2.2", Name: "B", IsVisible: true}
	c := Member{IP: "192.0.2.3", Name: "C", IsVisible: true}
	apart := ownView(c, ownGroup("a", a, a), ownGroup("b", b, b), ownGroup("c", c, c))
	// B says it follows C. Later A, still outdated about B, says it follows B.
	top := apart.WithOwnGroups([]Topology{ownView(b, ownGroup("c", c, b, c), ownGroup("a", a, a))})
	top = top.WithOwnGroups([]Topology{ownView(a, ownGroup("b", b, a, b), ownGroup("c", c, c))})
	if group, _ := top.GroupForIP(a.IP); group.Coordinator.IP != c.IP || len(group.Members) != 3 {
		t.Fatalf("A is grouped under %+v with %d members, want all three under C", group.Coordinator, len(group.Members))
	}
}
