package cli

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/steipete/sonoscli/internal/sonos"
)

const (
	trackXML = `<mediaMetadata><id>spotify:track:abc</id><title>Gareth Emery</title><itemType>track</itemType></mediaMetadata>`
	albumXML = `<mediaCollection><id>spotify:album:zzz</id><title>An Album</title><itemType>album</itemType></mediaCollection>`
)

func musicServices(h *household) {
	h.override["ListAvailableServices"] = func(*http.Request, string) (*http.Response, error) {
		const services = `<Services>
<Service Id="2311" Name="Spotify" SecureUri="https://music.test/smapi"><Policy Auth="DeviceLink"/><Presentation><PresentationMap Uri="https://music.test/pmap"/></Presentation></Service>
<Service Id="23" Name="QQ音乐" SecureUri="https://music.test/smapi"><Policy Auth="AppLink"/><Presentation><PresentationMap Uri="https://music.test/pmap"/></Presentation></Service>
<Service Id="303" Name="Sonos Radio" SecureUri="https://music.test/smapi"><Policy Auth="DeviceLink"/><Presentation><PresentationMap Uri="https://music.test/radio"/></Presentation></Service>
<Service Id="254" Name="TuneIn" SecureUri="https://music.test/smapi"/>
<Service Id="270" Name="TuneIn (New)" SecureUri="https://music.test/smapi"><Policy Auth="AppLink"/></Service>
</Services>`
		return soap("ListAvailableServices", "<AvailableServiceDescriptorList>"+html.EscapeString(services)+"</AvailableServiceDescriptorList>"), nil
	}
	h.override["GET /pmap"] = func(*http.Request, string) (*http.Response, error) {
		return response(200, `<SearchCategories><Category id="tracks" mappedId="search:track"/><Category id="albums" mappedId="search:album"/><Category id="radio&#x9;shows" mappedId="search:radio"/></SearchCategories>`), nil
	}
	h.override["GET /radio"] = func(*http.Request, string) (*http.Response, error) {
		return response(200, `<SearchCategories><Category id="stations" mappedId="search:station"/></SearchCategories>`), nil
	}
	h.override["search"] = func(_ *http.Request, body string) (*http.Response, error) {
		items := trackXML
		switch field(body, "term") {
		case "empty":
			items = ""
		case "qq":
			items = strings.Replace(trackXML, "spotify:track:abc", "SONG:449205:ST", 1)
		case "both":
			items += albumXML
		case "hits":
			items = radioProgram
		}
		return soap("search", "<searchResult>"+items+"</searchResult>"), nil
	}
	h.override["getMetadata"] = func(*http.Request, string) (*http.Response, error) {
		return soap("getMetadata", "<getMetadataResult>"+albumXML+trackXML+"</getMetadataResult>"), nil
	}
}

func TestSMAPIListings(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	musicServices(h)
	for _, tc := range []struct{ cmd, plain, json, tsv string }{
		{"services", "AUTH", "services", "QQ音乐\tAppLink\t23\t5895\thttps://music.test/smapi\nSonos Radio\tDeviceLink\t303\t77575\thttps://music.test/smapi\nSpotify\tDeviceLink\t2311\t591623\thttps://music.test/smapi\nTuneIn\tAnonymous\t254\t65031\thttps://music.test/smapi\nTuneIn (New)\tAppLink\t270\t69127\thttps://music.test/smapi\n"},
		{"categories", "albums", "categories", "albums\nradio shows\ntracks\n"},
		{"search gareth", "INDEX", "result", "1\ttrack\tGareth Emery\tspotify:track:abc\n"},
		{"browse", "spotify:album:zzz", "browse", "1\talbum\tAn Album\tspotify:album:zzz\n2\ttrack\tGareth Emery\tspotify:track:abc\n"},
	} {
		args := strings.Fields("smapi " + tc.cmd)
		if got := h.must(t, args...); !strings.Contains(got, tc.plain) {
			t.Fatal(got)
		}
		if got := h.must(t, append(args, "--format", "json")...); !strings.Contains(got, `"`+tc.json+`":`) || !strings.Contains(got, h.office.ip) {
			t.Fatal(got)
		}
		if got := h.must(t, append(args, "--format", "tsv")...); got != tc.tsv {
			t.Fatalf("%q want %q", got, tc.tsv)
		}
	}
}

