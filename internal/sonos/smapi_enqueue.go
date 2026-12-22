package sonos

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
)

func (c *Client) EnqueueSMAPIItem(ctx context.Context, svc MusicServiceDescriptor, item SMAPIItem, opts EnqueueOptions) (int, error) {
	itemID := strings.TrimSpace(item.ID)
	if itemID == "" {
		return 0, errors.New("smapi item id is required")
	}
	serviceID := strings.TrimSpace(svc.ID)
	if serviceID == "" {
		return 0, errors.New("smapi service id is required")
	}

	desiredPos := max(opts.Position, 0)

	title := cmp.Or(strings.TrimSpace(opts.Title), strings.TrimSpace(item.Title), itemID)
	didlItemID := smapiDIDLItemID(itemID)
	enqueuedURI := smapiEnqueuedURI(didlItemID, item.ItemType, serviceID)
	meta := buildSMAPIDIDL(didlItemID, enqueuedURI, smapiServiceDesc(svc))
	slog.Debug("smapi: AddURIToQueue", "service", svc.Name, "uri", enqueuedURI, "metadata", meta, "title", title)

	first, err := c.AddURIToQueue(ctx, enqueuedURI, meta, desiredPos, opts.AsNext)
	if err != nil {
		return 0, err
	}
	return c.finishEnqueue(ctx, first, opts.PlayNow)
}

func escapeSMAPIItemID(itemID string) string {
	return strings.ReplaceAll(url.QueryEscape(itemID), "+", "%20")
}

func smapiDIDLItemID(itemID string) string {
	return "0fffffff" + escapeSMAPIItemID(itemID)
}

func smapiEnqueuedURI(didlItemID, itemType, serviceID string) string {
	sid := url.QueryEscape(serviceID)
	switch strings.ToLower(strings.TrimSpace(itemType)) {
	case "album", "artist", "container", "playlist":
		return "x-rincon-cpcontainer:" + didlItemID
	default:
		return fmt.Sprintf("soco://%s?sid=%s&sn=0", escapeSMAPIItemID(didlItemID), sid)
	}
}

func smapiServiceDesc(svc MusicServiceDescriptor) string {
	id := strings.TrimSpace(svc.ID)
	serviceType := cmp.Or(strings.TrimSpace(svc.ServiceType), serviceTypeForID(id), id)
	if svc.Auth == MusicServiceAuthDeviceLink {
		return fmt.Sprintf("SA_RINCON%s_X_#Svc%s-0-Token", serviceType, serviceType)
	}
	return fmt.Sprintf("SA_RINCON%s_", serviceType)
}

func buildSMAPIDIDL(itemID, enqueuedURI, desc string) string {
	content := `<res protocolInfo="DUMMY">` + xmlEscapeText(enqueuedURI) + `</res><upnp:class>object.item</upnp:class>`
	return buildDIDL(itemID, "DUMMY", "DUMMY", content, desc)
}
