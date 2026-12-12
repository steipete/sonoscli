package cli

import (
	"context"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/scenes"
	"github.com/steipete/sonoscli/internal/sonos"
	"github.com/steipete/sonoscli/internal/spotify"
)

func assertOutput(t *testing.T, cmd *cobra.Command, want string, args ...string) {
	t.Helper()
	got, err := execute(t, cmd, args...)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func assertOutputFormats(t *testing.T, command func(*rootFlags) *cobra.Command, plain, tsv, json string, args ...string) {
	t.Helper()
	for _, test := range []struct{ format, want string }{
		{formatPlain, plain}, {formatTSV, tsv}, {formatJSON, json},
	} {
		t.Run(test.format, func(t *testing.T) {
			flags := &rootFlags{Name: "Office", Timeout: time.Second, Format: test.format}
			assertOutput(t, command(flags), test.want, args...)
		})
	}
}

func TestStatusOutputFormats(t *testing.T) {
	const metadata = `<DIDL-Lite><item id="id"><title>Song</title><artist>Artist</artist><album>Album</album><albumArtURI>/art</albumArtURI><res>x://1</res></item></DIDL-Lite>`
	orig := newStatusClient
	t.Cleanup(func() { newStatusClient = orig })
	newStatusClient = func(context.Context, *rootFlags) (statusClient, error) {
		return &fakeStatusClient{
			dev:       sonos.Device{Name: "Office", IP: "192.0.2.1", UDN: "RINCON_1"},
			transport: sonos.TransportInfo{State: "PLAYING"},
			position:  sonos.PositionInfo{Track: "1", TrackURI: "x://1", TrackMeta: metadata, TrackDuration: "0:03:00", RelTime: "0:00:10"},
			volume:    13,
			mute:      true,
		}, nil
	}

	assertOutputFormats(t, newStatusCmd,
		"Speaker:\tOffice (192.0.2.1)\nUDN:\t\tRINCON_1\nState:\t\tPLAYING\nTrack:\t\t1\nURI:\t\tx://1\nTitle:\t\tSong\nArtist:\t\tArtist\nAlbum:\t\tAlbum\nAlbumArt:\thttp://192.0.2.1:1400/art\nTime:\t\t0:00:10 / 0:03:00\nVolume:\t\t13\nMute:\t\ttrue\n",
		"speaker\tOffice\nip\t192.0.2.1\nudn\tRINCON_1\nstate\tPLAYING\ntrack\t1\nuri\tx://1\ntitle\tSong\nartist\tArtist\nalbum\tAlbum\nalbum_art\thttp://192.0.2.1:1400/art\ntime\t0:00:10\nduration\t0:03:00\nvolume\t13\nmute\ttrue\n",
		`{
  "device": {
    "ip": "192.0.2.1",
    "name": "Office",
    "udn": "RINCON_1",
    "location": ""
  },
  "transport": {
    "State": "PLAYING",
    "Status": "",
    "Speed": ""
  },
  "position": {
    "Track": "1",
    "TrackURI": "x://1",
    "TrackMeta": "\u003cDIDL-Lite\u003e\u003citem id=\"id\"\u003e\u003ctitle\u003eSong\u003c/title\u003e\u003cartist\u003eArtist\u003c/artist\u003e\u003calbum\u003eAlbum\u003c/album\u003e\u003calbumArtURI\u003e/art\u003c/albumArtURI\u003e\u003cres\u003ex://1\u003c/res\u003e\u003c/item\u003e\u003c/DIDL-Lite\u003e",
    "TrackDuration": "0:03:00",
    "RelTime": "0:00:10"
  },
  "nowPlaying": {
    "id": "id",
    "title": "Song",
    "uri": "x://1",
    "artist": "Artist",
    "album": "Album",
    "albumArtURI": "/art"
  },
  "albumArtURL": "http://192.0.2.1:1400/art",
  "volume": 13,
  "mute": true
}
`)
}

func TestQueueAndFavoritesOutputFormats(t *testing.T) {
	item := sonos.DIDLItem{ID: "id", Title: "Song", URI: "x://1"}
	queue := &fakeQueueClient{page: sonos.QueuePage{
		Items: []sonos.QueueItem{{Position: 1, Item: item}}, NumberReturned: 1, TotalMatches: 1, UpdateID: 2,
	}}
	favorites := &fakeFavoritesClient{page: sonos.FavoritesPage{
		Items: []sonos.FavoriteItem{{Position: 1, Item: item}}, NumberReturned: 1, TotalMatches: 1, UpdateID: 2,
	}}
	origQueue, origFavorites := newQueueClient, newFavoritesClient
	t.Cleanup(func() { newQueueClient, newFavoritesClient = origQueue, origFavorites })
	newQueueClient = func(context.Context, *rootFlags) (queueClient, error) { return queue, nil }
	newFavoritesClient = func(context.Context, *rootFlags) (favoritesClient, error) { return favorites, nil }

	const plain = "POS  TITLE  URI\n1    Song   x://1\n"
	const tsv = "1\tSong\tx://1\n"
	const json = `{
  "items": [
    {
      "position": 1,
      "item": {
        "id": "id",
        "title": "Song",
        "uri": "x://1"
      }
    }
  ],
  "numberReturned": 1,
  "totalMatches": 1,
  "updateID": 2
}
`
	t.Run("queue", func(t *testing.T) { assertOutputFormats(t, newQueueListCmd, plain, tsv, json) })
	t.Run("favorites", func(t *testing.T) { assertOutputFormats(t, newFavoritesListCmd, plain, tsv, json) })

	t.Run("tsv cell separators", func(t *testing.T) {
		queue.page.Items[0].Item.Title = "One\tTwo\rThree\nFour"
		flags := &rootFlags{Name: "Office", Format: formatTSV}
		assertOutput(t, newQueueListCmd(flags), "1\tOne Two Three Four\tx://1\n")
	})
}

func TestSceneListOutputFormats(t *testing.T) {
	store := &fakeSceneStore{scenes: map[string]scenes.Scene{
		"Morning": {Name: "Morning", CreatedAt: time.Date(2025, 12, 13, 0, 0, 0, 0, time.UTC)},
	}}
	orig := newSceneStore
	t.Cleanup(func() { newSceneStore = orig })
	newSceneStore = func() (scenes.Store, error) { return store, nil }
	assertOutputFormats(t, newSceneListCmd, "NAME     CREATED\nMorning  2025-12-13T00:00:00Z\n", "Morning\t2025-12-13T00:00:00Z\n", `[
  {
    "name": "Morning",
    "createdAt": "2025-12-13T00:00:00Z"
  }
]
`)
}

func TestSpotifySearchOutputFormats(t *testing.T) {
	orig := newSpotifySearcher
	t.Cleanup(func() { newSpotifySearcher = orig })
	newSpotifySearcher = func(*rootFlags, string, string) (spotifySearcher, error) {
		return &fakeSpotifySearcher{results: []spotify.Result{
			{Type: spotify.TypeTrack, ID: "t1", URI: "spotify:track:t1", Title: "Song 1", Subtitle: "Artist"},
		}}, nil
	}
	assertOutputFormats(t, newSearchSpotifyCmd,
		"INDEX  TYPE   TITLE   DETAILS  URI\n1      track  Song 1  Artist   spotify:track:t1\n",
		"1\ttrack\tSong 1\tArtist\tspotify:track:t1\n", `[
  {
    "type": "track",
    "id": "t1",
    "uri": "spotify:track:t1",
    "url": "",
    "title": "Song 1",
    "subtitle": "Artist"
  }
]
`, "song")
}

func TestSMAPITSV(t *testing.T) {
	fs := newFakeSonosSMAPIServer(t)
	u, err := url.Parse(fs.srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}

	origClient, origStore := newSonosClient, newSMAPITokenStore
	t.Cleanup(func() { newSonosClient, newSMAPITokenStore = origClient, origStore })
	newSonosClient = func(string, time.Duration) *sonos.Client {
		return &sonos.Client{IP: u.Hostname(), Port: port, HTTP: fs.srv.Client()}
	}
	store := &memTokenStore{}
	if err := store.Save("2311", "Sonos_TEST", sonos.SMAPITokenPair{AuthToken: "t", PrivateKey: "k"}); err != nil {
		t.Fatal(err)
	}
	newSMAPITokenStore = func() (sonos.SMAPITokenStore, error) { return store, nil }

	for _, test := range []struct {
		name    string
		command func(*rootFlags) *cobra.Command
		want    string
		args    []string
	}{
		{"services", newSMAPIServicesCmd, "QQ音乐\tAppLink\t23\t5895\t" + fs.srv.URL + "/smapi\nSpotify\tDeviceLink\t2311\t591623\t" + fs.srv.URL + "/smapi\n", nil},
		{"categories", newSMAPICategoriesCmd, "albums\nradio shows\ntracks\n", nil},
		{"search", newSMAPISearchCmd, "1\ttrack\tGareth Emery\tspotify:track:abc\n", []string{"gareth"}},
		{"browse", newSMAPIBrowseCmd, "1\talbum\tAn Album\tspotify:album:zzz\n2\ttrack\tGareth Emery\tspotify:track:abc\n", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			flags := &rootFlags{IP: u.Hostname(), Timeout: time.Second, Format: formatTSV}
			assertOutput(t, test.command(flags), test.want, test.args...)
		})
	}
}

func TestGroupAudioGetTSV(t *testing.T) {
	fake := &fakeGroupAudioClient{groupVolume: 13, groupMute: true}
	orig := newGroupAudioClient
	t.Cleanup(func() { newGroupAudioClient = orig })
	newGroupAudioClient = func(context.Context, *rootFlags) (groupAudioClient, error) { return fake, nil }

	flags := &rootFlags{Name: "Office", Format: formatTSV}
	t.Run("volume", func(t *testing.T) {
		assertOutput(t, newGroupVolumeCmd(flags), "volume\t13\n", "get")
	})
	t.Run("mute", func(t *testing.T) {
		assertOutput(t, newGroupMuteCmd(flags), "mute\ttrue\n", "get")
	})
}
