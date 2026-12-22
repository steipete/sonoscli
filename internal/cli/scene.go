package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/scenes"
	"github.com/steipete/sonoscli/internal/sonos"
)

func newSceneCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "scene",
		Short: "Save and apply presets (grouping + volumes)",
		Long:  "Scenes capture grouping plus per-room volume/mute, and can be applied later to restore that state.",
	}
	cmd.AddCommand(newSceneListCmd(a))
	cmd.AddCommand(newSceneSaveCmd(a))
	cmd.AddCommand(newSceneApplyCmd(a))
	cmd.AddCommand(newSceneDeleteCmd(a))
	return cmd
}

func newSceneListCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List saved scenes",
		RunE: func(cmd *cobra.Command, args []string) error {
			store := scenes.NewStore(a.configDir)
			metas, err := store.List()
			if err != nil {
				return err
			}
			if a.isJSON() {
				return writeJSON(cmd, metas)
			}
			rows := make([][]string, 0, len(metas))
			for _, m := range metas {
				created := ""
				if !m.CreatedAt.IsZero() {
					created = m.CreatedAt.Format(time.RFC3339)
				}
				rows = append(rows, []string{m.Name, created})
			}
			return a.writeTable(cmd, []string{"NAME", "CREATED"}, rows)
		},
	}
}

func newSceneSaveCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "save <name>",
		Short: "Save a scene from current state",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := strings.TrimSpace(args[0])
			if name == "" {
				return errors.New("scene name is required")
			}

			store := scenes.NewStore(a.configDir)
			top, err := a.topology(cmd.Context())
			if err != nil {
				return err
			}

			scene := scenes.Scene{
				Name:      name,
				CreatedAt: time.Now().UTC(),
			}

			scene.Groups = sceneGroups(top)
			scene.Devices, err = a.sceneDevices(cmd.Context(), top)
			if err != nil {
				return err
			}
			if err := store.Put(scene); err != nil {
				return err
			}
			return a.writeOK(cmd, "scene.save", map[string]any{"name": scene.Name})
		},
	}
	return cmd
}

func newSceneApplyCmd(a *app) *cobra.Command {
	var only string

	cmd := &cobra.Command{
		Use:   "apply <name>",
		Short: "Apply a scene",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := strings.TrimSpace(args[0])
			if name == "" {
				return errors.New("scene name is required")
			}

			store := scenes.NewStore(a.configDir)
			scene, ok, err := store.Get(name)
			if err != nil {
				return err
			}
			if !ok {
				return errors.New("scene not found: " + name)
			}

			top, err := a.topology(cmd.Context())
			if err != nil {
				return err
			}

			onlyName := strings.TrimSpace(only)
			onlyUUID, err := sceneRoom(top, onlyName)
			if err != nil {
				return err
			}
			plan, err := planSceneApply(scene, top, onlyUUID)
			if err != nil {
				return err
			}
			if err := a.applyScene(cmd.Context(), plan); err != nil {
				return err
			}
			return a.writeOK(cmd, "scene.apply", map[string]any{"name": scene.Name, "only": onlyName})
		},
	}

	cmd.Flags().StringVar(&only, "only", "", "Apply grouping, volume, and mute to a single saved room")
	return cmd
}

func (a *app) regroupSceneRooms(ctx context.Context, changes []sceneGroupChange) error {
	for _, change := range changes {
		c := a.newClient(change.room.IP, a.flags.Timeout)
		if change.joinUUID == "" {
			if err := c.LeaveGroup(ctx); err != nil {
				return fmt.Errorf("leave group for %s: %w", change.room.Name, err)
			}
		} else if err := c.JoinGroup(ctx, change.joinUUID); err != nil {
			return fmt.Errorf("join group for %s: %w", change.room.Name, err)
		}
	}
	return nil
}

