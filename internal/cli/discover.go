package cli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/sonos"
)

func newDiscoverCmd(a *app) *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:   "discover",
		Short: "Discover Sonos speakers on the local network",
		Long:  "Queries SSDP responders for the zone topology and selects the view speakers agree on. Falls back to a local subnet scan, then to SSDP device descriptions if topology is unavailable.",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			devices, err := a.discover(ctx, sonos.DiscoverOptions{
				Timeout:          a.flags.Timeout,
				IncludeInvisible: all,
			})
			if err != nil {
				return err
			}

			if devices == nil {
				devices = []sonos.Device{}
			}

			if a.isJSON() {
				return writeJSON(cmd, devices)
			}
			if len(devices) == 0 {
				return errors.New("no speakers found (try increasing --timeout)")
			}
			for _, d := range devices {
				if a.isTSV() {
					if err := writeTSVRow(cmd.OutOrStdout(), d.Name, d.IP, d.UDN); err != nil {
						return err
					}
				} else if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\t%s\n", d.Name, d.IP, d.UDN); err != nil {
					return err
				}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "Include invisible/bonded devices (advanced)")
	return cmd
}
