package cli

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/jsonfile"
	"github.com/steipete/sonoscli/internal/sonos"
)

const nameCompletionCacheTTL = 30 * time.Second

type nameCompletionCacheFile struct {
	UpdatedAt time.Time `json:"updatedAt"`
	Names     []string  `json:"names"`
}

func (a *app) completeName(cmd *cobra.Command, _ []string, prefix string) ([]string, cobra.ShellCompDirective) {
	names := a.roomNames(cmd.Context())
	prefix = strings.ToLower(strings.TrimSpace(prefix))
	filtered := make([]string, 0, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name != "" && strings.HasPrefix(strings.ToLower(name), prefix) {
			filtered = append(filtered, name)
		}
	}
	slices.Sort(filtered)
	return slices.Compact(filtered), cobra.ShellCompDirectiveNoFileComp
}

func (a *app) roomNames(ctx context.Context) []string {
	now := time.Now()
	var cache nameCompletionCacheFile
	path := filepath.Join(a.completionDir, "name-completions.json")
	if a.completionDir != "" && jsonfile.Read(path, &cache) == nil && !cache.UpdatedAt.IsZero() && len(cache.Names) > 0 {
		if now.Sub(cache.UpdatedAt) <= nameCompletionCacheTTL {
			return cache.Names
		}
	} else {
		cache.Names = nil
	}
	timeout := a.flags.Timeout
	if timeout <= 0 || timeout > time.Second {
		timeout = time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	devs, err := a.discover(ctx, sonos.DiscoverOptions{Timeout: timeout})
	if err != nil || len(devs) == 0 {
		return cache.Names // Stale names are better than no completions.
	}
	names := make([]string, 0, len(devs))
	for _, d := range devs {
		if name := strings.TrimSpace(d.Name); name != "" {
			names = append(names, name)
		}
	}
	if a.completionDir != "" && len(names) > 0 {
		_ = jsonfile.Write(path, nameCompletionCacheFile{UpdatedAt: now, Names: names})
	}
	return names
}
