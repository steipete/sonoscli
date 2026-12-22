package cli

import (
	"context"
	"fmt"
	"strconv"
	"sync"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/sonos"
)

type statusOutput struct {
	Device      sonos.Device        `json:"device"`
	Transport   sonos.TransportInfo `json:"transport"`
	Position    sonos.PositionInfo  `json:"position"`
	NowPlaying  *sonos.DIDLItem     `json:"nowPlaying,omitempty"`
	AlbumArtURL string              `json:"albumArtURL,omitempty"`
	Volume      int                 `json:"volume"`
	Mute        bool                `json:"mute"`
}

func newStatusCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "status",
		Aliases: []string{"now"},
		Short:   "Show current playback status",
		Long:    "Prints coordinator status (transport state, track URI, time, volume/mute). Parses TrackMetaData when available to show title/artist/album/album art. Use --format json for machine-readable output.",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			c, err := a.coordinatorClient(ctx)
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
			if a.isJSON() {
				return writeJSON(cmd, out)
			}
			return a.writeStatus(cmd, out)
		},
	}
}

func (a *app) writeStatus(cmd *cobra.Command, out statusOutput) error {
	speaker := out.Device.Name
	elapsed := out.Position.RelTime
	if !a.isTSV() {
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
		if a.isTSV() {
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
