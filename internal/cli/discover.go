package cli

import (
	"errors"
	"fmt"
	"sort"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/sonos"
)

func newDiscoverCmd(flags *rootFlags) *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "discover",
		Short: "Discover Sonos speakers on the local network",
		Long:  "Queries SSDP responders for the zone topology and selects the view speakers agree on. Falls back to a local subnet scan, then to SSDP device descriptions if topology is unavailable.",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			devices, err := sonosDiscover(ctx, sonos.DiscoverOptions{
				Timeout:          flags.Timeout,
				IncludeInvisible: all,
			})
			if err != nil {
				return err
			}

			if devices == nil {
				devices = []sonos.Device{}
			}

			sort.Slice(devices, func(i, j int) bool {
				if devices[i].Name == devices[j].Name {
					return devices[i].IP < devices[j].IP
				}
				return devices[i].Name < devices[j].Name
			})

			if len(devices) == 0 {
				// JSON output has a sensible empty representation (`[]`) for scripts.
				if isJSON(flags) {
					return writeJSON(cmd, devices)
				}
				return errors.New("no speakers found (try increasing --timeout)")
			}

			if isJSON(flags) {
				return writeJSON(cmd, devices)
			}

			for _, d := range devices {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\t%s\n", d.Name, d.IP, d.UDN)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "Include invisible/bonded devices (advanced)")
	return cmd
}