// restoreSceneLevels never lets a room play louder than both its current and its
// saved state: mute before raising the volume, lower the volume before unmuting.
func restoreSceneLevels(ctx context.Context, c *sonos.Client, device scenes.SceneDevice) error {
	setMute := func() error {
		if err := c.SetMute(ctx, device.Mute); err != nil {
			return fmt.Errorf("set mute for %s: %w", device.Name, err)
		}
		return nil
	}
	if device.Mute {
		if err := setMute(); err != nil {
			return err
		}
	}
	if err := c.SetVolume(ctx, device.Volume); err != nil {
		return fmt.Errorf("set volume for %s: %w", device.Name, err)
	}
	if !device.Mute {
		return setMute()
	}
	return nil
}

func newSceneDeleteCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "delete <name>",
		Short: "Delete a saved scene",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store := scenes.NewStore(a.configDir)
			if err := store.Delete(args[0]); err != nil {
				return err
			}
			return a.writeOK(cmd, "scene.delete", map[string]any{"name": args[0]})
		},
	}
}

func sceneGroups(top sonos.Topology) []scenes.SceneGroup {
	var groups []scenes.SceneGroup

	for _, g := range top.Groups {
		coord := g.Coordinator
		memberUUIDs := make([]string, 0, len(g.Members))
		for _, m := range g.Members {
			// Scenes are intended to manage "rooms" (visible zones), not bonded
			// satellites/subs or other invisible devices.
			if m.IsVisible && m.UUID != "" {
				memberUUIDs = append(memberUUIDs, m.UUID)
			}
		}
		if len(memberUUIDs) == 0 {
			continue // an unbonded sub or satellite is not a room
		}
		slices.Sort(memberUUIDs)
		groups = append(groups, scenes.SceneGroup{
			ID:              g.ID,
			CoordinatorUUID: coord.UUID,
			CoordinatorName: coord.Name,
			MemberUUIDs:     memberUUIDs,
		})
	}

	return groups
}

func (a *app) sceneDevices(ctx context.Context, top sonos.Topology) ([]scenes.SceneDevice, error) {
	var devices []scenes.SceneDevice
	seen := map[string]bool{}
	for _, g := range top.Groups {
		for _, m := range g.Members {
			if !m.IsVisible || m.UUID == "" || seen[m.UUID] {
				continue
			}
			seen[m.UUID] = true
			c := a.newClient(m.IP, a.flags.Timeout)
			vol, err := c.GetVolume(ctx)
			if err != nil {
				return nil, fmt.Errorf("get volume for %s: %w", m.Name, err)
			}
			mute, err := c.GetMute(ctx)
			if err != nil {
				return nil, fmt.Errorf("get mute for %s: %w", m.Name, err)
			}
			devices = append(devices, scenes.SceneDevice{
				UUID:   m.UUID,
				Name:   m.Name,
				IP:     m.IP,
				Volume: vol,
				Mute:   mute,
			})
		}
	}
	slices.SortFunc(devices, func(a, b scenes.SceneDevice) int { return cmp.Compare(a.UUID, b.UUID) })

	return devices, nil
}

func sceneRoom(top sonos.Topology, onlyName string) (string, error) {
	if onlyName == "" {
		return "", nil
	}
	mem, err := top.FindRoom(onlyName)
	if err != nil {
		return "", fmt.Errorf("--only: %w", err)
	}
	if mem.UUID == "" {
		return "", errors.New("speaker not found for --only: " + onlyName)
	}
	if !mem.IsVisible {
		return "", fmt.Errorf("--only %q is a bonded or hidden speaker, not a room", onlyName)
	}
	return mem.UUID, nil
}

func (a *app) applyScene(ctx context.Context, plan sceneApplyPlan) error {
	if err := a.regroupSceneRooms(ctx, plan.leaves); err != nil {
		return err
	}
	// Rooms keep their own volume and mute when they join, so set both before
	// a loud room can start playing with its new group.
	for _, change := range plan.levels {
		if err := restoreSceneLevels(ctx, a.newClient(change.ip, a.flags.Timeout), change.device); err != nil {
			return err
		}
	}

	return a.regroupSceneRooms(ctx, plan.joins)
}
