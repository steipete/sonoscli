package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/sonos"
)

type groupingClient interface {
	JoinGroup(ctx context.Context, coordinatorUUID string) error
	LeaveGroup(ctx context.Context) error
}

var newGroupingClient = func(ip string, timeout time.Duration) groupingClient {
	return sonos.NewClient(ip, timeout)
}

func newGroupCmd(flags *rootFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "group",
		Short: "Inspect and control grouping",
	}
	cmd.AddCommand(newGroupStatusCmd(flags))
	cmd.AddCommand(newGroupJoinCmd(flags))
	cmd.AddCommand(newGroupUnjoinCmd(flags))
	cmd.AddCommand(newGroupSoloCmd(flags))
	cmd.AddCommand(newGroupPartyCmd(flags))
	cmd.AddCommand(newGroupDissolveCmd(flags))
	cmd.AddCommand(newGroupVolumeCmd(flags))
	cmd.AddCommand(newGroupMuteCmd(flags))
	return cmd
}

func newGroupStatusCmd(flags *rootFlags) *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:          "status",
		Short:        "Show current groups and members",
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			top, err := getTopology(cmd.Context(), flags)
			if err != nil {
				return err
			}

			groups := make([]sonos.Group, 0, len(top.Groups))
			for _, g := range top.Groups {
				members := make([]sonos.Member, 0, len(g.Members))
				for _, m := range g.Members {
					if all || m.IsVisible {
						members = append(members, m)
					}
				}
				if all || len(members) > 0 {
					slices.SortFunc(members, compareRooms)
					g.Members = members
					groups = append(groups, g)
				}
			}
			// Every speaker lists groups and members in its own order.
			slices.SortFunc(groups, func(a, b sonos.Group) int { return compareRooms(a.Coordinator, b.Coordinator) })
			top.Groups = groups

			if isJSON(flags) {
				return writeJSON(cmd, top)
			}
			if isTSV(flags) {
				for _, g := range top.Groups {
					coord := g.Coordinator
					for _, m := range g.Members {
						role := "member"
						if m.IsCoordinator {
							role = "coordinator"
						}
						_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\t%s\t%s\t%s\t%s\n", g.ID, coord.Name, coord.IP, m.Name, m.IP, role)
					}
				}
				return nil
			}

			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 2, 2, ' ', 0)
			for _, g := range top.Groups {
				coord := g.Coordinator
				_, _ = fmt.Fprintf(w, "Group:\t%s\t(%s)\n", coord.Name, coord.IP)
				for _, m := range g.Members {
					mark := " "
					if m.IsCoordinator {
						mark = "*"
					}
					_, _ = fmt.Fprintf(w, "  %s\t%s\t(%s)\n", mark, m.Name, m.IP)
				}
				_, _ = fmt.Fprintln(w)
			}
			return w.Flush()
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "Include invisible/bonded devices (advanced)")
	return cmd
}

func compareRooms(a, b sonos.Member) int {
	return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.IP, b.IP))
}

func newGroupJoinCmd(flags *rootFlags) *cobra.Command {
	var to string

	cmd := &cobra.Command{
		Use:          "join --to <name-or-ip>",
		Short:        "Join another group",
		Long:         "Makes the target speaker (via --name/--ip) join the group coordinated by --to.",
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateTarget(flags); err != nil {
				return err
			}
			to = strings.TrimSpace(to)
			if to == "" {
				return errors.New("--to is required")
			}

			top, err := getTopology(cmd.Context(), flags, flags.Name, to)
			if err != nil {
				return err
			}
			if strings.TrimSpace(flags.IP) != "" {
				top = refreshRoomGroups(cmd.Context(), top, flags.Timeout, to)
			}

			joiner, err := top.FindRoom(flags.target())
			if err != nil {
				return err
			}
			dest, err := top.FindRoom(to)
			if err != nil {
				return err
			}

			joinerGroup, _ := top.GroupForIP(joiner.IP)
			destGroup, ok := top.GroupForIP(dest.IP)
			if !ok {
				return errors.New("destination speaker not found in any group")
			}

			if joinerGroup.ID != "" && joinerGroup.ID == destGroup.ID {
				return writeOK(cmd, flags, "group.join", map[string]any{
					"joiner":  joiner,
					"to":      dest,
					"skipped": true,
				})
			}
			if destGroup.Coordinator.UUID == "" {
				return errors.New("destination group coordinator UUID missing")
			}

			c := newGroupingClient(joiner.IP, flags.Timeout)
			if err := c.JoinGroup(cmd.Context(), destGroup.Coordinator.UUID); err != nil {
				return err
			}
			return writeOK(cmd, flags, "group.join", map[string]any{
				"joiner": joiner,
				"to":     dest,
			})
		},
	}

	cmd.Flags().StringVar(&to, "to", "", "Destination speaker name or IP to join")
	_ = cmd.MarkFlagRequired("to")
	return cmd
}

