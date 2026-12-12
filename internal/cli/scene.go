package cli

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/scenes"
	"github.com/steipete/sonoscli/internal/sonos"
)

type sceneTopologyGetter interface {
	GetTopology(ctx context.Context) (sonos.Topology, error)
}

type sceneSpeakerClient interface {
	LeaveGroup(ctx context.Context) error
	JoinGroup(ctx context.Context, coordinatorUUID string) error
	GetVolume(ctx context.Context) (int, error)
	SetVolume(ctx context.Context, volume int) error
	GetMute(ctx context.Context) (bool, error)
	SetMute(ctx context.Context, mute bool) error
}

var newSceneStore = func() (scenes.Store, error) {
	return scenes.NewFileStore()
}

var newSceneTopologyGetter = func(ctx context.Context, timeout time.Duration) (sceneTopologyGetter, error) {
	devs, err := sonos.Discover(ctx, sonos.DiscoverOptions{Timeout: timeout})
	if err != nil {
		return nil, err
	}
	if len(devs) == 0 {
		return nil, errors.New("no speakers found")
	}
	return sonos.NewClient(devs[0].IP, timeout), nil
}

var newSceneSpeakerClient = func(ip string, timeout time.Duration) sceneSpeakerClient {
	return sonos.NewClient(ip, timeout)
}

func sceneTopologyClient(ctx context.Context, flags *rootFlags) (sceneTopologyGetter, error) {
	if strings.TrimSpace(flags.IP) != "" {
		return sonos.NewClient(strings.TrimSpace(flags.IP), flags.Timeout), nil
	}
	return newSceneTopologyGetter(ctx, flags.Timeout)
}

func newSceneCmd(flags *rootFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "scene",
		Short: "Save and apply presets (grouping + volumes)",
		Long:  "Scenes capture grouping plus per-room volume/mute, and can be applied later to restore that state.",
	}
	cmd.AddCommand(newSceneListCmd(flags))
	cmd.AddCommand(newSceneSaveCmd(flags))
	cmd.AddCommand(newSceneApplyCmd(flags))
	cmd.AddCommand(newSceneDeleteCmd(flags))
	return cmd
}

func newSceneListCmd(flags *rootFlags) *cobra.Command {
	return &cobra.Command{
		Use:          "list",
		Short:        "List saved scenes",
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := newSceneStore()
			if err != nil {
				return err
			}
			metas, err := store.List()
			if err != nil {
				return err
			}
			if isJSON(flags) {
				return writeJSON(cmd, metas)
			}
			if isTSV(flags) {
				for _, m := range metas {
					created := ""
					if !m.CreatedAt.IsZero() {
						created = m.CreatedAt.Format(time.RFC3339)
					}
					_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\n", m.Name, created)
				}
				return nil
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 2, 2, ' ', 0)
			_, _ = fmt.Fprintf(w, "NAME\tCREATED\n")
			for _, m := range metas {
				created := ""
				if !m.CreatedAt.IsZero() {
					created = m.CreatedAt.Format(time.RFC3339)
				}
				_, _ = fmt.Fprintf(w, "%s\t%s\n", m.Name, created)
			}
			return w.Flush()
		},
	}
}

