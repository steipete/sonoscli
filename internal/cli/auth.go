package cli

import "github.com/spf13/cobra"

func newAuthCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "auth",
		Short: "Authentication helpers (grouped)",
		Long:  "Authentication flows for external systems used by Sonos or this CLI.",
	}

	cmd.AddCommand(newAuthSMAPICmd(a))
	return cmd
}

func newAuthSMAPICmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "smapi",
		Short: "Authenticate a Sonos music service (SMAPI DeviceLink/AppLink)",
		Long:  "Authenticate a Sonos music service for SMAPI browsing/search (DeviceLink/AppLink). This is required for some services (e.g. Spotify) before `sonos smapi search` works.",
	}

	cmd.AddCommand(newSMAPIAuthBeginCmd(a))
	cmd.AddCommand(newSMAPIAuthCompleteCmd(a))
	return cmd
}
