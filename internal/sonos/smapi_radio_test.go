package sonos

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func TestPlaySMAPIRadio(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		itemType string
		service  MusicServiceDescriptor
		uri      string
		desc     string
	}{
		{"stream", MusicServiceDescriptor{ID: "254", ServiceType: "65031"}, "x-sonosapi-stream:s%3A24%20%26%3C?sid=254&flags=8224&sn=0", "SA_RINCON65031_"},
		{"program", MusicServiceDescriptor{ID: "303", ServiceType: "77575", Auth: MusicServiceAuthDeviceLink}, "x-sonosapi-radio:s%3A24%20%26%3C?sid=303&flags=8300&sn=0", "SA_RINCON77575_X_#Svc77575-0-Token"},
	} {
		t.Run(tc.itemType, func(t *testing.T) {
			t.Parallel()
			const title = "A & B: <Live> Radio"
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				action := strings.TrimSuffix(r.Header.Get("SOAPACTION"), `"`)
				switch n := calls.Add(1); {
				case n == 1 && strings.HasSuffix(action, "#SetAVTransportURI"):
					body, err := ioReadAllLimit(r.Body, 1<<20)
					if err != nil {
						t.Error(err)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					args, err := parseSOAPResponse(body)
					if err != nil || args["CurrentURI"] != tc.uri {
						t.Errorf("CurrentURI: %q, %v", args["CurrentURI"], err)
					}
					items, err := ParseDIDLItems(args["CurrentURIMetaData"])
					if err != nil || len(items) != 1 {
						t.Errorf("invalid DIDL: %v, %v", items, err)
					} else if it := items[0]; it.ID != "0fffffffs%3A24%20%26%3C" || it.Title != title || it.Class != "object.item.audioItem.audioBroadcast" || it.serviceDesc != tc.desc {
						t.Errorf("unexpected DIDL item: %+v", it)
					}
				case n == 2 && strings.HasSuffix(action, "#Play"):
				default:
					t.Errorf("unexpected speaker request %d: %q", n, action)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				_, _ = io.WriteString(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body/></s:Envelope>`)
			}))
			t.Cleanup(srv.Close)
			u, _ := url.Parse(srv.URL)
			port, _ := strconv.Atoi(u.Port())
			c := &Client{IP: u.Hostname(), Port: port, HTTP: srv.Client()}
			item := SMAPIItem{ItemType: tc.itemType, ID: "s:24 &<", Title: title}
			if err := c.PlaySMAPIRadio(t.Context(), tc.service, item); err != nil || calls.Load() != 2 {
				t.Fatalf("PlaySMAPIRadio: %v, speaker requests: %d", err, calls.Load())
			}
		})
	}
}
