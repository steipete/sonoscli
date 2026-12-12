package cli

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/steipete/sonoscli/internal/sonos"
)

const (
	radioFolderID      = "/stations/en-US/US/c2Q6..."
	radioCoordinator   = "127.0.0.2"
	radioFavoriteResMD = `<item id="10fe2064%2Fstations%2Fen-US%2FUS%2Fc2Q6..." parentID="00020000" restricted="true"><dc:title>Trending Now</dc:title><upnp:class>object.container</upnp:class><desc id="cdudn" nameSpace="urn:schemas-rinconnetworks-com:metadata-1-0/">SA_RINCON77575_X_#Svc77575-0-Token</desc></item>`
	radioProgram       = `<mediaMetadata><id>sonos:2997</id><itemType>program</itemType><title>Hit List</title></mediaMetadata>`
	radioStream        = `<mediaMetadata><id>s24940</id><itemType>stream</itemType><title>First Station</title></mediaMetadata>`
)

func TestFavoritesOpenRadioFolder(t *testing.T) {
	for _, tc := range []struct {
		name      string
		args      []string
		format    string
		favorite  string
		pages     map[int]string
		wantPages int32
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
			speaker, calls := newRadioCommandServer(t, favorite, tc.pages)
			stubRadioCommandClients(t, speaker, speaker)
			flags := &rootFlags{IP: speaker.IP, Timeout: time.Second, Format: tc.format}
			out, err := execute(t, newFavoritesOpenCmd(flags), tc.args...)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("open: %v, want %q", err, tc.wantErr)
				}
			} else if err != nil {
				t.Fatalf("open: %v", err)
			}
			if got := calls.pages.Load(); got != tc.wantPages {
				t.Errorf("SMAPI pages = %d, want %d", got, tc.wantPages)
			}
			if tc.wantURI == "" {
				if calls.actions.Load() != 0 {
					t.Fatalf("failed open made %d playback calls", calls.actions.Load())
				}
				return
			}
			if uri, _ := calls.uri.Load().(string); uri != tc.wantURI || calls.actions.Load() != 2 {
				t.Fatalf("URI = %q, actions = %d", uri, calls.actions.Load())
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
				Favorite sonos.FavoriteItem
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
	for _, tc := range []struct {
		name string
		cmd  func(*rootFlags) *cobra.Command
		args []string
	}{
		{"search", newSMAPISearchCmd, []string{"--category", "stations", "hits"}},
		{"browse", newSMAPIBrowseCmd, []string{"--id", radioFolderID}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			speaker, _ := newRadioCommandServer(t, "", map[int]string{0: radioPage(0, 1, 1, radioProgram)})
			coordinator, calls := newRadioCommandServer(t, "", nil)
			stubRadioCommandClients(t, speaker, coordinator)
			flags := &rootFlags{IP: speaker.IP, Timeout: time.Second, Format: formatJSON}
			args := append([]string{"--service", "Sonos Radio"}, tc.args...)
			_, err := execute(t, tc.cmd(flags), append(args, "--enqueue")...)
			if err == nil || !strings.Contains(err.Error(), `radio station "Hit List"`) || !strings.Contains(err.Error(), "--open") {
				t.Fatalf("enqueue: %v", err)
			}
			if calls.requests.Load() != 0 {
				t.Fatalf("enqueue sent %d requests to playback speaker", calls.requests.Load())
			}
			out, err := execute(t, tc.cmd(flags), append(args, "--open")...)
			var result struct {
				Action struct {
					Enqueue *bool
					PlayNow bool
				}
			}
			if err != nil || json.Unmarshal([]byte(out), &result) != nil || result.Action.Enqueue == nil || *result.Action.Enqueue || !result.Action.PlayNow {
				t.Fatalf("open: %v, output: %s", err, out)
			}
			if calls.requests.Load() != 2 || calls.actions.Load() != 2 {
				t.Fatalf("open sent %d requests to playback speaker, %d playback actions", calls.requests.Load(), calls.actions.Load())
			}
		})
	}
}

type radioCommandCalls struct {
	requests atomic.Int32
	pages    atomic.Int32
	actions  atomic.Int32
	uri      atomic.Value
}

