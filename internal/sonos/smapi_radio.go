package sonos

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

func (i SMAPIItem) IsRadio() bool {
	scheme, _ := i.radioFormat()
	return scheme != ""
}

func (i SMAPIItem) radioFormat() (scheme string, flags int) {
	switch strings.ToLower(strings.TrimSpace(i.ItemType)) {
	case "stream":
		return "x-sonosapi-stream", 8224
	case "program":
		return "x-sonosapi-radio", 8300
	default:
		return "", 0
	}
}

func (c *Client) PlaySMAPIRadio(ctx context.Context, svc MusicServiceDescriptor, item SMAPIItem) error {
	scheme, flags := item.radioFormat()
	if scheme == "" {
		return fmt.Errorf("SMAPI item %q is not a radio station", item.ID)
	}
	id, sid := strings.TrimSpace(item.ID), strings.TrimSpace(svc.ID)
	if id == "" || sid == "" {
		return errors.New("SMAPI radio playback requires an item id and a service id")
	}
	uri := fmt.Sprintf("%s:%s?sid=%s&flags=%d&sn=0", scheme, escapeSMAPIItemID(id), url.QueryEscape(sid), flags)
	meta := buildRadioDIDL(smapiDIDLItemID(id), "DUMMY", cmp.Or(item.Title, id), smapiServiceDesc(svc))
	return c.PlayURI(ctx, uri, meta)
}
