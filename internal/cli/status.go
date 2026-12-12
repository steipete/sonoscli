package cli

import (
	"context"
	"fmt"
	"strconv"
	"sync"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/sonos"
)

type statusClient interface {
	GetDeviceDescription(ctx context.Context) (sonos.Device, error)
	GetTransportInfo(ctx context.Context) (sonos.TransportInfo, error)
	GetPositionInfo(ctx context.Context) (sonos.PositionInfo, error)
	GetVolume(ctx context.Context) (int, error)
	GetMute(ctx context.Context) (bool, error)
}

var newStatusClient = func(ctx context.Context, flags *rootFlags) (statusClient, error) {
	return coordinatorClient(ctx, flags)
}

type statusOutput struct {
	Device      sonos.Device        `json:"device"`
	Transport   sonos.TransportInfo `json:"transport"`
	Position    sonos.PositionInfo  `json:"position"`
	NowPlaying  *sonos.DIDLItem     `json:"nowPlaying,omitempty"`
	AlbumArtURL string              `json:"albumArtURL,omitempty"`
	Volume      int                 `json:"volume"`
	Mute        bool                `json:"mute"`
}

func newStatusCmd(flags *rootFlags) *cobra.Command {
	return &cobra.Command{
		Use:          "status",
		Aliases:      []string{"now"},
		Short:        "Show current playback status",
		Long:         "Prints coordinator status (transport state, track URI, time, volume/mute). Parses TrackMetaData when available to show title/artist/album/album art. Use --format json for machine-readable output.",
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateTarget(flags); err != nil {
				return err
			}
			ctx := cmd.Context()
			c, err := newStatusClient(ctx, flags)
			if err != nil {
				return err
			}

			var out statusOutput
			var readErrors [5]error

			var wg sync.WaitGroup
			wg.Go(func() {
				readErrors[0] = readStatusField(ctx, "device description", c.GetDeviceDescription, &out.Device)
			})
			wg.Go(func() {
				readErrors[1] = readStatusField(ctx, "transport info", c.GetTransportInfo, &out.Transport)
			})
			wg.Go(func() {
				readErrors[2] = readStatusField(ctx, "position info", c.GetPositionInfo, &out.Position)
			})
			wg.Go(func() {
				readErrors[3] = readStatusField(ctx, "volume", c.GetVolume, &out.Volume)
			})
			wg.Go(func() {
				readErrors[4] = readStatusField(ctx, "mute", c.GetMute, &out.Mute)
			})
			wg.Wait()
			for _, err := range readErrors {
				if err != nil {
					return err
				}
			}

			if np, ok := sonos.ParseNowPlaying(out.Position.TrackMeta); ok {
				out.NowPlaying = &np
				out.AlbumArtURL = sonos.AlbumArtURL(out.Device.IP, np.AlbumArtURI)
			}
			if isJSON(flags) {
				return writeJSON(cmd, out)
			}
			return writeStatus(cmd, flags, out)
		},
	}
}

func writeStatus(cmd *cobra.Command, flags *rootFlags, out statusOutput) error {
	speaker := out.Device.Name
	elapsed := out.Position.RelTime
	if !isTSV(flags) {
		speaker += " (" + out.Device.IP + ")"
		elapsed += " / " + out.Position.TrackDuration
	}

	var track sonos.DIDLItem
	if out.NowPlaying != nil {
		track = *out.NowPlaying
	}
	fields := []struct {
		key, label, value string
		omitEmpty         bool
	}{
		{"speaker", "Speaker:\t", speaker, false},
		{"ip", "", out.Device.IP, false},
		{"udn", "UDN:\t\t", out.Device.UDN, true},
		{"state", "State:\t\t", out.Transport.State, false},
		{"track", "Track:\t\t", out.Position.Track, false},
		{"uri", "URI:\t\t", out.Position.TrackURI, false},
		{"title", "Title:\t\t", track.Title, true},
		{"artist", "Artist:\t\t", track.Artist, true},
		{"album", "Album:\t\t", track.Album, true},
		{"album_art", "AlbumArt:\t", out.AlbumArtURL, true},
		{"time", "Time:\t\t", elapsed, false},
		{"duration", "", out.Position.TrackDuration, false},
		{"volume", "Volume:\t\t", strconv.Itoa(out.Volume), false},
		{"mute", "Mute:\t\t", strconv.FormatBool(out.Mute), false},
	}
	w := cmd.OutOrStdout()
	for _, field := range fields {
		if field.omitEmpty && field.value == "" {
			continue
		}
		if isTSV(flags) {
			if _, err := fmt.Fprintf(w, "%s\t%s\n", field.key, tsvCell.Replace(field.value)); err != nil {
				return err
			}
		} else if field.label != "" {
			if _, err := fmt.Fprintln(w, field.label+field.value); err != nil {
				return err
			}
		}
	}
	return nil
}

func readStatusField[T any](ctx context.Context, field string, read func(context.Context) (T, error), value *T) error {
	result, err := read(ctx)
	if err != nil {
		return fmt.Errorf("get %s: %w", field, err)
	}
	*value = result
	return nil
}
