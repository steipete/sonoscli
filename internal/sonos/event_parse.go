package sonos

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"strings"
)

// ParseEvent decodes a UPnP event propertyset payload into a flat map.
// It returns any variables decoded before a parse error.
func ParseEvent(payload []byte) (map[string]string, error) {
	out := map[string]string{}

	dec := xml.NewDecoder(bytes.NewReader(payload))
	for {
		tok, err := dec.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return out, nil
			}
			return out, err
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if strings.EqualFold(start.Name.Local, "LastChange") {
			var raw string
			if err := dec.DecodeElement(&raw, &start); err != nil {
				return out, err
			}
			inner := strings.TrimSpace(raw)
			// DecodeElement already removed the propertyset's XML escaping.
			if strings.HasPrefix(inner, "&lt;") {
				inner = html.UnescapeString(inner)
			}
			if err := parseLastChange(inner, out); err != nil {
				return out, fmt.Errorf("LastChange: %w", err)
			}
		}
	}
}

func parseLastChange(innerXML string, out map[string]string) error {
	dec := xml.NewDecoder(strings.NewReader(innerXML))
	var inInstance bool
	var depth int
	var seenRoot bool
	for {
		tok, err := dec.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				if !seenRoot {
					return errors.New("missing root element")
				}
				return nil
			}
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if depth == 0 {
				if seenRoot {
					return errors.New("multiple root elements")
				}
				seenRoot = true
			}
			depth++
			if t.Name.Local == "InstanceID" || t.Name.Local == "QueueID" {
				inInstance = true
				continue
			}
			if !inInstance {
				continue
			}
			var val string
			var channel string
			for _, a := range t.Attr {
				switch strings.ToLower(a.Name.Local) {
				case "val":
					val = a.Value
				case "channel":
					channel = a.Value
				}
			}
			if val == "" {
				continue
			}
			key := camelToSnake(t.Name.Local)
			if channel != "" {
				key = key + "_" + strings.ToLower(channel)
			}
			out[key] = val
		case xml.EndElement:
			depth--
			if t.Name.Local == "InstanceID" || t.Name.Local == "QueueID" {
				inInstance = false
			}
		case xml.CharData:
			if depth == 0 && len(bytes.TrimSpace(t)) > 0 {
				return errors.New("text outside root element")
			}
		}
	}
}

func camelToSnake(s string) string {
	// Small, local helper; we don't want to depend on cli utils.
	var b strings.Builder
	b.Grow(len(s) + 8)
	for i, r := range s {
		if i > 0 && r >= 'A' && r <= 'Z' {
			prev := rune(s[i-1])
			if prev >= 'a' && prev <= 'z' {
				b.WriteByte('_')
			}
		}
		b.WriteRune(r)
	}
	return strings.ToLower(b.String())
}
