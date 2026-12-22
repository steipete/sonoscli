package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/sonos"
)

func newGroupCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "group",
		Short: "Inspect and control grouping",
	}
	cmd.AddCommand(newGroupStatusCmd(a))
	cmd.AddCommand(newGroupJoinCmd(a))
	cmd.AddCommand(newGroupUnjoinCmd(a))
	cmd.AddCommand(newBreakupCmd(a, true))
	cmd.AddCommand(newGroupPartyCmd(a))
	cmd.AddCommand(newBreakupCmd(a, false))
	cmd.AddCommand(newVolumeCmd(a, true))
	cmd.AddCommand(newGroupMuteCmd(a))
	return cmd
}

func newGroupStatusCmd(a *app) *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show current groups and members",
		RunE: func(cmd *cobra.Command, args []string) error {
			top, err := a.topology(cmd.Context())
			if err != nil {
				return err
			}

			top.Groups = listedGroups(top, all)

			return a.writeGroups(cmd, top)
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "Include invisible/bonded devices (advanced)")
	return cmd
}

func compareRooms(a, b sonos.Member) int {
	return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.IP, b.IP))
}

func newGroupJoinCmd(a *app) *cobra.Command {
	var to string

	cmd := &cobra.Command{
		Use:   "join --to <name-or-ip>",
		Short: "Join another group",
		Long:  "Makes the target speaker (via --name/--ip) join the group coordinated by --to.",
		RunE: func(cmd *cobra.Command, args []string) error {
			to = strings.TrimSpace(to)
			if to == "" {
				return errors.New("--to is required")
			}

			top, err := a.targetTopology(cmd.Context(), a.flags.Name, to)
			if err != nil {
				return err
			}
			if strings.TrimSpace(a.flags.IP) != "" {
				top = a.refreshRoomGroups(cmd.Context(), top, to)
			}

			joiner, err := top.FindRoom(a.target())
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
				return a.writeOK(cmd, "group.join", map[string]any{
					"joiner":  joiner,
					"to":      dest,
					"skipped": true,
				})
			}
			if destGroup.Coordinator.UUID == "" {
				return errors.New("destination group coordinator UUID missing")
			}

			c := a.newClient(joiner.IP, a.flags.Timeout)
			if err := c.JoinGroup(cmd.Context(), destGroup.Coordinator.UUID); err != nil {
				return err
			}
			return a.writeOK(cmd, "group.join", map[string]any{
				"joiner": joiner,
				"to":     dest,
			})
		},
	}

	cmd.Flags().StringVar(&to, "to", "", "Destination speaker name or IP to join")
	_ = cmd.MarkFlagRequired("to")
	return cmd
}

func newGroupUnjoinCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "unjoin",
		Short: "Leave the current group",
		Long:  "Makes the target speaker (via --name/--ip) become a standalone coordinator.",
		RunE: func(cmd *cobra.Command, args []string) error {
			top, err := a.targetTopology(cmd.Context(), a.flags.Name)
			if err != nil {
				return err
			}

			member, err := top.FindRoom(a.target())
			if err != nil {
				return err
			}
			c := a.newClient(member.IP, a.flags.Timeout)
			if err := c.LeaveGroup(cmd.Context()); err != nil {
				return err
			}
			return a.writeOK(cmd, "group.unjoin", map[string]any{"member": member})
		},
	}
	return cmd
}

type groupOpResult struct {
	Action  string `json:"action"`
	Target  string `json:"target"`
	IP      string `json:"ip"`
	Skipped bool   `json:"skipped"`
}

func newGroupPartyCmd(a *app) *cobra.Command {
	var to string

	cmd := &cobra.Command{
		Use:   "party --to <name-or-ip>",
		Short: "Join all speakers to a target group",
		Long:  "Makes all visible speakers join the group coordinated by --to.",
		RunE: func(cmd *cobra.Command, args []string) error {
			to = strings.TrimSpace(to)
			if to == "" {
				return errors.New("--to is required")
			}

			top, err := a.topology(cmd.Context())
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

			results, err := a.joinParty(cmd.Context(), top, destGroup)
			if err != nil {
				return err
			}

			if a.isJSON() {
				return writeJSON(cmd, map[string]any{"to": dest, "results": results})
			}

			return nil
		},
	}

	cmd.Flags().StringVar(&to, "to", "", "Destination speaker name or IP to join")
	_ = cmd.MarkFlagRequired("to")
	return cmd
}

