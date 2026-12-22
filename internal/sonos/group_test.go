package sonos

import "testing"

func TestJoinGroupAndLeaveGroup(t *testing.T) {
	t.Parallel()
	c := speakerWithSOAP(t, controlAVTransport, urnAVTransport,
		soapExchange{"SetAVTransportURI", instanceArg + "<CurrentURI>x-rincon:RINCON_ABC1400</CurrentURI><CurrentURIMetaData></CurrentURIMetaData>", ""},
		soapExchange{"BecomeCoordinatorOfStandaloneGroup", instanceArg, ""})
	if err := c.JoinGroup(t.Context(), ""); err == nil || err.Error() != "coordinator UUID is required" {
		t.Fatalf("expected error")
	}
	if err := c.JoinGroup(t.Context(), "RINCON_ABC1400"); err != nil {
		t.Fatalf("JoinGroup: %v", err)
	}
	if err := c.LeaveGroup(t.Context()); err != nil {
		t.Fatalf("LeaveGroup: %v", err)
	}
}
