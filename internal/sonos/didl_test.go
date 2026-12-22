package sonos

import (
	"slices"
	"testing"
	"time"
)

func TestParseDIDLItems_Minimal(t *testing.T) {
	t.Parallel()

	xml := `<?xml version="1.0"?>
<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/"
  xmlns:dc="http://purl.org/dc/elements/1.1/"
  xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/">
  <item id="Q:0/1" parentID="Q:0" restricted="true">
    <dc:title>Hello</dc:title>
    <upnp:class>object.item.audioItem.musicTrack</upnp:class>
    <res protocolInfo="x-rincon-playlist:*:*:*">x-sonos-spotify:spotify%3atrack%3a123</res>
  </item>
</DIDL-Lite>`

	items, err := ParseDIDLItems(xml)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("unexpected len: %d", len(items))
	}
	if items[0].Title != "Hello" {
		t.Fatalf("unexpected title: %q", items[0].Title)
	}
	if items[0].URI == "" {
		t.Fatalf("expected uri")
	}
	if items[0].Class != "object.item.audioItem.musicTrack" {
		t.Fatalf("unexpected class: %q", items[0].Class)
	}
	if items[0].ID != "Q:0/1" {
		t.Fatalf("unexpected id: %q", items[0].ID)
	}
}

func TestParseDIDLItems_ResMD(t *testing.T) {
	t.Parallel()

	didl := `<DIDL-Lite xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:r="urn:schemas-rinconnetworks-com:metadata-1-0/" xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/">
<item id="FV:2/1" parentID="FV:2" restricted="true">
  <dc:title>Favorite</dc:title>
  <res>x-rincon-mp3radio:http://example.com/stream</res>
  <r:resMD>&lt;DIDL-Lite&gt;&lt;item&gt;&lt;dc:title&gt;X&lt;/dc:title&gt;&lt;/item&gt;&lt;/DIDL-Lite&gt;</r:resMD>
</item>
</DIDL-Lite>`

	items, err := ParseDIDLItems(didl)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 item, got %d", len(items))
	}
	if items[0].ResMD == "" {
		t.Fatalf("expected resMD to be parsed")
	}
	if items[0].ResMD[0] != '<' {
		t.Fatalf("expected unescaped resMD, got: %q", items[0].ResMD)
	}
}

func TestDIDLWireFormat(t *testing.T) {
	t.Parallel()
	const header = `<DIDL-Lite xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/" xmlns:r="urn:schemas-rinconnetworks-com:metadata-1-0/" xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/">`
	const desc = `<desc id="cdudn" nameSpace="urn:schemas-rinconnetworks-com:metadata-1-0/">`
	for _, tc := range []struct{ name, got, item string }{
		{"radio", BuildRadioMeta(" A&B "), `<item id="R:0/0/0" parentID="R:0/0" restricted="true"><dc:title>A&amp;B</dc:title><upnp:class>object.item.audioItem.audioBroadcast</upnp:class>` + desc + "SA_RINCON65031_"},
		{"stream", BuildStreamProxyMeta("", " A&B "), `<item id="sonoscli:stream" parentID="sonoscli" restricted="true"><dc:title>Sonos CLI</dc:title><dc:creator>A&amp;B</dc:creator><upnp:class>object.item.audioItem.audioBroadcast</upnp:class>` + desc + "Sonos CLI"},
		{"track", BuildStreamProxyTrackMeta(" A ", "", "http://x?a&b", 61234*time.Millisecond), `<item id="sonoscli:track" parentID="sonoscli" restricted="true"><dc:title>A</dc:title><dc:creator>Sonos CLI</dc:creator><upnp:class>object.item.audioItem.musicTrack</upnp:class><res protocolInfo="http-get:*:audio/mpeg:*" duration="0:01:01.234">http://x?a&amp;b</res>` + desc + "Sonos CLI"},
		{"spotify", buildShareDIDL(`a"b`, "<X>", "object.item", 2311), `<item id="a&#34;b" parentID="-1" restricted="true"><dc:title>&lt;X&gt;</dc:title><upnp:class>object.item</upnp:class>` + desc + "SA_RINCON2311_X_#Svc2311-0-Token"},
		{"smapi", buildSMAPIDIDL("123", "x&y", "a&b"), `<item id="123" parentID="DUMMY" restricted="true"><dc:title>DUMMY</dc:title><res protocolInfo="DUMMY">x&amp;y</res><upnp:class>object.item</upnp:class>` + desc + "a&amp;b"},
	} {
		if want := header + tc.item + "</desc></item></DIDL-Lite>"; tc.got != want {
			t.Errorf("%s got %s, want %s", tc.name, tc.got, want)
		}
	}
}

func TestDIDLFieldOrder(t *testing.T) {
	t.Parallel()
	items, err := ParseDIDLItems(`<DIDL-Lite xmlns:x="urn:metadata">
 <container ID=" 1 "><x:Title> </x:Title><title> First </title><title>Second</title>
 <creator> A </creator><artist>B</artist><desc id="other">wrong</desc><desc id="cdudn"> svc </desc></container>
 <ITEM id="2"><x:ARTIST>A</x:ARTIST><creator>B</creator><RES> </RES><Res> URI </Res><res>skip</res></ITEM>
 <container id="3"><x:album> Album </x:album><AlbumArtURI> art </AlbumArtURI></container></DIDL-Lite>`)
	want := []DIDLItem{{ID: "1", Title: "First", Artist: "A", serviceDesc: "svc"}, {ID: "2", Artist: "A", URI: "URI"}, {ID: "3", Album: "Album", AlbumArtURI: "art"}}
	if err != nil || !slices.Equal(items, want) {
		t.Fatalf("items = %+v, %v", items, err)
	}
}
