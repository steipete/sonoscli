package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/appconfig"
	"github.com/steipete/sonoscli/internal/sonos"
)

type rootFlags struct {
	IP      string
	Name    string
	Timeout time.Duration
	Format  string
	JSON    bool // Deprecated: use --format json
	Debug   bool
}

func Execute() error {
	rootCmd, _, err := newRootCmd()
	if err != nil {
		// Cobra reports command errors itself, but it is not running yet.
		_, _ = fmt.Fprintln(os.Stderr, "Error:", err)
		return err
	}
	return rootCmd.ExecuteContext(context.Background())
}

var (
	newSonosClient   = sonos.NewClient
	sonosDiscover    = sonos.Discover
	discoverTopology = sonos.DiscoverTopology
)

var loadAppConfig = func() (appconfig.Config, error) {
	s, err := appconfig.NewDefaultStore()
	if err != nil {
		return appconfig.Config{}, err
	}
	return s.Load()
}

func newRootCmd() (*cobra.Command, *rootFlags, error) {
	flags := &rootFlags{}

	cfg, err := loadAppConfig()
	if err != nil {
		return nil, nil, err
	}
	cfg = cfg.Normalize()
	timeout := sonos.DefaultTimeout
	if cfg.DefaultTimeout != "" {
		if d, err := time.ParseDuration(cfg.DefaultTimeout); err == nil && d > 0 {
			timeout = d
		}
	}

	rootCmd := &cobra.Command{
		Use:          "sonos",
		Short:        "Control Sonos speakers from the command line",
		Long:         "Control Sonos speakers over your local network (UPnP/SOAP): discover devices, show status, control playback, manage groups/queue, and play Spotify (plus Sonos-side SMAPI search).",
		Example:      "  sonos discover\n  sonos status --name \"Kitchen\"\n  sonos smapi search --service \"Spotify\" --category tracks \"miles davis\"\n  sonos open --name \"Kitchen\" spotify:track:6NmXV4o6bmp704aPGyTVVG\n  sonos volume set --name \"Kitchen\" 25",
		SilenceUsage: true,
		Version:      Version,
	}
	rootCmd.SetVersionTemplate("sonos {{.Version}}\n")

	rootCmd.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		if flags.Debug {
			enableDebugLogging()
		}

		format := strings.TrimSpace(flags.Format)
		if format == "" {
			format = formatPlain
		}
		format = strings.ToLower(format)
		if flags.JSON && format == formatPlain {
			format = formatJSON
		}
		norm, err := normalizeFormat(format)
		if err != nil {
			return err
		}
		flags.Format = norm
		return nil
	}

	rootCmd.PersistentFlags().StringVar(&flags.IP, "ip", "", "Target speaker IP address")
	rootCmd.PersistentFlags().StringVar(&flags.Name, "name", cfg.DefaultRoom, "Target speaker name")
	rootCmd.PersistentFlags().DurationVar(&flags.Timeout, "timeout", timeout, "Timeout for discovery and network calls")
	rootCmd.PersistentFlags().StringVar(&flags.Format, "format", cfg.Format, "Output format: plain|json|tsv")
	rootCmd.PersistentFlags().BoolVar(&flags.JSON, "json", false, "Deprecated: use --format json")
	_ = rootCmd.PersistentFlags().MarkDeprecated("json", "use --format json")
	rootCmd.PersistentFlags().BoolVar(&flags.Debug, "debug", false, "Enable debug logging")

	if err := rootCmd.RegisterFlagCompletionFunc("name", nameFlagCompletion(flags)); err != nil {
		return nil, nil, err
	}

	rootCmd.AddCommand(newDiscoverCmd(flags))
	rootCmd.AddCommand(newConfigCmd(flags))
	rootCmd.AddCommand(newStatusCmd(flags))
	rootCmd.AddCommand(newPlayCmd(flags))
	rootCmd.AddCommand(newPauseCmd(flags))
	rootCmd.AddCommand(newStopCmd(flags))
	rootCmd.AddCommand(newNextCmd(flags))
	rootCmd.AddCommand(newPrevCmd(flags))
	rootCmd.AddCommand(newOpenCmd(flags))
	rootCmd.AddCommand(newEnqueueCmd(flags))
	rootCmd.AddCommand(newPlayURLCmd(flags))
	rootCmd.AddCommand(newSearchCmd(flags))
	rootCmd.AddCommand(newAuthCmd(flags))
	rootCmd.AddCommand(newSMAPICmd(flags))
	rootCmd.AddCommand(newGroupCmd(flags))
	rootCmd.AddCommand(newSceneCmd(flags))
	rootCmd.AddCommand(newFavoritesCmd(flags))
	rootCmd.AddCommand(newPlayURICmd(flags))
	rootCmd.AddCommand(newLineInCmd(flags))
	rootCmd.AddCommand(newTVCmd(flags))
	rootCmd.AddCommand(newQueueCmd(flags))
	rootCmd.AddCommand(newVolumeCmd(flags))
	rootCmd.AddCommand(newMuteCmd(flags))
	rootCmd.AddCommand(newWatchCmd(flags))
	rootCmd.AddCommand(newStreamDaemonCmd(flags))

	return rootCmd, flags, nil
}

