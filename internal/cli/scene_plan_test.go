package cli

import (
	"slices"
	"testing"

	"github.com/steipete/sonoscli/internal/scenes"
	"github.com/steipete/sonoscli/internal/sonos"
)

func TestPlanSceneApply(t *testing.T) {
	t.Parallel()
	member := func(uuid string) sonos.Member {
		return sonos.Member{UUID: uuid, Name: uuid, IsVisible: uuid != "Hidden"}
	}
	group := func(coordinator string, followers ...string) sonos.Group {
		lead := member(coordinator)
		lead.IsCoordinator = true
		g := sonos.Group{Coordinator: lead, Members: []sonos.Member{lead}}
		for _, uuid := range followers {
			g.Members = append(g.Members, member(uuid))
		}
		return g
	}
	saved := func(coordinator string, followers ...string) scenes.SceneGroup {
		return scenes.SceneGroup{
			CoordinatorUUID: coordinator,
			MemberUUIDs:     append([]string{coordinator}, followers...),
		}
	}
	tests := []struct {
		name      string
		saved     []scenes.SceneGroup
		live      []sonos.Group
		ungrouped []string
		only      string
		want      []string
		wantErr   string
	}{
		{
			name:  "matching scene ignores invisible members and unrelated groups",
			saved: []scenes.SceneGroup{saved("A", "B"), saved("C")},
			live:  []sonos.Group{group("A", "B", "Hidden"), group("C"), group("D", "E")},
		},
		{
			name:  "swapped coordinator",
			saved: []scenes.SceneGroup{saved("A", "B", "C")},
			live:  []sonos.Group{group("B", "A", "C")},
			want:  []string{"leave A", "leave B", "join B to A", "join C to A"},
		},
		{
			name:  "kept coordinator with an extra room and a room with a missing coordinator",
			saved: []scenes.SceneGroup{saved("A", "B"), saved("Missing", "D")},
			live:  []sonos.Group{group("A", "B", "C", "D")},
			want:  []string{"leave C", "leave D"},
		},
		{
			name:  "ordinary member moves directly between saved groups",
			saved: []scenes.SceneGroup{saved("A", "B"), saved("C")},
			live:  []sonos.Group{group("A"), group("C", "B")},
			want:  []string{"join B to A"},
		},
		{
			name:  "joining coordinator leaves its former group first",
			saved: []scenes.SceneGroup{saved("A", "B")},
			live:  []sonos.Group{group("A"), group("B", "C", "D")},
			want:  []string{"leave B", "join B to A"},
		},
		{
			name:  "joining coordinator with invisible members only joins directly",
			saved: []scenes.SceneGroup{saved("A", "B", "Hidden", "Missing")},
			live:  []sonos.Group{group("A"), group("B", "Hidden")},
			want:  []string{"join B to A"},
		},
		{
			name:      "room with no group entry is standalone",
			saved:     []scenes.SceneGroup{saved("A", "B")},
			ungrouped: []string{"A", "B"},
			want:      []string{"join B to A"},
		},
		{
			name:  "members of missing coordinator end up standalone",
			saved: []scenes.SceneGroup{saved("Missing", "A", "B", "C")},
			live:  []sonos.Group{group("A", "B"), group("C", "D", "E")},
			want:  []string{"leave B", "leave C"},
		},
		{
			name:  "members of an invisible coordinator end up standalone",
			saved: []scenes.SceneGroup{saved("Hidden", "B", "C")},
			live:  []sonos.Group{group("Hidden", "B"), group("C")},
			want:  []string{"leave B"},
		},
		{
			name:  "repeated saved membership schedules each operation once",
			saved: []scenes.SceneGroup{saved("A", "B", "B")},
			live:  []sonos.Group{group("A"), group("B", "C")},
			want:  []string{"leave B", "join B to A"},
		},
		{
			name:  "only keeps a saved coordinator and its live group",
			saved: []scenes.SceneGroup{saved("A", "B")},
			live:  []sonos.Group{group("A", "C"), group("B")},
			only:  "A",
		},
		{
			name:  "only detaches a saved coordinator currently following another room",
			saved: []scenes.SceneGroup{saved("A", "B")},
			live:  []sonos.Group{group("C", "A", "B")},
			only:  "A",
			want:  []string{"leave A"},
		},
		{
			name:  "only detaches a saved standalone room currently coordinating",
			saved: []scenes.SceneGroup{saved("A")},
			live:  []sonos.Group{group("A", "B")},
			only:  "A",
			want:  []string{"leave A"},
		},
		{
			name:  "only detaches a saved standalone room currently following",
			saved: []scenes.SceneGroup{saved("A")},
			live:  []sonos.Group{group("B", "A")},
			only:  "A",
			want:  []string{"leave A"},
		},
		{
			name:  "only keeps a standalone room grouped with invisible rooms only",
			saved: []scenes.SceneGroup{saved("A")},
			live:  []sonos.Group{group("A", "Hidden")},
			only:  "A",
		},
		{
			name:  "only keeps a saved member already in the same live group as its saved coordinator",
			saved: []scenes.SceneGroup{saved("A", "B")},
			live:  []sonos.Group{group("C", "A", "B")},
			only:  "B",
		},
		{
			name:  "only joins the live coordinator when the saved coordinator follows someone else",
			saved: []scenes.SceneGroup{saved("A", "B")},
			live:  []sonos.Group{group("C", "A"), group("D", "B")},
			only:  "B",
			want:  []string{"join B to C"},
		},
		{
			name:  "only leaves before joining when the target room leads a group",
			saved: []scenes.SceneGroup{saved("A", "B")},
			live:  []sonos.Group{group("C", "A"), group("B", "D")},
			only:  "B",
			want:  []string{"leave B", "join B to C"},
		},
		{
			name:  "only keeps current group when saved coordinator is missing",
			saved: []scenes.SceneGroup{saved("Missing", "B")},
			live:  []sonos.Group{group("C", "B")},
			only:  "B",
		},
		{
			name:  "only keeps current group when saved coordinator is invisible",
			saved: []scenes.SceneGroup{saved("Hidden", "B")},
			live:  []sonos.Group{group("Hidden"), group("C", "B")},
			only:  "B",
		},
		{
			name:  "only ignores an invisible room in the scene",
			saved: []scenes.SceneGroup{saved("A", "Hidden")},
			live:  []sonos.Group{group("A"), group("B", "Hidden")},
			only:  "Hidden",
		},
		{
			name:    "only rejects a room outside the scene",
			saved:   []scenes.SceneGroup{saved("A")},
			live:    []sonos.Group{group("A", "B")},
			only:    "B",
			wantErr: `room "B" is not part of scene "Work"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			top := sonos.Topology{Groups: tt.live, ByIP: make(map[string]sonos.Member)}
			for _, uuid := range tt.ungrouped {
				top.ByIP[uuid] = member(uuid)
			}
			plan, err := planSceneApply(scenes.Scene{Name: "Work", Groups: tt.saved}, top, tt.only)
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("error = %v, want %q", err, tt.wantErr)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, change := range slices.Concat(plan.leaves, plan.joins) {
				if change.joinUUID == "" {
					got = append(got, "leave "+change.room.UUID)
				} else {
					got = append(got, "join "+change.room.UUID+" to "+change.joinUUID)
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("group changes = %q, want %q", got, tt.want)
			}
		})
	}
}
