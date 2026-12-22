package sonos

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestAVTransportCommands(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		action, args string
		call         func(*Client, context.Context) error
	}{
		{"Play", "<Speed>1</Speed>", (*Client).Play},
		{"Pause", "", (*Client).Pause},
		{"Stop", "", (*Client).Stop},
		{"Next", "", (*Client).Next},
		{"Previous", "", (*Client).Previous},
		{"BecomeCoordinatorOfStandaloneGroup", "", (*Client).LeaveGroup},
		{"RemoveAllTracksFromQueue", "", (*Client).RemoveAllTracksFromQueue},
	} {
		t.Run(tc.action, func(t *testing.T) {
			t.Parallel()
			c := speakerWithSOAP(t, controlAVTransport, urnAVTransport, soapExchange{tc.action, instanceArg + tc.args, ""})
			if err := tc.call(c, t.Context()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAVTransportQueueAndInfoCalls(t *testing.T) {
	t.Parallel()
	c := speakerWithSOAP(t, controlAVTransport, urnAVTransport,
		soapExchange{"SetAVTransportURI", instanceArg + "<CurrentURI>x&amp;y</CurrentURI><CurrentURIMetaData>&lt;meta/&gt;</CurrentURIMetaData>", ""},
		soapExchange{"AddURIToQueue", instanceArg + "<EnqueuedURI>x</EnqueuedURI><EnqueuedURIMetaData>m</EnqueuedURIMetaData><DesiredFirstTrackNumberEnqueued>2</DesiredFirstTrackNumberEnqueued><EnqueueAsNext>1</EnqueueAsNext>", "<FirstTrackNumberEnqueued>2</FirstTrackNumberEnqueued>"},
		soapExchange{"RemoveTrackFromQueue", instanceArg + "<ObjectID>Q:0/3</ObjectID><UpdateID>0</UpdateID>", ""},
		soapExchange{"Seek", instanceArg + "<Unit>TRACK_NR</Unit><Target>5</Target>", ""},
		soapExchange{"GetPositionInfo", instanceArg, `<Track>5</Track><TrackURI>x-sonos-spotify:foo</TrackURI><TrackMetaData>&lt;DIDL-Lite/&gt;</TrackMetaData><TrackDuration>0:03:21</TrackDuration><RelTime>0:00:10</RelTime>`},
		soapExchange{"GetTransportInfo", instanceArg, `<CurrentTransportState>PLAYING</CurrentTransportState><CurrentTransportStatus>OK</CurrentTransportStatus><CurrentSpeed>1</CurrentSpeed>`},
	)
	ctx := t.Context()
	if err := c.SetAVTransportURI(ctx, "x&y", "<meta/>"); err != nil {
		t.Fatal(err)
	}
	if first, err := c.AddURIToQueue(ctx, "x", "m", 2, true); err != nil || first != 2 {
		t.Fatalf("first %d, err %v", first, err)
	}
	if err := c.RemoveQueuePosition(ctx, 3); err != nil {
		t.Fatal(err)
	}
	if err := c.seek(ctx, "TRACK_NR", "5"); err != nil {
		t.Fatal(err)
	}
	if pos, err := c.GetPositionInfo(ctx); err != nil || pos != (PositionInfo{"5", "x-sonos-spotify:foo", "<DIDL-Lite/>", "0:03:21", "0:00:10"}) {
		t.Fatalf("position %+v, err %v", pos, err)
	}
	if info, err := c.GetTransportInfo(ctx); err != nil || info != (TransportInfo{"PLAYING", "OK", "1"}) {
		t.Fatalf("transport %+v, err %v", info, err)
	}
}

func TestTransportRejectedTransition(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		action, code     string
		restart, wantErr bool
	}{
		{"Previous", "711", true, false},
		{"Previous", "701", true, false},
		{"Previous", "710", false, true},
		{"Stop", "701", false, false},
		{"Stop", "711", false, true},
	} {
		t.Run(tc.action+"/"+tc.code, func(t *testing.T) {
			t.Parallel()
			calls := 0
			c := &Client{IP: "192.0.2.1", HTTP: &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				action := r.Header.Get("SOAPACTION")
				if calls == 1 && strings.Contains(action, "#"+tc.action) {
					return httpResponse(500, `<s:Fault><detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>`+tc.code+`</errorCode><errorDescription>err</errorDescription></UPnPError></detail></s:Fault>`), nil
				}
				body, _ := ioReadAllLimit(r.Body, 1<<20)
				if !tc.restart || calls != 2 || !strings.Contains(action, "#Seek") || !strings.Contains(string(body), instanceArg+"<Unit>REL_TIME</Unit><Target>0:00:00</Target>") {
					t.Fatalf("unexpected %s: %s", action, body)
				}
				return httpResponse(200, ""), nil
			})}}
			call := c.PreviousOrRestart
			if tc.action == "Stop" {
				call = c.StopOrNoop
			}
			err := call(t.Context())
			if (err != nil) != tc.wantErr || (calls == 2) != tc.restart {
				t.Fatalf("%d calls, error %v", calls, err)
			}
		})
	}
}
