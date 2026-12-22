package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/sonos"
)

func newSMAPICmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "smapi",
		Short: "Sonos music-service browsing/search via SMAPI",
		Long: "SMAPI lets Sonos controllers browse and search music services without Spotify Web API credentials. " +
			"Some services require a one-time DeviceLink/AppLink authentication flow before search works.",
	}

	cmd.AddCommand(newSMAPIServicesCmd(a))
	cmd.AddCommand(newSMAPICategoriesCmd(a))
	cmd.AddCommand(newSMAPIBrowseCmd(a))
	cmd.AddCommand(newSMAPIAuthCmd(a)) // kept for backwards-compat; hidden below
	cmd.AddCommand(newSMAPISearchCmd(a))
	return cmd
}

type smapiTarget struct {
	speaker       *sonos.Client
	coordinatorIP string
}

func (a *app) resolveSMAPITarget(ctx context.Context) (smapiTarget, error) {
	if a.target() != "" {
		ip, coordinatorIP, err := a.resolveRoomIPs(ctx)
		if err != nil {
			return smapiTarget{}, err
		}
		return smapiTarget{a.newClient(ip, a.flags.Timeout), coordinatorIP}, nil
	}

	top, err := a.discoverTopology(ctx, sonos.TopologyOptions{
		Timeout: a.flags.Timeout,
		Match:   func(sonos.Topology) bool { return true },
	})
	if err != nil {
		return smapiTarget{}, err
	}
	return smapiTarget{speaker: a.newClient(top.ResponderIP, a.flags.Timeout)}, nil
}

type smapiSession struct {
	*sonos.SMAPIClient
	speakerIP, coordinatorIP string
}

func (a *app) smapi(ctx context.Context, serviceName string) (smapiSession, error) {
	target, err := a.resolveSMAPITarget(ctx)
	if err != nil {
		return smapiSession{}, err
	}
	services, err := target.speaker.ListAvailableServices(ctx)
	if err != nil {
		return smapiSession{}, err
	}
	svc, err := findServiceByName(services, serviceName)
	if err != nil {
		return smapiSession{}, err
	}
	sm, err := sonos.NewSMAPIClient(ctx, target.speaker, svc, sonos.NewSMAPITokenStore(a.configDir))
	return smapiSession{sm, target.speaker.IP, target.coordinatorIP}, err
}

func newSMAPIServicesCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "services",
		Short: "List available Sonos music services",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			target, err := a.resolveSMAPITarget(ctx)
			if err != nil {
				return err
			}
			services, err := target.speaker.ListAvailableServices(ctx)
			if err != nil {
				return err
			}
			slices.SortFunc(services, func(a, b sonos.MusicServiceDescriptor) int {
				return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
			})

			if a.isJSON() {
				return writeJSON(cmd, map[string]any{
					"speakerIP": target.speaker.IP,
					"services":  services,
				})
			}

			rows := make([][]string, 0, len(services))
			for _, s := range services {
				rows = append(rows, []string{s.Name, string(s.Auth), s.ID, s.ServiceType, s.SecureURI})
			}
			return a.writeTable(cmd, []string{"NAME", "AUTH", "ID", "SERVICETYPE", "SECURE_URI"}, rows)
		},
	}
}

func newSMAPICategoriesCmd(a *app) *cobra.Command {
	var serviceName string
	cmd := &cobra.Command{
		Use:   "categories",
		Short: "List SMAPI search categories for a service",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			sm, err := a.smapi(ctx, serviceName)
			if err != nil {
				return err
			}

			cats, err := sm.SearchCategories(ctx)
			if err != nil {
				return err
			}

			if a.isJSON() {
				return writeJSON(cmd, map[string]any{
					"speakerIP":   sm.speakerIP,
					"serviceName": sm.Service.Name,
					"categories":  cats,
				})
			}
			rows := make([][]string, 0, len(cats))
			for _, c := range cats {
				rows = append(rows, []string{c})
			}
			return a.writeTable(cmd, nil, rows)
		},
	}
	cmd.Flags().StringVar(&serviceName, "service", "Spotify", "Music service name (as shown in `sonos smapi services`)")
	return cmd
}

func newSMAPIAuthCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:    "auth",
		Short:  "Authenticate a Sonos music service (DeviceLink/AppLink)",
		Hidden: true, // use `sonos auth smapi ...`
	}
	cmd.AddCommand(newSMAPIAuthBeginCmd(a))
	cmd.AddCommand(newSMAPIAuthCompleteCmd(a))
	return cmd
}

