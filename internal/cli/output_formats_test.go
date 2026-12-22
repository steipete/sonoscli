package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/steipete/sonoscli/internal/scenes"
	"github.com/steipete/sonoscli/internal/sonos"
)

func assertOutputFormats(t *testing.T, h *household, command, plain, tsv, json string) {
	t.Helper()
	for format, want := range map[string]string{"plain": plain, "tsv": tsv, "json": json} {
		out := h.must(t, append(strings.Fields(command), "--name", "Office", "--format", format)...)
		if out != want {
			t.Errorf("%s %s got %q want %q", command, format, out, want)
		}
	}
}

func TestStatusOutputFormats(t *testing.T) {
	const metadata = `<DIDL-Lite><item id="id"><title>Song</title><artist>Artist</artist><album>Album</album><albumArtURI>/art</albumArtURI><res>x://1</res></item></DIDL-Lite>`
	t.Parallel()
	h := newHousehold(t)
	h.office.state, h.office.track, h.office.uri, h.office.meta, h.office.mute = "PLAYING", "1", "x://1", metadata, true
	assertOutputFormats(t, h, "status",
		"Speaker:\tOffice (192.0.2.1)\nUDN:\t\tRINCON_1\nState:\t\tPLAYING\nTrack:\t\t1\nURI:\t\tx://1\nTitle:\t\tSong\nArtist:\t\tArtist\nAlbum:\t\tAlbum\nAlbumArt:\thttp://192.0.2.1:1400/art\nTime:\t\t0:00:10 / 0:03:00\nVolume:\t\t13\nMute:\t\ttrue\n",
		"speaker\tOffice\nip\t192.0.2.1\nudn\tRINCON_1\nstate\tPLAYING\ntrack\t1\nuri\tx://1\ntitle\tSong\nartist\tArtist\nalbum\tAlbum\nalbum_art\thttp://192.0.2.1:1400/art\ntime\t0:00:10\nduration\t0:03:00\nvolume\t13\nmute\ttrue\n",
		`{
  "device": {
    "ip": "192.0.2.1",
    "name": "Office",
    "udn": "RINCON_1",
    "location": "http://192.0.2.1:1400/xml/device_description.xml"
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
	t.Parallel()
	h := newHousehold(t)
	h.office.queue = []sonos.DIDLItem{item}
	h.office.favorites = []sonos.DIDLItem{item}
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
	assertOutputFormats(t, h, "queue list", plain, tsv, json)
	assertOutputFormats(t, h, "favorites list", plain, tsv, json)
	h.office.queue[0].Title = "One\tTwo\rThree\nFour"
	if got := h.must(t, "queue", "list", "--name", "Office", "--format", "tsv"); got != "1\tOne Two Three Four\tx://1\n" {
		t.Fatalf("%q", got)
	}
}

func TestSceneListOutputFormats(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	if err := scenes.NewStore(h.configDir).Put(scenes.Scene{Name: "Morning", CreatedAt: time.Date(2025, 12, 13, 0, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatal(err)
	}
	assertOutputFormats(t, h, "scene list", "NAME     CREATED\nMorning  2025-12-13T00:00:00Z\n", "Morning\t2025-12-13T00:00:00Z\n", `[
  {
    "name": "Morning",
    "createdAt": "2025-12-13T00:00:00Z"
  }
]
`)
}

func TestSpotifySearchOutputFormats(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	spotifyWeb(h)
	assertOutputFormats(t, h, "search spotify song --client-id fake --client-secret fake",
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
`)
}
