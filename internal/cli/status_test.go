package cli

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/steipete/sonoscli/internal/sonos"
)

type fakeStatusClient struct {
	dev       sonos.Device
	transport sonos.TransportInfo
	position  sonos.PositionInfo
	volume    int
	mute      bool
}

func (f *fakeStatusClient) GetDeviceDescription(ctx context.Context) (sonos.Device, error) {
	return f.dev, nil
}

func (f *fakeStatusClient) GetTransportInfo(ctx context.Context) (sonos.TransportInfo, error) {
	return f.transport, nil
}

func (f *fakeStatusClient) GetPositionInfo(ctx context.Context) (sonos.PositionInfo, error) {
	return f.position, nil
}

func (f *fakeStatusClient) GetVolume(ctx context.Context) (int, error) {
	return f.volume, nil
}

func (f *fakeStatusClient) GetMute(ctx context.Context) (bool, error) {
	return f.mute, nil
}

func TestStatusShowsNowPlayingFields(t *testing.T) {
	flags := &rootFlags{Name: "Office", Timeout: 2 * time.Second}

	didl := `<?xml version="1.0" encoding="utf-8"?>
<DIDL-Lite xmlns:dc="http://purl.org/dc/elements/1.1/"
  xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/"
  xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/">
  <item id="R:0/0/0" parentID="R:0/0" restricted="true">
    <dc:title>Gareth Emery</dc:title>
    <upnp:artist>Gareth Emery</upnp:artist>
    <upnp:album>Some Album</upnp:album>
    <upnp:albumArtURI>/getaa?s=1&amp;u=abc</upnp:albumArtURI>
    <res>https://example.com/stream.mp3</res>
  </item>
</DIDL-Lite>`

	fake := &fakeStatusClient{
		dev: sonos.Device{Name: "Office", IP: "192.168.1.50", UDN: "RINCON_OFFICE1400"},
		transport: sonos.TransportInfo{
			State: "PLAYING",
		},
		position: sonos.PositionInfo{
			Track:         "1",
			TrackURI:      "x-sonos-spotify:spotify%3atrack%3a123?sid=2311&sn=0",
			TrackMeta:     didl,
			RelTime:       "0:00:10",
			TrackDuration: "0:03:00",
		},
		volume: 25,
		mute:   false,
	}

	orig := newStatusClient
	t.Cleanup(func() { newStatusClient = orig })
	newStatusClient = func(ctx context.Context, flags *rootFlags) (statusClient, error) {
		return fake, nil
	}

	cmd := newStatusCmd(flags)
	var out captureWriter
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true

	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	s := out.String()
	if !strings.Contains(s, "Title:\t\tGareth Emery") {
		t.Fatalf("missing title: %s", s)
	}
	if !strings.Contains(s, "Artist:\t\tGareth Emery") {
		t.Fatalf("missing artist: %s", s)
	}
	if !strings.Contains(s, "Album:\t\tSome Album") {
		t.Fatalf("missing album: %s", s)
	}
	if !strings.Contains(s, "AlbumArt:\thttp://192.168.1.50:1400/getaa?s=1&u=abc") {
		t.Fatalf("missing album art url: %s", s)
	}
}

func TestStatusJSONIncludesNowPlaying(t *testing.T) {
	flags := &rootFlags{Name: "Office", Timeout: 2 * time.Second, Format: formatJSON}

	didl := `<DIDL-Lite xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/">
  <item id="R:0/0/0" parentID="R:0/0" restricted="true">
    <dc:title>My Song</dc:title>
    <res>https://example.com/stream.mp3</res>
    <albumArtURI>/getaa?s=1&amp;u=abc</albumArtURI>
  </item>
</DIDL-Lite>`

	fake := &fakeStatusClient{
		dev:       sonos.Device{Name: "Office", IP: "192.168.1.50"},
		transport: sonos.TransportInfo{State: "PLAYING"},
		position:  sonos.PositionInfo{TrackMeta: didl},
		volume:    10,
		mute:      false,
	}

	orig := newStatusClient
	t.Cleanup(func() { newStatusClient = orig })
	newStatusClient = func(ctx context.Context, flags *rootFlags) (statusClient, error) {
		return fake, nil
	}

	cmd := newStatusCmd(flags)
	var out captureWriter
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true

	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	s := out.String()
	if !strings.Contains(s, "\"nowPlaying\"") {
		t.Fatalf("missing nowPlaying: %s", s)
	}
	if !strings.Contains(s, "\"title\": \"My Song\"") {
		t.Fatalf("missing title: %s", s)
	}
	// encoding/json escapes '&' as "\u0026"
	if !strings.Contains(s, "\"albumArtURL\": \"http://192.168.1.50:1400/getaa?s=1") || !strings.Contains(s, "u=abc") {
		t.Fatalf("missing albumArtURL: %s", s)
	}
}

func TestStatusReturnsFirstErrorFromFiveConcurrentReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		connRefused := errors.New("connection refused")
		started := make(chan struct{}, 5)
		release := make(chan struct{})
		stubSonosHTTP(t, func(r *http.Request) (*http.Response, error) {
			if r.URL.Hostname() != testDenIP {
				t.Errorf("status read from %s, want %s", r.URL.Hostname(), testDenIP)
			}
			if !strings.Contains(r.Header.Get("SOAPACTION"), "#GetZoneGroupState") {
				started <- struct{}{}
				<-release
			}
			return nil, connRefused
		})

		cmd := newStatusCmd(&rootFlags{IP: testDenIP, Format: formatJSON, Timeout: time.Second})
		cmd.SetArgs([]string{})
		var out captureWriter
		cmd.SetOut(&out)
		cmd.SetErr(newDiscardWriter())
		done := make(chan error, 1)
		go func() { done <- cmd.ExecuteContext(t.Context()) }()
		synctest.Wait()
		if len(started) != 5 {
			t.Errorf("only %d status reads started before the first read finished", len(started))
		}
		close(release)

		err := <-done
		if !errors.Is(err, connRefused) || !strings.HasPrefix(err.Error(), "get device description:") || strings.Count(err.Error(), connRefused.Error()) != 1 {
			t.Fatalf("status error = %v", err)
		}
		if out.String() != "" {
			t.Fatalf("failed status emitted output: %s", out.String())
		}
	})
}
