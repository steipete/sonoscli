package cli

import (
	"cmp"
	"fmt"
	"maps"
	"slices"

	"github.com/steipete/sonoscli/internal/scenes"
	"github.com/steipete/sonoscli/internal/sonos"
)

type sceneGroupChange struct {
	room     sonos.Member
	joinUUID string // Empty for a leave.
}

type sceneLevelChange struct {
	ip     string
	device scenes.SceneDevice
}

// sceneApplyPlan is executed in field order.
type sceneApplyPlan struct {
	leaves []sceneGroupChange
	levels []sceneLevelChange
	joins  []sceneGroupChange
}

type sceneLiveRoom struct {
	sonos.Member
	coordinatorUUID   string
	hasGroupmates     bool
	hasUnsavedMembers bool
}

func planSceneApply(scene scenes.Scene, top sonos.Topology, onlyUUID string) (sceneApplyPlan, error) {
	savedGroups := make(map[string]scenes.SceneGroup)
	for _, group := range scene.Groups {
		for _, uuid := range group.MemberUUIDs {
			savedGroups[uuid] = group
		}
		if group.CoordinatorUUID != "" {
			savedGroups[group.CoordinatorUUID] = group
		}
	}
	rooms := sceneLiveRooms(top, savedGroups)

	levels, err := sceneLevels(scene, rooms, savedGroups, onlyUUID)
	if err != nil {
		return sceneApplyPlan{}, err
	}
	plan := sceneApplyPlan{levels: levels}
	for _, uuid := range slices.Sorted(maps.Keys(rooms)) {
		if onlyUUID != "" && uuid != onlyUUID {
			continue
		}
		room := rooms[uuid]
		target, split := sceneGroupTarget(room, rooms, savedGroups, onlyUUID != "")
		if !split && (target == "" || target == room.coordinatorUUID) {
			continue
		}
		// A moving coordinator leaves first so its former group keeps playing.
		if target == uuid || (room.coordinatorUUID == uuid && room.hasGroupmates) {
			plan.leaves = append(plan.leaves, sceneGroupChange{room: room.Member})
		}
		if target != uuid {
			plan.joins = append(plan.joins, sceneGroupChange{room: room.Member, joinUUID: target})
		}
	}
	return plan, nil
}

func sceneGroupTarget(room sceneLiveRoom, rooms map[string]sceneLiveRoom, savedGroups map[string]scenes.SceneGroup, only bool) (target string, split bool) {
	group, saved := savedGroups[room.UUID]
	if only {
		if !saved {
			return "", false
		}
		if group.CoordinatorUUID == room.UUID {
			standalone := !slices.ContainsFunc(group.MemberUUIDs, func(uuid string) bool {
				return uuid != "" && uuid != room.UUID
			})
			if standalone && !room.hasGroupmates {
				return "", false
			}
			return room.UUID, standalone
		}
		return rooms[group.CoordinatorUUID].coordinatorUUID, false
	}

	if saved {
		if _, live := rooms[group.CoordinatorUUID]; live {
			return group.CoordinatorUUID, false
		}
		// Saved followers will move on their own. Split a coordinator only if unsaved rooms would stay with it.
		return room.UUID, room.hasUnsavedMembers
	}
	if _, live := rooms[room.coordinatorUUID]; live && savedGroups[room.coordinatorUUID].CoordinatorUUID == room.coordinatorUUID {
		return room.UUID, false
	}
	return "", false
}

func sceneLiveRooms(top sonos.Topology, savedGroups map[string]scenes.SceneGroup) map[string]sceneLiveRoom {
	rooms := make(map[string]sceneLiveRoom)
	for _, member := range top.ByIP {
		if member.IsVisible && member.UUID != "" {
			rooms[member.UUID] = sceneLiveRoom{Member: member, coordinatorUUID: member.UUID}
		}
	}
	for _, group := range top.Groups {
		visible, hasUnsavedMembers := groupMembership(group, savedGroups)
		for _, member := range group.Members {
			if member.IsVisible && member.UUID != "" {
				rooms[member.UUID] = sceneLiveRoom{
					Member:            member,
					coordinatorUUID:   group.Coordinator.UUID,
					hasGroupmates:     visible > 1,
					hasUnsavedMembers: hasUnsavedMembers,
				}
			}
		}
	}
	return rooms
}

func sceneLevels(scene scenes.Scene, rooms map[string]sceneLiveRoom, savedGroups map[string]scenes.SceneGroup, onlyUUID string) ([]sceneLevelChange, error) {
	var levels []sceneLevelChange
	_, onlyInScene := savedGroups[onlyUUID]
	for _, device := range scene.Devices {
		_, saved := savedGroups[device.UUID]
		if onlyUUID != "" {
			saved = device.UUID == onlyUUID
			onlyInScene = onlyInScene || saved
		}
		if room, live := rooms[device.UUID]; saved && live {
			levels = append(levels, sceneLevelChange{ip: room.IP, device: device})
		}
	}
	if onlyUUID != "" && !onlyInScene {
		name := cmp.Or(rooms[onlyUUID].Name, onlyUUID)
		return nil, fmt.Errorf("room %q is not part of scene %q", name, scene.Name)
	}

	return levels, nil
}

func groupMembership(group sonos.Group, savedGroups map[string]scenes.SceneGroup) (int, bool) {
	visible := 0
	hasUnsavedMembers := false
	for _, member := range group.Members {
		if member.IsVisible && member.UUID != "" {
			visible++
			if _, saved := savedGroups[member.UUID]; !saved {
				hasUnsavedMembers = true
			}
		}
	}

	return visible, hasUnsavedMembers
}