func TestSMAPISelection(t *testing.T) {
	t.Parallel()
	for _, line := range []string{"smapi search both --index 1", "smapi browse --index 2"} {
		h := newHousehold(t)
		musicServices(h)
		out := h.must(t, append(strings.Fields(line), "--ip", h.den.ip, "--open", "--format", "json")...)
		if !strings.Contains(out, `"selected":`) || !strings.Contains(out, "spotify:track:abc") || h.office.state != "PLAYING" || len(h.office.queue) != 1 || !strings.Contains(h.office.queue[0].URI, "track%3aabc") {
			t.Fatalf("%s %v", out, h.requests)
		}
		h.fails(t, "--index 3 out of range (got 2 results)", append(strings.Fields(line), "--index", "3", "--name", "Den", "--enqueue")...)
	}
	h := newHousehold(t)
	musicServices(h)
	out := h.must(t, "smapi", "search", "qq", "--service", "QQ", "--enqueue", "--name", "Den", "--format", "json")
	if !strings.Contains(out, `"selected":`) || !strings.Contains(out, "SONG:449205:ST") || len(h.office.queue) != 1 || h.office.state == "PLAYING" {
		t.Fatal(out)
	}
	item := h.office.queue[0]
	if item.URI != "soco://0fffffffSONG%253A449205%253AST?sid=23&sn=0" || !strings.Contains(item.ResMD, `item id="0fffffffSONG%3A449205%3AST"`) || !strings.Contains(item.ResMD, "SA_RINCON5895_") {
		t.Fatal(item)
	}
}

func TestSMAPIResolution(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	musicServices(h)
	h.discoverTopology = func(ctx context.Context, opts sonos.TopologyOptions) (sonos.Topology, error) {
		top, err := h.newClient(h.den.ip, opts.Timeout).GetTopology(ctx)
		if opts.Match == nil || !opts.Match(top) {
			t.Error("should accept first authoritative reply")
		}
		return top, err
	}
	h.must(t, "smapi", "services")
	h.expect(t, "Den GetZoneGroupState", "Den ListAvailableServices")
	h.requests = nil
	h.reject("GetZoneGroupState")
	h.must(t, "smapi", "services", "--ip", " "+h.kitchen.ip+" ")
	h.expect(t, "Kitchen GetZoneGroupState", "Kitchen ListAvailableServices")
}

func TestTuneIn(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	musicServices(h)
	if got := h.must(t, "smapi", "categories", "--service", "TuneIn", "--format", "tsv"); got != "podcasts\nstations\n" {
		t.Fatal(got)
	}
	h.override["search"] = func(_ *http.Request, body string) (*http.Response, error) {
		if !strings.Contains(body, "<id>search:station</id><term>news</term><index>0</index><count>10</count>") {
			t.Error(body)
		}
		return soap("search", "<searchResult>"+radioStream+"</searchResult>"), nil
	}
	if got := h.must(t, "smapi", "search", "news", "--service", "TuneIn", "--category", "stations"); !strings.Contains(got, "First Station") {
		t.Fatal(got)
	}
	h.override["getAppLink"] = func(_ *http.Request, body string) (*http.Response, error) {
		if !strings.Contains(body, "<householdId>Sonos_TEST</householdId><hardware>CLI</hardware><osVersion>1.0</osVersion><sonosAppName>sonoscli</sonosAppName><callbackPath>") {
			t.Error(body)
		}
		return soap("getAppLink", "<getAppLinkResult><authorizeAccount><appUrl>https://music.test/link</appUrl></authorizeAccount></getAppLinkResult>"), nil
	}
	if got := h.must(t, "auth", "smapi", "begin", "--service", "TuneIn (New)"); !strings.Contains(got, "https://music.test/link") {
		t.Fatal(got)
	}
}