func findServiceByName(services []sonos.MusicServiceDescriptor, name string) (sonos.MusicServiceDescriptor, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return sonos.MusicServiceDescriptor{}, errors.New("--service is required")
	}
	for _, svc := range services {
		if strings.EqualFold(strings.TrimSpace(svc.Name), name) {
			return svc, nil
		}
	}

	var matches []sonos.MusicServiceDescriptor
	for _, s := range services {
		if strings.Contains(strings.ToLower(s.Name), strings.ToLower(name)) {
			matches = append(matches, s)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		names := make([]string, 0, len(matches))
		for _, m := range matches {
			names = append(names, m.Name)
		}
		slices.Sort(names)
		return sonos.MusicServiceDescriptor{}, fmt.Errorf("ambiguous --service %q; matches: %s", name, strings.Join(names, ", "))
	}
	return sonos.MusicServiceDescriptor{}, errors.New("service not found: " + name)
}

func newSMAPIAuthBeginCmd(a *app) *cobra.Command {
	var serviceName string
	cmd := &cobra.Command{
		Use:   "begin",
		Short: "Start a music-service linking flow",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			sm, err := a.smapi(ctx, serviceName)
			if err != nil {
				return err
			}

			res, err := sm.BeginAuthentication(ctx)
			if err != nil {
				return err
			}

			if a.isJSON() {
				return writeJSON(cmd, map[string]any{
					"speakerIP": sm.speakerIP,
					"service":   sm.Service,
					"auth":      res,
				})
			}

			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Service: %s\n", sm.Service.Name)
			if res.RegURL != "" && res.LinkCode != "" {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Open this URL and link your account:\n  %s\n", res.RegURL)
				completeCmd := fmt.Sprintf("sonos auth smapi complete --service %q --code %s --wait 5m", sm.Service.Name, res.LinkCode)
				if res.LinkDeviceID != "" {
					completeCmd += " --link-device-id " + res.LinkDeviceID
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Then run:\n  %s\n", completeCmd)
				return nil
			}
			if res.AppURL != "" {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Open this app authentication URL on a device with the service app installed:\n  %s\n", res.AppURL)
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "This AppLink response did not include a device-link code; sonoscli cannot complete token storage automatically.")
				return nil
			}
			return errors.New("service returned no authentication URL")
		},
	}
	cmd.Flags().StringVar(&serviceName, "service", "Spotify", "Music service name (as shown in `sonos smapi services`)")
	return cmd
}

func newSMAPIAuthCompleteCmd(a *app) *cobra.Command {
	var (
		serviceName  string
		linkCode     string
		linkDeviceID string
		wait         time.Duration
	)
	cmd := &cobra.Command{
		Use:   "complete",
		Short: "Complete a music-service linking flow and store tokens",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			sm, err := a.smapi(ctx, serviceName)
			if err != nil {
				return err
			}

			attempts := 0
			pair, err := completeSMAPIAuth(ctx, wait, func(ctx context.Context) (sonos.SMAPITokenPair, error) {
				attempts++
				pair, err := sm.CompleteAuthentication(ctx, linkCode, linkDeviceID)
				if wait > 0 && !a.isJSON() && isSMAPILinkPending(err) {
					writeWaitHint(cmd, attempts)
				}
				return pair, err
			})
			if err != nil {
				if isSMAPIInvalidLinkCode(err) {
					return fmt.Errorf("link code is invalid or expired; re-run `sonos auth smapi begin` and use the new code: %w", err)
				}
				return err
			}

			if attempts > 1 && !a.isJSON() {
				_, _ = fmt.Fprintln(cmd.ErrOrStderr())
			}

			if a.isJSON() {
				return writeJSON(cmd, map[string]any{
					"speakerIP": sm.speakerIP,
					"service":   sm.Service,
					"token":     pair,
				})
			}

			return nil
		},
	}
	cmd.Flags().StringVar(&serviceName, "service", "Spotify", "Music service name (as shown in `sonos smapi services`)")
	cmd.Flags().StringVar(&linkCode, "code", "", "Link code from `sonos auth smapi begin`")
	cmd.Flags().StringVar(&linkDeviceID, "link-device-id", "", "Optional link device id (returned by begin; usually not needed)")
	cmd.Flags().DurationVar(&wait, "wait", 0, "Wait up to this duration for linking to complete (polls periodically)")
	_ = cmd.MarkFlagRequired("code")
	return cmd
}

