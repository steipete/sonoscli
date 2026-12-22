package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/appconfig"
	"github.com/steipete/sonoscli/internal/sonos"
	"github.com/steipete/sonoscli/internal/streamproxy"
)

type rootFlags struct {
	IP      string
	Name    string
	Timeout time.Duration
	Format  string
	JSON    bool // Deprecated: use --format json
	Debug   bool
}

type app struct {
	flags                              rootFlags
	configDir, cacheDir, completionDir string
	cacheErr                           error

	newClient        func(string, time.Duration) *sonos.Client
	discover         func(context.Context, sonos.DiscoverOptions) ([]sonos.Device, error)
	discoverTopology func(context.Context, sonos.TopologyOptions) (sonos.Topology, error)
	spotifyHTTP      *http.Client
	localIP          func(context.Context, string) (string, error)
	launch           func(context.Context, streamproxy.ServerConfig, string) (streamDaemonInfo, error)
	daemonCommand    func(string) (*exec.Cmd, error)
}

func Execute() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	context.AfterFunc(ctx, stop) // Restore default handling before a second interrupt during cleanup.
	dir, err := os.UserConfigDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		return 1
	}
	cache, cacheErr := os.UserCacheDir()
	a := &app{
		configDir:        filepath.Join(dir, "sonoscli"),
		cacheErr:         cacheErr,
		newClient:        sonos.NewClient,
		discover:         sonos.Discover,
		discoverTopology: sonos.DiscoverTopology,
		localIP:          localIPForRemote,
		daemonCommand:    streamDaemonCommand,
	}
	a.launch = a.launchStreamProxyDaemon
	if cacheErr == nil {
		a.cacheDir = filepath.Join(cache, "sonoscli")
	}
	a.completionDir = a.cacheDir
	if override := os.Getenv("SONOSCLI_COMPLETION_CACHE_DIR"); override != "" {
		a.completionDir = filepath.Join(override, "sonoscli")
	}
	root, err := a.root()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		return 1
	}
	return execute(ctx, root)
}

func execute(ctx context.Context, root *cobra.Command) int {
	cmd, err := root.ExecuteContextC(ctx)
	if ctx.Err() != nil {
		if cmd.Name() == "watch" {
			return 0
		}
		return 130
	}
	if err != nil {
		if root.SilenceErrors {
			root.PrintErrln(root.ErrPrefix(), err)
		}
		return 1
	}
	return 0
}

func (a *app) root() (*cobra.Command, error) {
	flags := &a.flags
	cfg, err := appconfig.NewStore(a.configDir).Load()
	if err != nil {
		return nil, err
	}
	timeout, _ := time.ParseDuration(cfg.DefaultTimeout)
	timeout = cmp.Or(timeout, sonos.DefaultTimeout)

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
		// Leave parse errors to Cobra, but report command errors only after checking for interruption.
		rootCmd.SilenceErrors = true
		if err := validateScope(cmd); err != nil {
			return err
		}
		if flags.Debug {
			enableDebugLoggingTo(cmd.ErrOrStderr())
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

	if err := rootCmd.RegisterFlagCompletionFunc("name", a.completeName); err != nil {
		return nil, err
	}

	rootCmd.AddCommand(
		newDiscoverCmd(a), newConfigCmd(a), newStatusCmd(a),
		newPlayCmd(a), newPauseCmd(a), newStopCmd(a), newNextCmd(a), newPrevCmd(a),
		newOpenCmd(a), newEnqueueCmd(a), newPlayURLCmd(a), newSearchCmd(a),
		newAuthCmd(a), newSMAPICmd(a), newGroupCmd(a), newSceneCmd(a), newFavoritesCmd(a),
		newPlayURICmd(a), newLineInCmd(a), newTVCmd(a), newQueueCmd(a),
		newVolumeCmd(a, false), newMuteCmd(a), newWatchCmd(a), newStreamDaemonCmd(),
	)

	return rootCmd, nil
}

// Check only explicit options. Omission can select a default room or the entire scene.
func validateScope(cmd *cobra.Command) error {
	for _, name := range []string{
		"ip", "name", "from", "to", "only", "service", "category", "id", "type", "market",
		"link-device-id", "config", "yt-dlp", "ffmpeg", "resolver", "media-format", "client-id",
	} {
		flag := cmd.Flags().Lookup(name)
		if flag == nil || !flag.Changed {
			continue
		}
		raw := flag.Value.String()
		if name == "market" && raw == "" {
			continue
		} // An empty market explicitly selects the global catalog.
		value := strings.TrimSpace(raw)
		option, _, _ := strings.Cut(value, "=")
		if value == "" || value == "--" || value == "-h" || (strings.HasPrefix(option, "--") && cmd.Flags().Lookup(option[2:]) != nil) {
			return fmt.Errorf("--%s requires a value", name)
		}
	}
	return nil
}

func (a *app) target() string {
	if ip := strings.TrimSpace(a.flags.IP); ip != "" {
		return ip
	}
	return strings.TrimSpace(a.flags.Name)
}

func (a *app) validateTarget() error {
	if a.target() == "" {
		return errors.New("provide --ip or --name (or run `sonos discover`)")
	}
	return nil
}

func (a *app) topology(ctx context.Context, names ...string) (sonos.Topology, error) {
	if ip := strings.TrimSpace(a.flags.IP); ip != "" {
		return a.newClient(ip, a.flags.Timeout).GetTopology(ctx)
	}
	opts := sonos.TopologyOptions{Timeout: a.flags.Timeout}
	targets := make([]string, 0, len(names))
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
	top, err := a.discoverTopology(ctx, opts)
	if err != nil {
		return sonos.Topology{}, err
	}
	return a.refreshRoomGroups(ctx, top, targets...), nil
}

func (a *app) refreshRoomGroups(ctx context.Context, top sonos.Topology, names ...string) sonos.Topology {
	seen := map[string]bool{top.ResponderIP: true}
	ips := make([]string, 0, len(names))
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
	timeout := a.flags.Timeout
	if timeout <= 0 || timeout > 2*time.Second {
		timeout = 2 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	views := make([]sonos.Topology, len(ips), len(ips)+1)
	var queries sync.WaitGroup
	for i, ip := range ips {
		queries.Go(func() {
			if view, err := a.newClient(ip, timeout).GetTopology(ctx); err == nil {
				views[i] = view
			}
		})
	}
	queries.Wait()
	// The speaker behind top has already answered for itself.
	return top.WithOwnGroups(append(views, top))
}

func (a *app) resolveRoomIPs(ctx context.Context) (speakerIP, coordinatorIP string, err error) {
	top, err := a.targetTopology(ctx, a.flags.Name)
	if err != nil {
		if ctx.Err() != nil {
			return "", "", ctx.Err()
		}
		if ip := strings.TrimSpace(a.flags.IP); ip != "" {
			return ip, ip, nil
		}
		return "", "", err
	}
	if ip := strings.TrimSpace(a.flags.IP); ip != "" {
		return ip, coordinatorFor(top, ip), nil
	}
	room, err := top.FindRoom(a.target())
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

func (a *app) coordinatorClient(ctx context.Context) (*sonos.Client, error) {
	_, ip, err := a.resolveRoomIPs(ctx)
	if err != nil {
		return nil, err
	}
	return a.newClient(ip, a.flags.Timeout), nil
}

func (a *app) targetTopology(ctx context.Context, names ...string) (sonos.Topology, error) {
	if err := a.validateTarget(); err != nil {
		return sonos.Topology{}, err
	}
	return a.topology(ctx, names...)
}
