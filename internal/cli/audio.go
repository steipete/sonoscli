package cli

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/sonos"
)

type audioTarget struct {
	client *sonos.Client
	group  bool
	data   map[string]any
}

func (a *app) audio(ctx context.Context, group bool) (audioTarget, error) {
	speaker, coord, err := a.resolveRoomIPs(ctx)
	if err != nil {
		return audioTarget{}, err
	}
	ip := coord
	data := map[string]any{}
	if !group {
		ip = speaker
		data["speakerIP"] = speaker
		data["coordinatorIP"] = coord
	}
	return audioTarget{a.newClient(ip, a.flags.Timeout), group, data}, nil
}

func (a *app) writeAudio(cmd *cobra.Command, target audioTarget, key, action string, value any) error {
	target.data[key] = value
	if action != "get" {
		if target.group {
			key = "group." + key
		}
		return a.writeOK(cmd, key+"."+action, target.data)
	}
	if a.isJSON() {
		return writeJSON(cmd, target.data)
	}
	if !target.group && a.isTSV() {
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s\t", key)
	}
	_, _ = fmt.Fprintln(cmd.OutOrStdout(), value)
	return nil
}

func newVolumeCmd(a *app, group bool) *cobra.Command {
	label := "volume"
	long := "Controls RenderingControl volume on the target room (0-100)."
	if group {
		label = "group volume"
		long = "Controls GroupRenderingControl group volume on the group coordinator (0-100)."
	}
	cmd := &cobra.Command{Use: "volume", Short: "Get or set " + label, Long: long}
	run := func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		var volume int
		if cmd.Name() == "set" {
			v, err := strconv.Atoi(args[0])
			if err != nil || v < 0 || v > 100 {
				return fmt.Errorf("volume must be an integer from 0 to 100: %q", args[0])
			}
			volume = v
		}
		target, err := a.audio(ctx, group)
		if err != nil {
			return err
		}
		get, set := target.client.GetVolume, target.client.SetVolume
		if group {
			get, set = target.client.GetGroupVolume, target.client.SetGroupVolume
		}
		if cmd.Name() == "set" {
			err = set(ctx, volume)
		} else {
			volume, err = get(ctx)
		}
		if err != nil {
			return err
		}
		return a.writeAudio(cmd, target, "volume", cmd.Name(), volume)
	}
	cmd.AddCommand(&cobra.Command{Use: "get", Short: "Get " + label, RunE: run},
		&cobra.Command{Use: "set <0-100>", Short: "Set " + label, Args: cobra.ExactArgs(1), RunE: run})
	return cmd
}

func newMuteCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "mute <on|off|toggle|get>",
		Short: "Get or set mute",
		Long:  "Controls RenderingControl mute on the target room.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			action := strings.ToLower(args[0])
			switch action {
			case "on", "off", "toggle", "get":
				return a.mute(cmd, false, action, action == "on")
			default:
				return errors.New("expected on|off|toggle|get")
			}
		},
	}
}

func newGroupMuteCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "mute", Short: "Get or set group mute", Long: "Controls GroupRenderingControl group mute on the group coordinator."}
	run := func(cmd *cobra.Command, args []string) error {
		mute := cmd.Name() == "on"
		if cmd.Name() == "set" {
			switch args[0] {
			case "on", "true", "1":
				mute = true
			case "off", "false", "0":
				mute = false
			default:
				return errors.New("invalid value: " + args[0])
			}
		}
		return a.mute(cmd, true, cmd.Name(), mute)
	}
	cmd.AddCommand(
		&cobra.Command{Use: "get", Short: "Get group mute", RunE: run},
		&cobra.Command{Use: "on", Short: "Mute the whole group", RunE: run},
		&cobra.Command{Use: "off", Short: "Unmute the whole group", RunE: run},
		&cobra.Command{Use: "toggle", Short: "Toggle group mute", RunE: run},
		&cobra.Command{Use: "set <on|off|true|false|1|0>", Short: "Set group mute", Args: cobra.ExactArgs(1), Hidden: true, RunE: run},
	)
	return cmd
}

func (a *app) mute(cmd *cobra.Command, group bool, action string, mute bool) error {
	ctx := cmd.Context()
	target, err := a.audio(ctx, group)
	if err != nil {
		return err
	}
	get, set := target.client.GetMute, target.client.SetMute
	if group {
		get, set = target.client.GetGroupMute, target.client.SetGroupMute
	}
	if action == "get" || action == "toggle" {
		mute, err = get(ctx)
		if err != nil {
			return err
		}
		if action == "toggle" {
			mute = !mute
		}
	}
	if action != "get" {
		if err := set(ctx, mute); err != nil {
			return err
		}
	}
	return a.writeAudio(cmd, target, "mute", action, mute)
}
