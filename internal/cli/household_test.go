package cli

import (
	"bytes"
	"context"
	"fmt"
	"html"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/steipete/sonoscli/internal/sonos"
)

type room struct {
	name, ip, uuid, coordinator string
	hidden                      bool
	volume                      int
	mute                        bool
	state, uri, meta, track     string
	queue, favorites            []sonos.DIDLItem
}

type household struct {
	app
	rooms                []*room
	office, den, kitchen *room
	mu                   sync.Mutex
	requests             []string
	override             map[string]func(*http.Request, string) (*http.Response, error)
	stderr               bytes.Buffer
}

func newHousehold(t *testing.T) *household {
	t.Helper()
	h := &household{override: make(map[string]func(*http.Request, string) (*http.Response, error))}
	for i, name := range []string{"Office", "Den", "Kitchen"} {
		id := fmt.Sprintf("RINCON_%d", i+1)
		h.rooms = append(h.rooms, &room{name: name, ip: fmt.Sprintf("192.0.2.%d", i+1), uuid: id, coordinator: id, volume: 13, state: "STOPPED"})
	}
	h.office, h.den, h.kitchen = h.rooms[0], h.rooms[1], h.rooms[2]
	h.den.coordinator = h.office.uuid
	h.configDir = t.TempDir()
	h.cacheDir = t.TempDir()
	h.completionDir = h.cacheDir
	h.newClient = func(ip string, d time.Duration) *sonos.Client {
		c := sonos.NewClient(ip, d)
		c.HTTP.Transport = h
		return c
	}
	h.discoverTopology = func(ctx context.Context, opts sonos.TopologyOptions) (sonos.Topology, error) {
		return h.newClient(h.office.ip, opts.Timeout).GetTopology(ctx)
	}
	h.discover = func(_ context.Context, opts sonos.DiscoverOptions) ([]sonos.Device, error) {
		var devs []sonos.Device
		for _, r := range h.rooms {
			if !r.hidden || opts.IncludeInvisible {
				devs = append(devs, sonos.Device{Name: r.name, IP: r.ip, UDN: r.uuid})
			}
		}
		return devs, nil
	}
	h.localIP = func(context.Context, string) (string, error) { return "192.0.2.25", nil }
	h.spotifyHTTP = &http.Client{Transport: h}
	return h
}

func (h *household) run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root, err := h.root()
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	h.stderr.Reset()
	root.SetArgs(args)
	root.SetOut(&out)
	root.SetErr(&h.stderr)
	err = root.ExecuteContext(t.Context())
	return out.String(), err
}

func (h *household) must(t *testing.T, args ...string) string {
	t.Helper()
	out, err := h.run(t, args...)
	if err != nil {
		t.Fatalf("%v: %v (requests %v)", args, err, h.requests)
	}
	return out
}

func (h *household) fails(t *testing.T, want string, args ...string) {
	t.Helper()
	if out, err := h.run(t, args...); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("%v: got %q, %v, want error containing %q", args, out, err, want)
	}
}

func (h *household) expect(t *testing.T, want ...string) {
	t.Helper()
	if !slices.Equal(h.requests, want) {
		t.Fatalf("requests %q, want %q", h.requests, want)
	}
}

