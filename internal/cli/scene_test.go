package cli

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/steipete/sonoscli/internal/scenes"
)

func TestSceneSaveApply(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	h.discoverTopology = noDiscovery(t)
	h.office.volume = 0
	h.den.mute = true
	// An unbonded sub is its own group in the live topology but is not a room.
	h.kitchen.hidden = true
	h.must(t, "scene", "save", "Work", "--ip", h.den.ip)
	store := scenes.NewStore(h.configDir)
	sc, ok, err := store.Get("Work")
	if err != nil || !ok || len(sc.Groups) != 1 || len(sc.Devices) != 2 || sc.Devices[0].Volume != 0 || !sc.Devices[1].Mute || !slices.Equal(sc.Groups[0].MemberUUIDs, []string{h.office.uuid, h.den.uuid}) {
		t.Fatalf("saved %+v: %v", sc, err)
	}
	h.office.coordinator, h.den.coordinator = h.den.uuid, h.den.uuid
	h.office.volume, h.den.mute = 60, false
	h.requests = nil
	h.must(t, "scene", "apply", "Work", "--ip", h.office.ip)
	h.expect(t, "Office GetZoneGroupState", "Office BecomeCoordinatorOfStandaloneGroup", "Den BecomeCoordinatorOfStandaloneGroup", "Office SetVolume 0", "Office SetMute 0", "Den SetMute 1", "Den SetVolume 13", "Den SetAVTransportURI x-rincon:RINCON_1")
	if h.office.volume != 0 || !h.den.mute || h.den.coordinator != h.office.uuid {
		t.Fatal("scene not restored")
	}
	h.requests = nil
	h.must(t, "scene", "apply", "Work", "--ip", h.den.ip)
	h.expect(t, "Den GetZoneGroupState", "Office SetVolume 0", "Office SetMute 0", "Den SetMute 1", "Den SetVolume 13")
	h.fails(t, "not found", "scene", "apply", "Work", "--ip", h.den.ip, "--only", "Kitchen")
	h.fails(t, "not a room", "scene", "apply", "Work", "--ip", h.den.ip, "--only", h.kitchen.ip)
	if got := h.must(t, "scene", "delete", "Work", "--format", "json"); !strings.Contains(got, `"action": "scene.delete"`) || !strings.Contains(got, `"name": "Work"`) {
		t.Fatal(got)
	}
	h.fails(t, "scene not found: Work", "scene", "apply", "Work")
}

func TestSceneApplyFollowsRoomsToNewAddresses(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	h.den.volume, h.kitchen.volume = 10, 20
	h.must(t, "scene", "save", "Work")
	// DHCP can give a room's old address to another speaker.
	h.den.ip, h.kitchen.ip = h.kitchen.ip, h.den.ip
	h.den.volume, h.kitchen.volume = 60, 70
	h.must(t, "scene", "apply", "Work")
	if h.den.volume != 10 || h.kitchen.volume != 20 {
		t.Fatalf("Den %d, Kitchen %d: %v", h.den.volume, h.kitchen.volume, h.requests)
	}
}

func TestSceneApplyOnly(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	h.kitchen.hidden = true
	h.must(t, "scene", "save", "Work")
	h.kitchen.hidden = false
	h.fails(t, `room "Kitchen" is not part of scene "Work"`, "scene", "apply", "Work", "--only", "Kitchen")
	for _, joined := range []bool{true, false} {
		h.requests = nil
		want := []string{"Office GetZoneGroupState", "Den SetVolume 13", "Den SetMute 0"}
		if !joined {
			h.den.coordinator = h.den.uuid
			want = append(want, "Den SetAVTransportURI x-rincon:RINCON_1")
		}
		h.must(t, "scene", "apply", "Work", "--only", "Den")
		h.expect(t, want...)
	}
	h.den.coordinator = h.den.uuid
	h.must(t, "scene", "save", "Solo")
	h.den.coordinator = h.office.uuid
	for _, leave := range []bool{true, false} {
		h.requests = nil
		want := []string{"Office GetZoneGroupState"}
		if leave {
			want = append(want, "Den BecomeCoordinatorOfStandaloneGroup")
		}
		h.must(t, "scene", "apply", "Solo", "--only", "Den")
		h.expect(t, append(want, "Den SetVolume 13", "Den SetMute 0")...)
	}
}

func TestSceneFailures(t *testing.T) {
	t.Parallel()
	for action, want := range map[string]string{
		"GetVolume":                          "get volume for Office",
		"GetMute":                            "get mute for Office",
		"SetMute":                            "set mute for Office",
		"SetVolume":                          "set volume for Office",
		"BecomeCoordinatorOfStandaloneGroup": "leave group for Office",
		"SetAVTransportURI":                  "join group for Den",
	} {
		t.Run(action, func(t *testing.T) {
			t.Parallel()
			h := newHousehold(t)
			h.must(t, "scene", "save", "Work")
			h.office.coordinator, h.den.coordinator = h.den.uuid, h.den.uuid
			if strings.HasPrefix(action, "Get") {
				h.office.volume = 0
				h.override[action] = func(*http.Request, string) (*http.Response, error) { return soap(action, ""), nil }
				h.fails(t, want, "scene", "save", "Work")
				sc, ok, err := scenes.NewStore(h.configDir).Get("Work")
				if err != nil || !ok || sc.Devices[0].Volume != 13 {
					t.Fatalf("overwrote scene: %+v %v", sc, err)
				}
				return
			}
			h.reject(action)
			h.fails(t, want, "scene", "apply", "Work")
		})
	}
}
