package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/steipete/sonoscli/internal/sonos"
)

const (
	radioFolderID      = "/stations/en-US/US/c2Q6..."
	radioFavoriteResMD = `<item id="10fe2064%2Fstations%2Fen-US%2FUS%2Fc2Q6..." parentID="00020000" restricted="true"><dc:title>Trending Now</dc:title><upnp:class>object.container</upnp:class><desc id="cdudn" nameSpace="urn:schemas-rinconnetworks-com:metadata-1-0/">SA_RINCON77575_X_#Svc77575-0-Token</desc></item>`
	radioProgram       = `<mediaMetadata><id>sonos:2997</id><itemType>program</itemType><title>Hit List</title></mediaMetadata>`
	radioStream        = `<mediaMetadata><id>s24940</id><itemType>stream</itemType><title>First Station</title></mediaMetadata>`
)

func TestFavoritesOpenRadioFolder(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		args      []string
		format    string
		favorite  string
		pages     map[int]string
		wantPages int
		wantURI   string
		wantText  string
		wantErr   string
	}{
		{
			name: "by title", args: []string{"trending now"}, wantPages: 1,
			pages:   map[int]string{0: radioPage(0, 2, 3, radioStream+radioProgram)},
			wantURI: "x-sonosapi-stream:s24940?sid=303&flags=8224&sn=0", wantText: "Playing \"First Station\" (1 of 3 in \"Trending Now\")\n",
		},
		{
			name: "by index with item and JSON", args: []string{"--index", "1", "--item", "2"}, format: formatJSON, wantPages: 1,
			pages:   map[int]string{0: radioPage(0, 2, 10, radioStream+radioProgram)},
			wantURI: "x-sonosapi-radio:sonos%3A2997?sid=303&flags=8300&sn=0",
		},
		{
			name: "second page skips nonstation", args: []string{"--index", "1", "--item", "2"}, wantPages: 2,
			pages:   map[int]string{0: radioPage(0, 2, 3, `<mediaMetadata><id>track</id><itemType>track</itemType></mediaMetadata>`+radioStream), 2: radioPage(2, 1, 3, radioProgram)},
			wantURI: "x-sonosapi-radio:sonos%3A2997?sid=303&flags=8300&sn=0", wantText: "Playing \"Hit List\" (2 of 3 in \"Trending Now\")\n",
		},
		{
			name: "out of range", args: []string{"--index", "1", "--item", "3"}, wantPages: 1,
			pages: map[int]string{0: radioPage(0, 2, 2, radioStream+radioProgram)}, wantErr: "--item 3 out of range (folder has 2 playable stations)",
		},
		{
			name: "empty folder", args: []string{"--index", "1"}, wantPages: 1,
			pages: map[int]string{0: radioPage(0, 0, 0, "")}, wantErr: "no playable stations, inspect it with `sonos smapi browse --service \"Sonos Radio\" --id \"" + radioFolderID + "\"`",
		},
		{
			name: "folder with only tracks", args: []string{"--index", "1"}, wantPages: 1,
			pages: map[int]string{0: radioPage(0, 1, 1, `<mediaMetadata><id>track</id><itemType>track</itemType></mediaMetadata>`)}, wantErr: "no playable stations",
		},
		{name: "unknown service", args: []string{"--index", "1"}, favorite: strings.ReplaceAll(radioFavoriteResMD, "77575", "99999"), wantErr: "ServiceType 99999 was not found"},
		{name: "nonfolder with explicit default item", args: []string{"--index", "1", "--item", "1"}, favorite: `<item id="station"><res>x-rincon-mp3radio://example.invalid</res></item>`, wantErr: "--item requires a folder favorite"},
		{name: "nonfolder without URI", args: []string{"--index", "1"}, favorite: `<item id="other"/>`, wantErr: `favorite "Trending Now" has no URI`},
		{name: "invalid item", args: []string{"--index", "1", "--item", "0"}, wantErr: "--item must be at least 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			favorite := tc.favorite
			if favorite == "" {
				favorite = radioFavoriteResMD
			}
			t.Parallel()
			h := newHousehold(t)
			musicServices(h)
			h.office.favorites = []sonos.DIDLItem{{ID: "FV:2/1", Title: "Trending Now", ResMD: favorite}}
			pages := 0
			h.override["getMetadata"] = func(_ *http.Request, body string) (*http.Response, error) {
				pages++
				index, _ := strconv.Atoi(field(body, "index"))
				page, ok := tc.pages[index]
				if !ok || field(body, "id") != radioFolderID {
					t.Error(body)
				}
				return soap("getMetadata", "<getMetadataResult>"+page+"</getMetadataResult>"), nil
			}
			out, err := h.run(t, append([]string{"favorites", "open", "--ip", h.den.ip, "--format", tc.format}, tc.args...)...)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("open: %v, want %q", err, tc.wantErr)
				}
			} else if err != nil {
				t.Fatalf("open: %v", err)
			}
			if got := pages; got != tc.wantPages {
				t.Errorf("SMAPI pages = %d, want %d", got, tc.wantPages)
			}
			if tc.wantURI == "" {
				if h.office.uri != "" || h.office.state == "PLAYING" {
					t.Fatal(h.requests)
				}
				return
			}
			if h.office.uri != tc.wantURI || h.office.state != "PLAYING" || len(h.office.queue) != 0 {
				t.Fatal(h.requests)
			}
			if tc.format != formatJSON {
				if out != tc.wantText {
					t.Errorf("output = %q, want %q", out, tc.wantText)
				}
				return
			}
			var result struct {
				OK       bool
				Action   string
				Favorite sonos.ContentItem
				Selected sonos.SMAPIItem
				Folder   struct {
					ID, Service string
					Total       int
				}
			}
			if err := json.Unmarshal([]byte(out), &result); err != nil || !result.OK || result.Action != "favorites.open" || result.Favorite.Item.Title != "Trending Now" || result.Selected.ID != "sonos:2997" || result.Folder.ID != radioFolderID || result.Folder.Service != "Sonos Radio" || result.Folder.Total != 10 {
				t.Errorf("unexpected folder JSON: %s (%v)", out, err)
			}
		})
	}
}

