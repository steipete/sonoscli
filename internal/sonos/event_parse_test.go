package sonos

import (
	"html"
	"maps"
	"os"
	"strings"
	"testing"
)

func TestParseEventTrackMetadata(t *testing.T) {
	t.Parallel()
	payload, err := os.ReadFile("testdata/last_change_track.xml")
	if err != nil {
		t.Fatal(err)
	}
	wrapper, inner, _ := strings.Cut(string(payload), "<LastChange>")
	inner, end, _ := strings.Cut(inner, "</LastChange>")
	doubleEscaped := wrapper + "<LastChange>" + html.EscapeString(inner) + "</LastChange>" + end
	for _, input := range []string{string(payload), doubleEscaped} {
		vars, err := ParseEvent([]byte(input))
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]string{
			"transport_state":        "PLAYING",
			"current_track_uri":      "x-sonos-spotify:spotify:track:abc?sid=9&flags=0&sn=4",
			"current_track_duration": "0:05:09",
			"sleep_timer_generation": "0",
		}
		for name, value := range want {
			if vars[name] != value {
				t.Errorf("%s = %q, want %q", name, vars[name], value)
			}
		}
		item, ok := ParseNowPlaying(vars["current_track_meta_data"])
		if !ok || item.Title != "I'm Testing" || item.Artist != "Example Artist" || item.Album != "Example Album" || item.URI != "x-sonos-spotify:spotify:track:abc?sid=9&flags=0" {
			t.Errorf("parsed track = %+v, ok = %v", item, ok)
		}
	}
}

func TestParseEventPartialLastChange(t *testing.T) {
	t.Parallel()
	for _, ending := range []string{
		"",
		`<Volume val="42">`,
		`<CurrentTrackURI val="malformed&uri"/></InstanceID></Event>`,
	} {
		inner := `<Event><InstanceID val="0"><TransportState val="PLAYING"/>` + ending
		payload := "<propertyset><property><LastChange>" + html.EscapeString(inner) + "</LastChange></property></propertyset>"
		vars, err := ParseEvent([]byte(payload))
		if err == nil || vars["transport_state"] != "PLAYING" || strings.HasPrefix(ending, "<Volume") && vars["volume"] != "42" {
			t.Errorf("ParseEvent = %v, %v; want partial vars and an error", vars, err)
		}
	}
}

func TestParseEventVariables(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		inner string
		want  map[string]string
	}{
		{`<InstanceID val="0"><TransportState val="PLAYING"/><CurrentTrackURI val="x-sonos-spotify:spotify%3atrack%3aabc"/></InstanceID>`, map[string]string{"transport_state": "PLAYING", "current_track_uri": "x-sonos-spotify:spotify%3atrack%3aabc"}},
		{`<InstanceID val="0"><Volume channel="Master" val="12"/><Mute channel="Master" val="0"/></InstanceID>`, map[string]string{"volume_master": "12", "mute_master": "0"}},
		{`<QueueID val="0"><UpdateID VAL="15"/></QueueID>`, map[string]string{"update_id": "15"}},
	} {
		payload := `<e:propertyset xmlns:e="urn:schemas-upnp-org:event-1-0"><e:property><LastChange>` + html.EscapeString("<Event>"+tc.inner+"</Event>") + `</LastChange></e:property></e:propertyset>`
		got, err := ParseEvent([]byte(payload))
		if err != nil || !maps.Equal(got, tc.want) {
			t.Errorf("ParseEvent = %v, %v, want %v", got, err, tc.want)
		}
	}
}

func TestParseEventWithoutLastChange(t *testing.T) {
	t.Parallel()
	for _, inner := range []string{"", "not XML"} {
		if got, err := ParseEvent([]byte("<propertyset><property><LastChange>" + inner + "</LastChange></property></propertyset>")); err == nil {
			t.Errorf("LastChange %q = %v, want an error", inner, got)
		}
	}
	got, err := ParseEvent([]byte(`<propertyset><property><ZoneGroupState/></property></propertyset>`))
	if err != nil || len(got) != 0 {
		t.Fatalf("ParseEvent = %v, %v", got, err)
	}
}
