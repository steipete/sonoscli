package sonos

import (
	"cmp"
	"encoding/xml"
	"errors"
	"io"
	"strings"
)

type DIDLItem struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	URI         string `json:"uri"`
	Class       string `json:"class,omitempty"`
	Artist      string `json:"artist,omitempty"`
	Album       string `json:"album,omitempty"`
	AlbumArtURI string `json:"albumArtURI,omitempty"`
	ResMD       string `json:"resMD,omitempty"`
	serviceDesc string
}

type didlElement struct {
	XMLName  xml.Name
	Attrs    []xml.Attr    `xml:",any,attr"`
	Text     string        `xml:",chardata"`
	Children []didlElement `xml:",any"`
}

func ParseDIDLItems(didlXML string) ([]DIDLItem, error) {
	dec := xml.NewDecoder(strings.NewReader(strings.TrimSpace(didlXML)))
	var items []DIDLItem
	for {
		var doc didlElement
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			return items, nil
		}
		if err != nil {
			return nil, err
		}
		items = doc.items(items)
	}
}

func (e didlElement) items(items []DIDLItem) []DIDLItem {
	if !strings.EqualFold(e.XMLName.Local, "item") && !strings.EqualFold(e.XMLName.Local, "container") {
		for _, child := range e.Children {
			items = child.items(items)
		}
		return items
	}
	it := DIDLItem{ID: strings.TrimSpace(attribute(e.Attrs, "id"))}
	for _, field := range e.Children {
		value := strings.TrimSpace(field.Text)
		switch strings.ToLower(field.XMLName.Local) {
		case "title":
			it.Title = cmp.Or(it.Title, value)
		case "res":
			it.URI = cmp.Or(it.URI, value)
		case "resmd":
			it.ResMD = cmp.Or(it.ResMD, value)
		case "class":
			it.Class = cmp.Or(it.Class, value)
		case "desc":
			if attribute(field.Attrs, "id") == "cdudn" {
				it.serviceDesc = cmp.Or(it.serviceDesc, value)
			}
		case "artist", "creator":
			it.Artist = cmp.Or(it.Artist, value)
		case "album":
			it.Album = cmp.Or(it.Album, value)
		case "albumarturi":
			it.AlbumArtURI = cmp.Or(it.AlbumArtURI, value)
		}
	}
	return append(items, it)
}

func buildDIDL(id, parentID, title, content, desc string) string {
	return `<DIDL-Lite xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/" xmlns:r="urn:schemas-rinconnetworks-com:metadata-1-0/" xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/">` +
		`<item id="` + xmlEscapeText(id) + `" parentID="` + xmlEscapeText(parentID) + `" restricted="true">` +
		`<dc:title>` + xmlEscapeText(title) + `</dc:title>` + content +
		`<desc id="cdudn" nameSpace="urn:schemas-rinconnetworks-com:metadata-1-0/">` + xmlEscapeText(desc) + `</desc></item></DIDL-Lite>`
}