func TestSMAPIRadioSelection(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"search", "--category", "stations", "hits"}, {"browse", "--id", radioFolderID}} {
		t.Run(args[0], func(t *testing.T) {
			t.Parallel()
			h := newHousehold(t)
			musicServices(h)
			h.office.queue = []sonos.DIDLItem{{Title: "Keep"}}
			h.override["getMetadata"] = func(*http.Request, string) (*http.Response, error) {
				return soap("getMetadata", "<getMetadataResult>"+radioPage(0, 1, 1, radioProgram)+"</getMetadataResult>"), nil
			}
			cmd := append([]string{"smapi"}, args...)
			cmd = append(cmd, "--ip", h.den.ip, "--format", "json", "--service", "Sonos Radio")
			h.fails(t, `radio station "Hit List" cannot be enqueued, use --open`, append(cmd, "--enqueue")...)
			if strings.Contains(strings.Join(h.requests, " "), "Office") {
				t.Fatal(h.requests)
			}
			out := h.must(t, append(cmd, "--open")...)
			if !strings.Contains(out, `"enqueue": false`) || !strings.Contains(out, `"playNow": true`) || h.office.uri != "x-sonosapi-radio:sonos%3A2997?sid=303&flags=8300&sn=0" || h.office.state != "PLAYING" || len(h.office.queue) != 1 || h.office.queue[0].Title != "Keep" {
				t.Fatalf("%s %v", out, h.requests)
			}
		})
	}
}

func radioPage(index, count, total int, items string) string {
	return fmt.Sprintf("<index>%d</index><count>%d</count><total>%d</total>%s", index, count, total, items)
}