func TestAuthSMAPI(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newHousehold(t)
		musicServices(h)
		h.override["getDeviceLinkCode"] = func(*http.Request, string) (*http.Response, error) {
			return soap("getDeviceLinkCode", "<getDeviceLinkCodeResult><linkCode>ABCD</linkCode><regUrl>https://music.test/link</regUrl><linkDeviceId>DEVX</linkDeviceId></getDeviceLinkCodeResult>"), nil
		}
		if got := h.must(t, "auth", "smapi", "begin", "--format", "json"); !strings.Contains(got, `"linkCode": "ABCD"`) {
			t.Fatal(got)
		}
		if got := h.must(t, "smapi", "auth", "begin"); !strings.Contains(got, "--code ABCD --wait 5m --link-device-id DEVX") {
			t.Fatal(got)
		}
		calls := 0
		h.override["getDeviceAuthToken"] = func(*http.Request, string) (*http.Response, error) {
			calls++
			if calls%2 == 1 {
				return response(500, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><faultcode>SOAP-ENV:Server</faultcode><faultstring>NOT_LINKED_RETRY</faultstring></s:Fault></s:Body></s:Envelope>`), nil
			}
			return soap("getDeviceAuthToken", "<getDeviceAuthTokenResult><authToken>linked</authToken></getDeviceAuthTokenResult>"), nil
		}
		args := []string{"auth", "smapi", "complete", "--code", "ABCD", "--wait", "5m"}
		if got := h.must(t, append(args, "--format", "json")...); !strings.Contains(got, `"authToken": "linked"`) || h.stderr.Len() != 0 || calls != 2 {
			t.Fatal(got, calls)
		}
		pair, ok, err := sonos.NewSMAPITokenStore(h.configDir).Load("2311", "Sonos_TEST")
		if err != nil || !ok || pair.AuthToken != "linked" || pair.PrivateKey != "" {
			t.Fatalf("link save: %v, %v", ok, err)
		}
		h.must(t, args...)
		if got := h.stderr.String(); got != "Waiting for linking to complete...\n.\n" {
			t.Fatalf("%q", got)
		}
	})
}

func TestSMAPITokenRefresh(t *testing.T) {
	t.Parallel()
	for _, failSave := range []bool{false, true} {
		t.Run(fmt.Sprintf("failed save=%t", failSave), func(t *testing.T) {
			t.Parallel()
			h := newHousehold(t)
			musicServices(h)
			store := sonos.NewSMAPITokenStore(h.configDir)
			if err := store.Save("2311", "Sonos_TEST", sonos.SMAPITokenPair{AuthToken: "old"}); err != nil {
				t.Fatal(err)
			}
			calls := 0
			h.override["search"] = func(_ *http.Request, body string) (*http.Response, error) {
				calls++
				if calls == 1 {
					var key string
					if failSave {
						key = "key"
						path := filepath.Join(h.configDir, "smapi_tokens.json")
						if err := os.Remove(path); err != nil {
							t.Fatal(err)
						}
						if err := os.Mkdir(path, 0o700); err != nil {
							t.Fatal(err)
						}
					}
					return response(500, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><faultcode>Client.TokenRefreshRequired</faultcode><detail><authToken>new</authToken><privateKey>`+key+`</privateKey></detail></s:Fault></s:Body></s:Envelope>`), nil
				}
				if !strings.Contains(body, "<token>new</token>") {
					t.Error("retry did not use refreshed token")
				}
				return soap("search", "<searchResult>"+trackXML+"</searchResult>"), nil
			}
			if failSave {
				h.fails(t, "save refreshed SMAPI credentials", "smapi", "search", "song")
				if calls != 1 {
					t.Fatal("retry after failed save")
				}
				return
			}
			h.must(t, "smapi", "search", "song")
			pair, ok, err := store.Load("2311", "Sonos_TEST")
			if err != nil || !ok || pair.AuthToken != "new" || pair.PrivateKey != "" || calls != 2 {
				t.Fatalf("refreshed credentials missing: %v, calls %d", err, calls)
			}
		})
	}
}