func stubRadioCommandClients(t *testing.T, speaker, coordinator *sonos.Client) {
	t.Helper()
	oldClient, oldStore := newSonosClient, newSMAPITokenStore
	t.Cleanup(func() { newSonosClient, newSMAPITokenStore = oldClient, oldStore })
	newSonosClient = func(ip string, _ time.Duration) *sonos.Client {
		if ip == radioCoordinator {
			return coordinator
		}
		return speaker
	}
	newSMAPITokenStore = func() (sonos.SMAPITokenStore, error) { return &memTokenStore{}, nil }
}

func newRadioCommandServer(t *testing.T, favorite string, pages map[int]string) (*sonos.Client, *radioCommandCalls) {
	t.Helper()
	calls := &radioCommandCalls{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.requests.Add(1)
		action := strings.Trim(r.Header.Get("SOAPACTION"), `"`)
		_, method, _ := strings.Cut(action, "#")
		switch method {
		case "GetZoneGroupState":
			zone := `<ZoneGroups><ZoneGroup Coordinator="COORD" ID="group"><ZoneGroupMember ZoneName="Coordinator" UUID="COORD" Location="http://` + radioCoordinator + `:1400/"/><ZoneGroupMember ZoneName="Speaker" UUID="ROOM" Location="http://` + r.Host + `/"/></ZoneGroup></ZoneGroups>`
			radioSOAP(w, method, "<ZoneGroupState>"+radioEscapeXML(zone)+"</ZoneGroupState>")
		case "Browse":
			didl := `<DIDL-Lite><item id="FV:2/1"><dc:title>Trending Now</dc:title><r:resMD>` + radioEscapeXML(favorite) + `</r:resMD></item></DIDL-Lite>`
			radioSOAP(w, method, "<Result>"+radioEscapeXML(didl)+"</Result><NumberReturned>1</NumberReturned><TotalMatches>1</TotalMatches>")
		case "ListAvailableServices":
			descriptor := `<Services><Service Id="303" Name="Sonos Radio" SecureUri="http://` + r.Host + `/smapi"><Policy Auth="DeviceLink"/><Presentation><PresentationMap Uri="http://` + r.Host + `/pmap"/></Presentation></Service></Services>`
			radioSOAP(w, method, "<AvailableServiceDescriptorList>"+radioEscapeXML(descriptor)+"</AvailableServiceDescriptorList>")
		case "GetHouseholdID":
			radioSOAP(w, method, "<CurrentHouseholdID>Sonos_TEST</CurrentHouseholdID>")
		case "GetString":
			radioSOAP(w, method, "<StringValue>DEVICE</StringValue>")
		case "getMetadata", "search", "SetAVTransportURI":
			var req struct {
				Body struct {
					Method struct {
						ID    string `xml:"id"`
						Index int    `xml:"index"`
						URI   string `xml:"CurrentURI"`
					} `xml:",any"`
				} `xml:"Body"`
			}
			if err := xml.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			args := req.Body.Method
			switch method {
			case "getMetadata":
				calls.pages.Add(1)
				page, ok := pages[args.Index]
				if args.ID != radioFolderID || !ok {
					t.Errorf("unexpected browse of %q at index %d", args.ID, args.Index)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				radioSOAP(w, method, "<getMetadataResult>"+page+"</getMetadataResult>")
			case "search":
				radioSOAP(w, method, "<searchResult>"+radioPage(0, 1, 1, radioProgram)+"</searchResult>")
			case "SetAVTransportURI":
				calls.actions.Add(1)
				calls.uri.Store(args.URI)
				radioSOAP(w, method, "")
			}
		case "Play":
			calls.actions.Add(1)
			radioSOAP(w, method, "")
		default:
			if r.URL.Path == "/pmap" {
				_, _ = io.WriteString(w, `<PresentationMap><SearchCategories><Category id="stations" mappedId="search:station"/></SearchCategories></PresentationMap>`)
				return
			}
			t.Errorf("unexpected request %s %s, action %q", r.Method, r.URL.Path, action)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	return &sonos.Client{IP: u.Hostname(), Port: port, HTTP: srv.Client()}, calls
}

func radioSOAP(w http.ResponseWriter, method, inner string) {
	_, _ = fmt.Fprintf(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><%sResponse>%s</%sResponse></s:Body></s:Envelope>`, method, inner, method)
}

func radioPage(index, count, total int, items string) string {
	return fmt.Sprintf("<index>%d</index><count>%d</count><total>%d</total>%s", index, count, total, items)
}

func radioEscapeXML(s string) string {
	var escaped strings.Builder
	_ = xml.EscapeText(&escaped, []byte(s))
	return escaped.String()
}