func completeSMAPIAuth(
	ctx context.Context,
	wait time.Duration,
	attempt func(context.Context) (sonos.SMAPITokenPair, error),
) (sonos.SMAPITokenPair, error) {
	if wait <= 0 {
		return attempt(ctx)
	}

	deadline := time.Now().Add(wait)

	interval := 2 * time.Second
	if wait < interval {
		// If the user is waiting only a short time, poll more frequently so the
		// command can still succeed before the deadline.
		interval = max(wait/5, 10*time.Millisecond)
	}

	for {
		pair, err := attempt(ctx)
		if err == nil {
			return pair, nil
		}
		if !isSMAPILinkPending(err) {
			return sonos.SMAPITokenPair{}, err
		}
		now := time.Now()
		if now.After(deadline) {
			return sonos.SMAPITokenPair{}, fmt.Errorf("timed out waiting for service link to complete: %w", err)
		}

		slog.Debug("smapi auth: waiting for link completion", "err", err.Error())

		timer := time.NewTimer(min(interval, deadline.Sub(now)))
		select {
		case <-ctx.Done():
			timer.Stop()
			return sonos.SMAPITokenPair{}, ctx.Err()
		case <-timer.C:
		}
	}
}

func isSMAPILinkPending(err error) bool {
	if err == nil {
		return false
	}
	// Common error from Spotify (and other services) before the user completes linking.
	// Example: "smapi fault: SOAP-ENV:Server: NOT_LINKED_RETRY"
	msg := err.Error()
	return strings.Contains(msg, "NOT_LINKED")
}

func isSMAPIInvalidLinkCode(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(strings.ToLower(msg), "invalid linkcode")
}

type resultSelection struct {
	open, enqueue bool
	index         int
}

func (s *resultSelection) bind(cmd *cobra.Command, indexHelp string) {
	cmd.Flags().BoolVar(&s.open, "open", false, "Open the selected result on Sonos (requires --name/--ip)")
	cmd.Flags().BoolVar(&s.enqueue, "enqueue", false, "Enqueue the selected result on Sonos (requires --name/--ip)")
	cmd.Flags().IntVar(&s.index, "index", 1, indexHelp)
}

func (s resultSelection) validate(hasTarget bool) error {
	if s.open && s.enqueue {
		return errors.New("use only one of --open or --enqueue")
	}
	if (s.open || s.enqueue) && !hasTarget {
		return errors.New("--open/--enqueue require --ip or --name")
	}
	return nil
}

func newSMAPISearchCmd(a *app) *cobra.Command {
	var (
		serviceName string
		category    string
		limit       int
		selection   resultSelection
	)

	cmd := &cobra.Command{
		Use:   "search <query>",
		Short: "Search a Sonos music service (SMAPI)",
		Long:  "Searches a music service via Sonos SMAPI without Spotify Web API credentials.",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := selection.validate(a.target() != ""); err != nil {
				return err
			}
			ctx := cmd.Context()
			sm, err := a.smapi(ctx, serviceName)
			if err != nil {
				return err
			}

			query := strings.TrimSpace(strings.Join(args, " "))
			res, err := sm.Search(ctx, category, query, 0, limit)
			if err != nil {
				return err
			}
			items := slices.Concat(res.MediaMetadata, res.MediaCollection)
			return selection.finish(cmd, a, sm, items, map[string]any{
				"category": category, "query": query, "result": res,
			})
		},
	}

	cmd.Flags().StringVar(&serviceName, "service", "Spotify", "Music service name (as shown in `sonos smapi services`)")
	cmd.Flags().StringVar(&category, "category", "tracks", "Search category (service dependent, e.g. tracks|albums|artists|playlists)")
	cmd.Flags().IntVar(&limit, "limit", 10, "Max results (1-200 depending on service)")
	selection.bind(cmd, "Which search result to use with --open/--enqueue (1-based)")

	return cmd
}