func response(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Status: fmt.Sprintf("%d %s", code, http.StatusText(code)), Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func soap(action, fields string) *http.Response {
	return response(200, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><`+action+"Response>"+fields+"</"+action+"Response></s:Body></s:Envelope>")
}

func (h *household) reject(action string) {
	h.override[action] = func(*http.Request, string) (*http.Response, error) {
		return response(500, "<UPnPError><errorCode>701</errorCode><errorDescription>busy</errorDescription></UPnPError>"), nil
	}
}

func field(body, key string) string {
	_, s, _ := strings.Cut(body, "<"+key+">")
	v, _, _ := strings.Cut(s, "</"+key+">")
	return html.UnescapeString(v)
}

func (h *household) RoundTrip(req *http.Request) (*http.Response, error) {
	var body string
	if req.Body != nil {
		defer func() { _ = req.Body.Close() }()
		b, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		body = string(b)
	}
	host := req.URL.Hostname()
	var speaker *room
	label := host
	for _, r := range h.rooms {
		if r.ip == host {
			speaker = r
			label = r.name
			break
		}
	}
	urn, action, ok := strings.Cut(strings.Trim(req.Header.Get("SOAPACTION"), `"`), "#")
	if !ok {
		action = req.Method + " " + req.URL.Path
	} else if service := actionService(action); speaker != nil && (req.Method != http.MethodPost || urn != "urn:schemas-upnp-org:service:"+service+":1" || !strings.HasSuffix(req.URL.Path, "/"+service+"/Control")) {
		return nil, fmt.Errorf("%s does not accept %s %s for %s#%s", service, req.Method, req.URL.Path, urn, action)
	}
	line := label + " " + action
	for _, key := range []string{"DesiredVolume", "DesiredMute", "CurrentURI", "Unit", "Target", "ObjectID", "StartingIndex", "RequestedCount"} {
		if value := field(body, key); value != "" {
			line += " " + value
		}
	}
	h.mu.Lock()
	h.requests = append(h.requests, line)
	h.mu.Unlock()
	if fn := h.override[action]; fn != nil {
		if resp, err := fn(req, body); resp != nil || err != nil {
			return resp, err
		}
	}
	if speaker == nil {
		return nil, fmt.Errorf("unexpected request: %s", line)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.answer(speaker, action, body)
}

func actionService(action string) string {
	switch action {
	case "GetZoneGroupState":
		return "ZoneGroupTopology"
	case "GetVolume", "SetVolume", "GetMute", "SetMute":
		return "RenderingControl"
	case "GetGroupVolume", "SetGroupVolume", "SnapshotGroupVolume", "GetGroupMute", "SetGroupMute":
		return "GroupRenderingControl"
	case "Browse":
		return "ContentDirectory"
	case "ListAvailableServices":
		return "MusicServices"
	case "GetHouseholdID":
		return "DeviceProperties"
	case "GetString":
		return "SystemProperties"
	default:
		return "AVTransport"
	}
}

func (h *household) answer(r *room, action, body string) (*http.Response, error) {
	var fields string
	switch action {
	case "GET /xml/device_description.xml":
		return response(200, "<root><device><manufacturer>Sonos</manufacturer><roomName>"+html.EscapeString(r.name)+"</roomName><UDN>uuid:"+r.uuid+"</UDN></device></root>"), nil
	case "GetZoneGroupState":
		fields = "<ZoneGroupState>" + html.EscapeString(h.topologyXML()) + "</ZoneGroupState>"
	case "GetVolume", "GetGroupVolume":
		fields = fmt.Sprintf("<CurrentVolume>%d</CurrentVolume>", r.volume)
	case "GetMute", "GetGroupMute":
		fields = "<CurrentMute>0</CurrentMute>"
		if r.mute {
			fields = "<CurrentMute>1</CurrentMute>"
		}
	case "SetVolume", "SetGroupVolume", "SetMute", "SetGroupMute":
		for _, m := range h.rooms {
			if m == r || (strings.HasPrefix(action, "SetGroup") && m.coordinator == r.uuid) {
				if strings.HasSuffix(action, "Mute") {
					m.mute = field(body, "DesiredMute") == "1"
				} else {
					m.volume, _ = strconv.Atoi(field(body, "DesiredVolume"))
				}
			}
		}
	case "SnapshotGroupVolume", "Next", "Previous":
	case "GetTransportInfo":
		fields = "<CurrentTransportState>" + r.state + "</CurrentTransportState>"
	case "GetPositionInfo":
		fields = "<Track>" + r.track + "</Track><TrackURI>" + html.EscapeString(r.uri) + "</TrackURI><TrackMetaData>" + html.EscapeString(r.meta) + "</TrackMetaData><TrackDuration>0:03:00</TrackDuration><RelTime>0:00:10</RelTime>"
	case "SetAVTransportURI":
		r.uri, r.meta = field(body, "CurrentURI"), field(body, "CurrentURIMetaData")
		if id, ok := strings.CutPrefix(r.uri, "x-rincon:"); ok {
			r.coordinator = id
		}
	case "BecomeCoordinatorOfStandaloneGroup":
		r.coordinator = r.uuid
	case "Play":
		r.state = "PLAYING"
	case "Pause":
		r.state = "PAUSED_PLAYBACK"
	case "Stop":
		r.state = "STOPPED"
	case "Seek":
		r.track = field(body, "Target")
	case "RemoveAllTracksFromQueue":
		r.queue = nil
	case "RemoveTrackFromQueue":
		pos, _ := strconv.Atoi(strings.TrimPrefix(field(body, "ObjectID"), "Q:0/"))
		r.queue = slices.Delete(r.queue, pos-1, pos)
	case "AddURIToQueue":
		r.queue = append(r.queue, sonos.DIDLItem{URI: field(body, "EnqueuedURI"), ResMD: field(body, "EnqueuedURIMetaData")})
		fields = fmt.Sprintf("<FirstTrackNumberEnqueued>%d</FirstTrackNumberEnqueued>", len(r.queue))
	case "Browse":
		items := r.queue
		if field(body, "ObjectID") == "FV:2" {
			items = r.favorites
		}
		start, _ := strconv.Atoi(field(body, "StartingIndex"))
		count, _ := strconv.Atoi(field(body, "RequestedCount"))
		page := items[min(start, len(items)):min(len(items), start+count)]
		var result strings.Builder
		for _, item := range page {
			fmt.Fprintf(&result, `<item id="%s"><title>%s</title><res>%s</res><resMD>%s</resMD></item>`, item.ID, html.EscapeString(item.Title), html.EscapeString(item.URI), html.EscapeString(item.ResMD))
		}
		fields = fmt.Sprintf("<Result>%s</Result><NumberReturned>%d</NumberReturned><TotalMatches>%d</TotalMatches><UpdateID>2</UpdateID>", html.EscapeString("<DIDL-Lite>"+result.String()+"</DIDL-Lite>"), len(page), len(items))
	case "GetHouseholdID":
		fields = "<CurrentHouseholdID>Sonos_TEST</CurrentHouseholdID>"
	case "GetString":
		fields = "<StringValue>RINCON_DEVICEID</StringValue>"
	default:
		return nil, fmt.Errorf("unexpected %s on %s", action, r.name)
	}
	return soap(action, fields), nil
}

func (h *household) topologyXML() string {
	var b strings.Builder
	b.WriteString("<ZoneGroupState><ZoneGroups>")
	for _, c := range h.rooms {
		if c.coordinator != c.uuid {
			continue
		}
		fmt.Fprintf(&b, `<ZoneGroup Coordinator="%s" ID="G%s">`, c.uuid, c.uuid)
		for _, r := range h.rooms {
			if r.coordinator != c.uuid {
				continue
			}
			hidden := 0
			if r.hidden {
				hidden = 1
			}
			fmt.Fprintf(&b, `<ZoneGroupMember ZoneName="%s" UUID="%s" Location="http://%s:1400/xml/device_description.xml" Invisible="%d"/>`, html.EscapeString(r.name), r.uuid, r.ip, hidden)
		}
		b.WriteString("</ZoneGroup>")
	}
	return b.String() + "</ZoneGroups></ZoneGroupState>"
}