func newGroupUnjoinCmd(flags *rootFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:          "unjoin",
		Short:        "Leave the current group",
		Long:         "Makes the target speaker (via --name/--ip) become a standalone coordinator.",
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateTarget(flags); err != nil {
				return err
			}
			top, err := getTopology(cmd.Context(), flags, flags.Name)
			if err != nil {
				return err
			}

			member, err := top.FindRoom(flags.target())
			if err != nil {
				return err
			}
			c := newGroupingClient(member.IP, flags.Timeout)
			if err := c.LeaveGroup(cmd.Context()); err != nil {
				return err
			}
			return writeOK(cmd, flags, "group.unjoin", map[string]any{"member": member})
		},
	}
	return cmd
}

func newGroupSoloCmd(flags *rootFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:          "solo",
		Short:        "Make this room play by itself",
		Long:         "Ungroups every other visible member of the target speaker's current group, then makes the target a standalone coordinator.",
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateTarget(flags); err != nil {
				return err
			}

			// Collect replies from the whole group before changing any rooms.
			top, err := getTopology(cmd.Context(), flags)
			if err != nil {
				return err
			}

			target, err := top.FindRoom(flags.target())
			if err != nil {
				return err
			}
			group, ok := top.GroupForIP(target.IP)
			if !ok {
				return errors.New("speaker not found in any group")
			}

			var others []sonos.Member
			for _, m := range group.Members {
				if !m.IsVisible {
					continue
				}
				if m.IP == target.IP {
					continue
				}
				others = append(others, m)
			}
			sort.SliceStable(others, func(i, j int) bool { return others[i].Name < others[j].Name })

			var results []groupOpResult
			var errs []error

			for _, m := range others {
				c := newGroupingClient(m.IP, flags.Timeout)
				if err := c.LeaveGroup(cmd.Context()); err != nil {
					errs = append(errs, fmt.Errorf("%s (%s): %w", m.Name, m.IP, err))
					results = append(results, groupOpResult{Action: "leave", Target: m.Name, IP: m.IP, Error: err.Error()})
					continue
				}
				results = append(results, groupOpResult{Action: "leave", Target: m.Name, IP: m.IP})
			}

			// Finally, ensure the target is standalone (idempotent).
			c := newGroupingClient(target.IP, flags.Timeout)
			if err := c.LeaveGroup(cmd.Context()); err != nil {
				errs = append(errs, fmt.Errorf("%s (%s): %w", target.Name, target.IP, err))
				results = append(results, groupOpResult{Action: "leave", Target: target.Name, IP: target.IP, Error: err.Error()})
			} else {
				results = append(results, groupOpResult{Action: "leave", Target: target.Name, IP: target.IP})
			}

			if len(errs) > 0 {
				return errors.Join(errs...)
			}

			if isJSON(flags) {
				return writeJSON(cmd, map[string]any{"target": target, "group": group, "results": results})
			}
			return nil
		},
	}
	return cmd
}

type groupOpResult struct {
	Action  string `json:"action"`
	Target  string `json:"target"`
	IP      string `json:"ip"`
	Skipped bool   `json:"skipped"`
	Error   string `json:"error,omitempty"`
}

