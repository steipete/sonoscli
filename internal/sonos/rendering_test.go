package sonos

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestRenderingVolumeAndMute(t *testing.T) {
	t.Parallel()
	const master = instanceArg + "<Channel>Master</Channel>"
	for _, tc := range []struct {
		name, path, urn string
		calls           []soapExchange
		getVolume       func(*Client, context.Context) (int, error)
		setVolume       func(*Client, context.Context, int) error
		getMute         func(*Client, context.Context) (bool, error)
		setMute         func(*Client, context.Context, bool) error
		muted           bool
	}{
		{"room", controlRenderingControl, urnRenderingControl, []soapExchange{
			{"GetVolume", master, "<CurrentVolume>25</CurrentVolume>"},
			{"SetVolume", master + "<DesiredVolume>100</DesiredVolume>", ""},
			{"GetMute", master, "<CurrentMute>1</CurrentMute>"},
			{"SetMute", master + "<DesiredMute>1</DesiredMute>", ""},
		}, (*Client).GetVolume, (*Client).SetVolume, (*Client).GetMute, (*Client).SetMute, true},
		{"group", controlGroupRendering, urnGroupRenderingControl, []soapExchange{
			{"GetGroupVolume", instanceArg, "<CurrentVolume>25</CurrentVolume>"},
			{"SnapshotGroupVolume", instanceArg, ""},
			{"SetGroupVolume", instanceArg + "<DesiredVolume>100</DesiredVolume>", ""},
			{"GetGroupMute", instanceArg, "<CurrentMute>0</CurrentMute>"},
			{"SetGroupMute", instanceArg + "<DesiredMute>1</DesiredMute>", ""},
		}, (*Client).GetGroupVolume, (*Client).SetGroupVolume, (*Client).GetGroupMute, (*Client).SetGroupMute, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := speakerWithSOAP(t, tc.path, tc.urn, tc.calls...)
			ctx := t.Context()
			if v, err := tc.getVolume(c, ctx); err != nil || v != 25 {
				t.Fatalf("volume=%d, err=%v", v, err)
			}
			if err := tc.setVolume(c, ctx, 101); err != nil {
				t.Fatal(err)
			}
			if muted, err := tc.getMute(c, ctx); err != nil || muted != tc.muted {
				t.Fatalf("mute=%t, err=%v", muted, err)
			}
			if err := tc.setMute(c, ctx, true); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestGetVolume_InvalidResponse(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		xml  string
	}{
		{name: "missing"},
		{name: "malformed", xml: "<CurrentVolume>loud</CurrentVolume>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client := &Client{IP: "127.0.0.1", HTTP: &http.Client{
				Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
					return httpResponse(http.StatusOK, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><GetVolumeResponse>`+tc.xml+`</GetVolumeResponse></s:Body></s:Envelope>`), nil
				}),
			}}
			if volume, err := client.GetVolume(t.Context()); err == nil || !strings.Contains(err.Error(), "CurrentVolume") {
				t.Fatalf("GetVolume: got %d, %v, want a CurrentVolume error", volume, err)
			}
		})
	}
}

func TestGetMute_MissingCurrentMute(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		action string
		get    func(*Client, context.Context) (bool, error)
	}{
		{action: "GetMute", get: (*Client).GetMute},
		{action: "GetGroupMute", get: (*Client).GetGroupMute},
	} {
		for _, body := range []string{"", "<CurrentMute/>"} {
			name := tc.action + "/omitted"
			if body != "" {
				name = tc.action + "/empty"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				client := &Client{IP: "127.0.0.1", HTTP: &http.Client{
					Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
						tag := tc.action + "Response"
						return httpResponse(http.StatusOK, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><`+tag+`>`+body+`</`+tag+`></s:Body></s:Envelope>`), nil
					}),
				}}
				if mute, err := tc.get(client, t.Context()); err == nil || !strings.Contains(err.Error(), "CurrentMute") {
					t.Fatalf("%s: got %t, %v, want a CurrentMute error", tc.action, mute, err)
				}
			})
		}
	}
}