func newSceneSaveCmd(flags *rootFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:          "save <name>",
		Short:        "Save a scene from current state",
		SilenceUsage: true,
		Args:         cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := strings.TrimSpace(args[0])
			if name == "" {
				return errors.New("scene name is required")
			}

			store, err := newSceneStore()
			if err != nil {
				return err
			}
			tg, err := sceneTopologyClient(cmd.Context(), flags)
			if err != nil {
				return err
			}
			top, err := tg.GetTopology(cmd.Context())
			if err != nil {
				return err
			}

			scene := scenes.Scene{
				Name:      name,
				CreatedAt: time.Now().UTC(),
			}

			// Group definition.
			for _, g := range top.Groups {
				coord := g.Coordinator
				memberUUIDs := make([]string, 0, len(g.Members))
				for _, m := range g.Members {
					// Scenes are intended to manage "rooms" (visible zones), not bonded
					// satellites/subs or other invisible devices.
					if !m.IsVisible {
						continue
					}
					if m.UUID != "" {
						memberUUIDs = append(memberUUIDs, m.UUID)
					}
				}
				if len(memberUUIDs) == 0 {
					continue // an unbonded sub or satellite is not a room
				}
				sort.Strings(memberUUIDs)
				scene.Groups = append(scene.Groups, scenes.SceneGroup{
					ID:              g.ID,
					CoordinatorUUID: coord.UUID,
					CoordinatorName: coord.Name,
					MemberUUIDs:     memberUUIDs,
				})
			}

			// Per-device volume/mute.
			seen := map[string]bool{}
			for _, g := range top.Groups {
				for _, m := range g.Members {
					if !m.IsVisible {
						continue
					}
					if m.UUID == "" || seen[m.UUID] {
						continue
					}
					seen[m.UUID] = true
					c := newSceneSpeakerClient(m.IP, flags.Timeout)
					vol, err := c.GetVolume(cmd.Context())
					if err != nil {
						return fmt.Errorf("get volume for %s: %w", m.Name, err)
					}
					mute, err := c.GetMute(cmd.Context())
					if err != nil {
						return fmt.Errorf("get mute for %s: %w", m.Name, err)
					}
					scene.Devices = append(scene.Devices, scenes.SceneDevice{
						UUID:   m.UUID,
						Name:   m.Name,
						IP:     m.IP,
						Volume: vol,
						Mute:   mute,
					})
				}
			}
			sort.Slice(scene.Devices, func(i, j int) bool { return scene.Devices[i].UUID < scene.Devices[j].UUID })

			if err := store.Put(scene); err != nil {
				return err
			}
			return writeOK(cmd, flags, "scene.save", map[string]any{"name": scene.Name})
		},
	}
	return cmd
}

func newSceneApplyCmd(flags *rootFlags) *cobra.Command {
	var only string

	cmd := &cobra.Command{
		Use:          "apply <name>",
		Short:        "Apply a scene",
		SilenceUsage: true,
		Args:         cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := strings.TrimSpace(args[0])
			if name == "" {
				return errors.New("scene name is required")
			}

			store, err := newSceneStore()
			if err != nil {
				return err
			}
			scene, ok, err := store.Get(name)
			if err != nil {
				return err
			}
			if !ok {
				return errors.New("scene not found: " + name)
			}

			tg, err := sceneTopologyClient(cmd.Context(), flags)
			if err != nil {
				return err
			}
			top, err := tg.GetTopology(cmd.Context())
			if err != nil {
				return err
			}

			onlyName := strings.TrimSpace(only)
			var onlyUUID string
			if onlyName != "" {
				mem, ok := top.FindByName(onlyName)
				if !ok {
					for k, v := range top.ByName {
						if strings.EqualFold(k, onlyName) {
							mem = v
							ok = true
							break
						}
					}
				}
				if !ok || mem.UUID == "" {
					return errors.New("speaker not found for --only: " + onlyName)
				}
				if !mem.IsVisible {
					return fmt.Errorf("--only %q is a bonded or hidden speaker, not a room", onlyName)
				}
				onlyUUID = mem.UUID
			}

			plan, err := planSceneApply(scene, top, onlyUUID)
			if err != nil {
				return err
			}
			if err := regroupSceneRooms(cmd.Context(), flags.Timeout, plan.leaves); err != nil {
				return err
			}
			// Rooms keep their own volume and mute when they join, so set both before
			// a loud room can start playing with its new group.
			for _, change := range plan.levels {
				if err := restoreSceneLevels(cmd.Context(), newSceneSpeakerClient(change.ip, flags.Timeout), change.device); err != nil {
					return err
				}
			}
			if err := regroupSceneRooms(cmd.Context(), flags.Timeout, plan.joins); err != nil {
				return err
			}

			return writeOK(cmd, flags, "scene.apply", map[string]any{"name": scene.Name, "only": onlyName})
		},
	}

	cmd.Flags().StringVar(&only, "only", "", "Apply grouping, volume, and mute to a single saved room")
	return cmd
}

func regroupSceneRooms(ctx context.Context, timeout time.Duration, changes []sceneGroupChange) error {
	for _, change := range changes {
		c := newSceneSpeakerClient(change.room.IP, timeout)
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
func restoreSceneLevels(ctx context.Context, c sceneSpeakerClient, device scenes.SceneDevice) error {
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

func newSceneDeleteCmd(flags *rootFlags) *cobra.Command {
	return &cobra.Command{
		Use:          "delete <name>",
		Short:        "Delete a saved scene",
		SilenceUsage: true,
		Args:         cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			store, err := newSceneStore()
			if err != nil {
				return err
			}
			if err := store.Delete(args[0]); err != nil {
				return err
			}
			return writeOK(cmd, flags, "scene.delete", map[string]any{"name": args[0]})
		},
	}
}
