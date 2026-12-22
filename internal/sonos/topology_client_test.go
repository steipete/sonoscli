package sonos

import (
	"strings"
	"testing"
)

func TestClientGetTopology_Success(t *testing.T) {
	t.Parallel()

	zgs := `<ZoneGroupState><ZoneGroups><ZoneGroup Coordinator="RINCON_ABC1400" ID="RINCON_ABC1400:1"><ZoneGroupMember ZoneName="Office" UUID="RINCON_ABC1400" Location="http://192.168.1.10:1400/xml/device_description.xml" Invisible="0" /></ZoneGroup></ZoneGroups></ZoneGroupState>`
	escaped := strings.NewReplacer("<", "&lt;", ">", "&gt;").Replace(zgs)

	c := speakerWithSOAP(t, controlZoneGroupTopology, urnZoneGroupTopology, soapExchange{"GetZoneGroupState", "", "<ZoneGroupState>" + escaped + "</ZoneGroupState>"})
	top, err := c.GetTopology(t.Context())
	if err != nil {
		t.Fatalf("GetTopology: %v", err)
	}
	if mem, err := top.FindRoom("Office"); err != nil || mem.IP != "192.168.1.10" {
		t.Fatalf("expected Office member, got err=%v mem=%+v", err, mem)
	}
}

func TestClientGetTopology_MissingZoneGroupStateErrors(t *testing.T) {
	t.Parallel()

	c := speakerWithSOAP(t, controlZoneGroupTopology, urnZoneGroupTopology, soapExchange{"GetZoneGroupState", "", "<Nope></Nope>"})
	_, err := c.GetTopology(t.Context())
	if err == nil || !strings.Contains(err.Error(), "zone group state missing") {
		t.Fatalf("expected missing ZoneGroupState error, got: %v", err)
	}
}