func newSMAPIBrowseCmd(a *app) *cobra.Command {
	var (
		serviceName string
		id          string
		limit       int
		recursive   bool
		selection   resultSelection
	)

	cmd := &cobra.Command{
		Use:   "browse",
		Short: "Browse a music-service container (SMAPI getMetadata)",
		Long:  "Browses a music service via SMAPI getMetadata. Use `--id root` for the root container, then drill down by passing a returned id.",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := selection.validate(a.target() != ""); err != nil {
				return err
			}
			ctx := cmd.Context()
			sm, err := a.smapi(ctx, serviceName)
			if err != nil {
				return err
			}

			res, err := sm.GetMetadata(ctx, id, 0, limit, recursive)
			if err != nil {
				return err
			}
			items := slices.Concat(res.MediaCollection, res.MediaMetadata)
			return selection.finish(cmd, a, sm, items, map[string]any{
				"browse": res,
			})
		},
	}

	cmd.Flags().StringVar(&serviceName, "service", "Spotify", "Music service name (as shown in `sonos smapi services`)")
	cmd.Flags().StringVar(&id, "id", "root", "Container/item id to browse (default: root)")
	cmd.Flags().IntVar(&limit, "limit", 50, "Max results")
	cmd.Flags().BoolVar(&recursive, "recursive", false, "Recursively browse (service dependent)")
	selection.bind(cmd, "Which result to use with --open/--enqueue (1-based)")

	return cmd
}

func (s resultSelection) finish(cmd *cobra.Command, a *app, sm smapiSession,
	items []sonos.SMAPIItem, result map[string]any,
) error {
	index, err := s.position(len(items))
	if err != nil {
		return err
	}
	if s.open || s.enqueue {
		selected := items[index]
		if err := a.openSMAPISelection(cmd.Context(), sm.coordinatorIP, sm.Service, selected, s.open); err != nil {
			return err
		}
		result["selected"] = selected
		result["action"] = map[string]any{"enqueue": !selected.IsRadio(), "playNow": s.open}
	}
	if a.isJSON() {
		result["speakerIP"] = sm.speakerIP
		result["service"] = sm.Service
		return writeJSON(cmd, result)
	}
	return a.writeSMAPIItems(cmd, items)
}

func (a *app) writeSMAPIItems(cmd *cobra.Command, items []sonos.SMAPIItem) error {
	rows := make([][]string, 0, len(items))
	for i, item := range items {
		title := cmp.Or(item.Title, item.Summary)
		rows = append(rows, []string{strconv.Itoa(i + 1), item.ItemType, title, item.ID})
	}
	return a.writeTable(cmd, []string{"INDEX", "TYPE", "TITLE", "ID"}, rows)
}

func (a *app) openSMAPISelection(ctx context.Context, coordinatorIP string, svc sonos.MusicServiceDescriptor, selected sonos.SMAPIItem, playNow bool) error {
	isRadio := selected.IsRadio()
	if isRadio && !playNow {
		return fmt.Errorf("radio station %q cannot be enqueued, use --open", cmp.Or(selected.Title, selected.ID))
	}
	c := a.newClient(coordinatorIP, a.flags.Timeout)
	if isRadio {
		return c.PlaySMAPIRadio(ctx, svc, selected)
	}
	ref := strings.TrimSpace(selected.ID)
	title := strings.TrimSpace(selected.Title)
	opts := sonos.EnqueueOptions{Title: title, PlayNow: playNow}
	if _, ok := sonos.ParseSpotifyRef(ref); ok {
		_, err := c.EnqueueSpotify(ctx, ref, opts)
		return err
	}

	_, err := c.EnqueueSMAPIItem(ctx, svc, selected, opts)
	return err
}

func (s resultSelection) position(count int) (int, error) {
	if !s.open && !s.enqueue && count > 0 {
		return 0, nil
	}
	return resultIndex(max(s.index, 1), count, 1)
}

func resultIndex(index, count, base int) (int, error) {
	if count == 0 {
		return 0, errors.New("no results")
	}
	pos := index - base
	if pos < count {
		return pos, nil
	}
	if base == 0 {
		return 0, fmt.Errorf("--index %d out of range (results=%d)", index, count)
	}
	return 0, fmt.Errorf("--index %d out of range (got %d results)", index, count)
}

func writeWaitHint(cmd *cobra.Command, attempts int) {
	if attempts == 1 {
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "Waiting for linking to complete...")
	}
	// Don't spam; add a dot per retry and a newline occasionally.
	if attempts%10 == 0 {
		_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "Still waiting...")
	} else {
		_, _ = fmt.Fprint(cmd.ErrOrStderr(), ".")
	}
}
