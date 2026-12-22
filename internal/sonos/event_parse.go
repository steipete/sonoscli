package sonos

import (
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
	var lastChange string
	if err := decodeFirst(payload, "LastChange", &lastChange); err != nil {
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		return out, err
	}
	lastChange = strings.TrimSpace(lastChange)
	// Decoding already removed the propertyset's XML escaping, but some payloads are escaped twice.
	if strings.HasPrefix(lastChange, "&lt;") {
		lastChange = html.UnescapeString(lastChange)
	}
	if err := parseLastChange(lastChange, out); err != nil {
		return out, fmt.Errorf("LastChange: %w", err)
	}
	return out, nil
}

// parseLastChange reads <Event><InstanceID><Name val="..."/>...</InstanceID></Event>.
// It walks tokens so that a truncated event still yields the variables before the cut.
func parseLastChange(lastChange string, out map[string]string) error {
	const variableDepth = 3
	dec := xml.NewDecoder(strings.NewReader(lastChange))
	depth, elements := 0, 0
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			if elements == 0 {
				return errors.New("missing root element")
			}
			return nil
		}
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			elements++
			val := attribute(t.Attr, "val")
			if depth < variableDepth || val == "" {
				continue
			}
			key := camelToSnake(t.Name.Local)
			if channel := attribute(t.Attr, "channel"); channel != "" {
				key += "_" + strings.ToLower(channel)
			}
			out[key] = val
		case xml.EndElement:
			depth--
		}
	}
}

func camelToSnake(s string) string {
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
