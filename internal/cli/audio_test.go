package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestAudio(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ args, request, plain, tsv, json string }{
		{"volume get", "Den GetVolume", "13", "volume\t13", `{"coordinatorIP":"192.0.2.1","speakerIP":"192.0.2.2","volume":13}`},
		{"volume set 100", "Den SetVolume 100", "", "", `{"action":"volume.set","coordinatorIP":"192.0.2.1","ok":true,"speakerIP":"192.0.2.2","volume":100}`},
		{"mute get", "Den GetMute", "false", "mute\tfalse", `{"coordinatorIP":"192.0.2.1","mute":false,"speakerIP":"192.0.2.2"}`},
		{"mute ON", "Den SetMute 1", "", "", `{"action":"mute.on","coordinatorIP":"192.0.2.1","mute":true,"ok":true,"speakerIP":"192.0.2.2"}`},
		{"mute off", "Den SetMute 0", "", "", `{"action":"mute.off","coordinatorIP":"192.0.2.1","mute":false,"ok":true,"speakerIP":"192.0.2.2"}`},
		{"mute toggle", "Den GetMute,Den SetMute 1", "", "", `{"action":"mute.toggle","coordinatorIP":"192.0.2.1","mute":true,"ok":true,"speakerIP":"192.0.2.2"}`},
		{"group volume get", "Office GetGroupVolume", "13", "13", `{"volume":13}`},
		{"group volume set 25", "Office SnapshotGroupVolume,Office SetGroupVolume 25", "", "", `{"action":"group.volume.set","ok":true,"volume":25}`},
		{"group mute get", "Office GetGroupMute", "false", "false", `{"mute":false}`},
		{"group mute on", "Office SetGroupMute 1", "", "", `{"action":"group.mute.on","mute":true,"ok":true}`},
		{"group mute off", "Office SetGroupMute 0", "", "", `{"action":"group.mute.off","mute":false,"ok":true}`},
		{"group mute toggle", "Office GetGroupMute,Office SetGroupMute 1", "", "", `{"action":"group.mute.toggle","mute":true,"ok":true}`},
		{"group mute set true", "Office SetGroupMute 1", "", "", `{"action":"group.mute.set","mute":true,"ok":true}`},
	} {
		t.Run(tc.args, func(t *testing.T) {
			t.Parallel()
			for format, want := range map[string]string{"plain": tc.plain, "tsv": tc.tsv, "json": tc.json} {
				h := newHousehold(t)
				out := h.must(t, append([]string{"--format", format, "--ip", h.den.ip}, strings.Fields(tc.args)...)...)
				if format == "json" {
					var buf bytes.Buffer
					if err := json.Indent(&buf, []byte(tc.json), "", "  "); err != nil {
						t.Fatal(err)
					}
					want = buf.String()
				}
				if want != "" {
					want += "\n"
				}
				if out != want {
					t.Errorf("%s got %q want %q", format, out, want)
				}
				h.expect(t, append([]string{"Den GetZoneGroupState"}, strings.Split(tc.request, ",")...)...)
			}
		})
	}
}

func TestInvalidAudioArgumentsFailBeforeNetwork(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	for _, args := range []string{"volume set 101", "volume set -- -1", "volume set nope", "group volume set 200", "group volume set -- -1", "group volume set abc"} {
		for _, target := range [][]string{{"--name", "Den"}, {"--ip", h.den.ip}} {
			h.fails(t, "volume must be an integer from 0 to 100", append(target, strings.Fields(args)...)...)
		}
	}
	h.fails(t, "expected on|off|toggle|get", "mute", "bogus", "--name", "Den")
	h.fails(t, "invalid value: bogus", "group", "mute", "set", "bogus", "--name", "Den")
	h.expect(t)
}

func TestRoomAudioReadback(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	h.must(t, "volume", "set", "--name", "De", "25")
	h.must(t, "mute", "on", "--name", "De")
	if got := h.must(t, "volume", "get", "--name", "Den"); got != "25\n" {
		t.Fatal(got)
	}
	if got := h.must(t, "mute", "get", "--name", "Den"); got != "true\n" {
		t.Fatal(got)
	}
	if h.office.volume != 13 || h.office.mute {
		t.Fatal("member controls changed coordinator")
	}
}
