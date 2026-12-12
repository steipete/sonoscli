package sonos

import "testing"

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