func newGroupPartyCmd(flags *rootFlags) *cobra.Command {
	var to string

	cmd := &cobra.Command{
		Use:          "party --to <name-or-ip>",
		Short:        "Join all speakers to a target group",
		Long:         "Makes all visible speakers join the group coordinated by --to.",
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			to = strings.TrimSpace(to)
			if to == "" {
				return errors.New("--to is required")
			}

			top, err := getTopology(cmd.Context(), flags)
			if err != nil {
				return err
			}

			dest, err := top.FindRoom(to)
			if err != nil {
				return err
			}
			destGroup, ok := top.GroupForIP(dest.IP)
			if !ok {
				return errors.New("destination speaker not found in any group")
			}
			if destGroup.Coordinator.UUID == "" {
				return errors.New("destination group coordinator UUID missing")
			}

			inDest := map[string]struct{}{}
			for _, m := range destGroup.Members {
				inDest[m.IP] = struct{}{}
			}

			var results []groupOpResult
			var errs []error
			for _, g := range top.Groups {
				for _, m := range g.Members {
					if !m.IsVisible {
						continue
					}
					if _, ok := inDest[m.IP]; ok {
						results = append(results, groupOpResult{Action: "join", Target: m.Name, IP: m.IP, Skipped: true})
						continue
					}
					c := newGroupingClient(m.IP, flags.Timeout)
					if err := c.JoinGroup(cmd.Context(), destGroup.Coordinator.UUID); err != nil {
						errs = append(errs, fmt.Errorf("%s (%s): %w", m.Name, m.IP, err))
						results = append(results, groupOpResult{Action: "join", Target: m.Name, IP: m.IP, Error: err.Error()})
						continue
					}
					results = append(results, groupOpResult{Action: "join", Target: m.Name, IP: m.IP})
				}
			}

			if len(errs) > 0 {
				return errors.Join(errs...)
			}

			if isJSON(flags) {
				return writeJSON(cmd, map[string]any{"to": dest, "results": results})
			}

			return nil
		},
	}

	cmd.Flags().StringVar(&to, "to", "", "Destination speaker name or IP to join")
	_ = cmd.MarkFlagRequired("to")
	return cmd
}

func newGroupDissolveCmd(flags *rootFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:          "dissolve",
		Short:        "Ungroup all members of a group",
		Long:         "Makes every member of the target speaker's group (via --name/--ip) become a standalone coordinator.",
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateTarget(flags); err != nil {
				return err
			}

			// Collect replies from the whole group before changing any rooms.
			top, err := getTopology(cmd.Context(), flags)
			if err != nil {
				return err
			}

			member, err := top.FindRoom(flags.target())
			if err != nil {
				return err
			}
			group, ok := top.GroupForIP(member.IP)
			if !ok {
				return errors.New("speaker not found in any group")
			}

			var members []sonos.Member
			for _, m := range group.Members {
				if !m.IsVisible {
					continue
				}
				members = append(members, m)
			}
			sort.SliceStable(members, func(i, j int) bool {
				if members[i].IsCoordinator == members[j].IsCoordinator {
					return members[i].Name < members[j].Name
				}
				return !members[i].IsCoordinator && members[j].IsCoordinator
			})

			var results []groupOpResult
			var errs []error
			for _, m := range members {
				c := newGroupingClient(m.IP, flags.Timeout)
				if err := c.LeaveGroup(cmd.Context()); err != nil {
					errs = append(errs, fmt.Errorf("%s (%s): %w", m.Name, m.IP, err))
					results = append(results, groupOpResult{Action: "leave", Target: m.Name, IP: m.IP, Error: err.Error()})
					continue
				}
				results = append(results, groupOpResult{Action: "leave", Target: m.Name, IP: m.IP})
			}

			if len(errs) > 0 {
				return errors.Join(errs...)
			}

			if isJSON(flags) {
				return writeJSON(cmd, map[string]any{"group": group, "results": results})
			}

			return nil
		},
	}
	return cmd
}
