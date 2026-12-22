package cli

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestStatusReturnsFirstErrorFromFiveConcurrentReads(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newHousehold(t)
		refused := errors.New("connection refused")
		for _, action := range []string{"GET /xml/device_description.xml", "GetTransportInfo", "GetPositionInfo", "GetVolume", "GetMute"} {
			h.override[action] = func(r *http.Request, _ string) (*http.Response, error) {
				if r.URL.Hostname() != h.office.ip {
					t.Error(r.URL)
				}
				<-time.After(time.Second)
				return nil, refused
			}
		}
		start := time.Now()
		out, err := h.run(t, "status", "--ip", h.den.ip, "--format", "json")
		if time.Since(start) != time.Second || len(h.requests) != 6 || out != "" || !errors.Is(err, refused) || !strings.HasPrefix(err.Error(), "get device description:") || strings.Count(err.Error(), refused.Error()) != 1 {
			t.Fatalf("%s: %v %q %v", time.Since(start), h.requests, out, err)
		}
	})
}

func TestStatusAlbumArt(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	h.office.meta = `<DIDL-Lite><item id="1"><title>My Song</title><albumArtURI>/getaa?s=1&amp;u=abc</albumArtURI></item></DIDL-Lite>`
	if got := h.must(t, "status", "--name", "Den"); !strings.Contains(got, "AlbumArt:\thttp://192.0.2.1:1400/getaa?s=1&u=abc") {
		t.Fatal(got)
	}
	out := h.must(t, "now", "--name", "Den", "--format", "json")
	if !strings.Contains(out, `"title": "My Song"`) || !strings.Contains(out, `"albumArtURL": "http://192.0.2.1:1400/getaa?s=1\u0026u=abc"`) {
		t.Fatal(out)
	}
}