func listedGroups(top sonos.Topology, all bool) []sonos.Group {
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

	return groups
}

func (a *app) joinParty(ctx context.Context, top sonos.Topology, destGroup sonos.Group) ([]groupOpResult, error) {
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
			c := a.newClient(m.IP, a.flags.Timeout)
			if err := c.JoinGroup(ctx, destGroup.Coordinator.UUID); err != nil {
				errs = append(errs, fmt.Errorf("%s (%s): %w", m.Name, m.IP, err))
				continue
			}
			results = append(results, groupOpResult{Action: "join", Target: m.Name, IP: m.IP})
		}
	}

	return results, errors.Join(errs...)
}

func newBreakupCmd(a *app, solo bool) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "dissolve",
		Short: "Ungroup all members of a group",
		Long:  "Makes every member of the target speaker's group (via --name/--ip) become a standalone coordinator.",
		RunE: func(cmd *cobra.Command, args []string) error {
			// Collect replies from the whole group before changing any rooms.
			top, err := a.targetTopology(cmd.Context())
			if err != nil {
				return err
			}
			target, err := top.FindRoom(a.target())
			if err != nil {
				return err
			}
			group, ok := top.GroupForIP(target.IP)
			if !ok {
				return errors.New("speaker not found in any group")
			}
			members := breakupOrder(group, target, solo)
			out := map[string]any{"group": group}
			if solo {
				out["target"] = target
			}
			results, err := a.leaveRooms(cmd.Context(), members)
			if err != nil {
				return err
			}
			if a.isJSON() {
				out["results"] = results
				return writeJSON(cmd, out)
			}
			return nil
		},
	}
	if solo {
		cmd.Use = "solo"
		cmd.Short = "Make this room play by itself"
		cmd.Long = "Ungroups every other visible member of the target speaker's current group, then makes the target a standalone coordinator."
	}
	return cmd
}

func (a *app) leaveRooms(ctx context.Context, members []sonos.Member) ([]groupOpResult, error) {
	var results []groupOpResult
	var errs []error
	for _, m := range members {
		if err := a.newClient(m.IP, a.flags.Timeout).LeaveGroup(ctx); err != nil {
			errs = append(errs, fmt.Errorf("%s (%s): %w", m.Name, m.IP, err))
			continue
		}
		results = append(results, groupOpResult{Action: "leave", Target: m.Name, IP: m.IP})
	}
	return results, errors.Join(errs...)
}

func (a *app) writeGroups(cmd *cobra.Command, top sonos.Topology) error {
	if a.isJSON() {
		return writeJSON(cmd, top)
	}
	if a.isTSV() {
		for _, g := range top.Groups {
			coord := g.Coordinator
			for _, m := range g.Members {
				role := "member"
				if m.IsCoordinator {
					role = "coordinator"
				}
				if err := writeTSVRow(cmd.OutOrStdout(), g.ID, coord.Name, coord.IP, m.Name, m.IP, role); err != nil {
					return err
				}
			}
		}
		return nil
	}

	return printGroups(cmd, top)
}

func printGroups(cmd *cobra.Command, top sonos.Topology) error {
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
}

func breakupOrder(group sonos.Group, target sonos.Member, solo bool) []sonos.Member {
	members := make([]sonos.Member, 0, len(group.Members))
	for _, m := range group.Members {
		if m.IsVisible && (!solo || m.IP != target.IP) {
			members = append(members, m)
		}
	}
	slices.SortStableFunc(members, func(x, y sonos.Member) int {
		if !solo && x.IsCoordinator != y.IsCoordinator {
			if x.IsCoordinator {
				return 1
			}
			return -1
		}
		return strings.Compare(x.Name, y.Name)
	})

	if solo {
		members = append(members, target)
	}
	return members
}