func nameFlagCompletion(flags *rootFlags) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(cmd *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		timeout := completionTimeoutForFlags(flags)
		now := time.Now()

		names, ok := cachedNameCompletions(now)
		if !ok {
			ctx, cancel := context.WithTimeout(cmd.Context(), timeout)
			defer cancel()

			devs, err := sonosDiscover(ctx, sonos.DiscoverOptions{Timeout: timeout})
			if err == nil && len(devs) > 0 {
				names = extractDeviceNames(devs)
				_ = storeNameCompletions(now, names)
			} else {
				// Best-effort fallback: if discovery fails, return stale cache rather than nothing.
				if cache, ok := readNameCompletionCacheFile(); ok {
					names = cache.Names
				}
			}
		}

		needle := strings.ToLower(strings.TrimSpace(toComplete))
		seen := map[string]struct{}{}
		filtered := make([]string, 0, len(names))
		for _, name := range names {
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			if needle != "" && !strings.HasPrefix(strings.ToLower(name), needle) {
				continue
			}
			if _, ok := seen[name]; ok {
				continue
			}
			seen[name] = struct{}{}
			filtered = append(filtered, name)
		}
		sort.Strings(filtered)
		return filtered, cobra.ShellCompDirectiveNoFileComp
	}
}

func extractDeviceNames(devs []sonos.Device) []string {
	out := make([]string, 0, len(devs))
	for _, d := range devs {
		name := strings.TrimSpace(d.Name)
		if name == "" {
			continue
		}
		out = append(out, name)
	}
	return out
}

func completionTimeoutForFlags(flags *rootFlags) time.Duration {
	const maxCompletionTimeout = 1 * time.Second

	if flags == nil || flags.Timeout <= 0 {
		return maxCompletionTimeout
	}
	if flags.Timeout < maxCompletionTimeout {
		return flags.Timeout
	}
	return maxCompletionTimeout
}

func (flags *rootFlags) target() string {
	if ip := strings.TrimSpace(flags.IP); ip != "" {
		return ip
	}
	return strings.TrimSpace(flags.Name)
}

func validateTarget(flags *rootFlags) error {
	if flags.target() == "" {
		return errors.New("provide --ip or --name (or run `sonos discover`)")
	}
	return nil
}

func getTopology(ctx context.Context, flags *rootFlags, names ...string) (sonos.Topology, error) {
	if ip := strings.TrimSpace(flags.IP); ip != "" {
		return newSonosClient(ip, flags.Timeout).GetTopology(ctx)
	}
	opts := sonos.TopologyOptions{Timeout: flags.Timeout}
	var targets []string
	for _, name := range names {
		if name = strings.TrimSpace(name); name != "" {
			targets = append(targets, name)
		}
	}
	if len(targets) > 0 {
		opts.Match = func(top sonos.Topology) bool {
			for _, name := range targets {
				if !top.HasRoomName(name) {
					return false
				}
			}
			return true
		}
	}
	top, err := discoverTopology(ctx, opts)
	if err != nil {
		return sonos.Topology{}, err
	}
	return refreshRoomGroups(ctx, top, flags.Timeout, targets...), nil
}

func refreshRoomGroups(ctx context.Context, top sonos.Topology, timeout time.Duration, names ...string) sonos.Topology {
	seen := map[string]bool{top.ResponderIP: true}
	var ips []string
	for _, name := range names {
		room, err := top.FindRoom(name)
		if err == nil && room.IsVisible && !seen[room.IP] {
			seen[room.IP] = true
			ips = append(ips, room.IP)
		}
	}
	if len(ips) == 0 {
		return top
	}
	if timeout <= 0 || timeout > 2*time.Second {
		timeout = 2 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	views := make([]sonos.Topology, len(ips))
	var queries sync.WaitGroup
	for i, ip := range ips {
		queries.Go(func() {
			if view, err := newSonosClient(ip, timeout).GetTopology(ctx); err == nil {
				views[i] = view
			}
		})
	}
	queries.Wait()
	// The speaker behind top has already answered for itself.
	return top.WithOwnGroups(append(views, top))
}

func resolveRoomIPs(ctx context.Context, flags *rootFlags) (speakerIP, coordinatorIP string, err error) {
	if err := validateTarget(flags); err != nil {
		return "", "", err
	}

	top, err := getTopology(ctx, flags, flags.Name)
	if err != nil {
		if ctx.Err() != nil {
			return "", "", ctx.Err()
		}
		if ip := strings.TrimSpace(flags.IP); ip != "" {
			return ip, ip, nil //nolint:nilerr // An explicit IP is the fallback when topology is unavailable.
		}
		return "", "", err
	}
	if ip := strings.TrimSpace(flags.IP); ip != "" {
		return ip, coordinatorFor(top, ip), nil
	}
	room, err := top.FindRoom(flags.target())
	if err != nil {
		return "", "", err
	}
	return room.IP, coordinatorFor(top, room.IP), nil
}

func coordinatorFor(top sonos.Topology, ip string) string {
	if group, ok := top.GroupForIP(ip); ok && group.Coordinator.IP != "" {
		return group.Coordinator.IP
	}
	return ip
}

func coordinatorClient(ctx context.Context, flags *rootFlags) (*sonos.Client, error) {
	_, ip, err := resolveRoomIPs(ctx, flags)
	if err != nil {
		return nil, err
	}
	return newSonosClient(ip, flags.Timeout), nil
}
