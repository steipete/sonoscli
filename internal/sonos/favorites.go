package sonos

import (
	"cmp"
	"context"
	"encoding/hex"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

type FavoriteItem struct {
	Position int      `json:"position"` // 1-based
	Item     DIDLItem `json:"item"`
}

type FavoritesPage struct {
	Items          []FavoriteItem `json:"items"`
	NumberReturned int            `json:"numberReturned"`
	TotalMatches   int            `json:"totalMatches"`
	UpdateID       int            `json:"updateID"`
}

func (c *Client) ListFavorites(ctx context.Context, start, count int) (FavoritesPage, error) {
	if start < 0 {
		start = 0
	}
	if count <= 0 {
		count = 100
	}
	br, err := c.Browse(ctx, "FV:2", start, count)
	if err != nil {
		return FavoritesPage{}, err
	}
	didlItems, err := ParseDIDLItems(br.Result)
	if err != nil {
		return FavoritesPage{}, err
	}
	items := make([]FavoriteItem, 0, len(didlItems))
	for i, it := range didlItems {
		items = append(items, FavoriteItem{
			Position: start + i + 1,
			Item:     it,
		})
	}
	return FavoritesPage{
		Items:          items,
		NumberReturned: br.NumberReturned,
		TotalMatches:   br.TotalMatches,
		UpdateID:       br.UpdateID,
	}, nil
}

func (c *Client) PlayFavorite(ctx context.Context, favorite DIDLItem) error {
	uri := favoriteURI(favorite)
	if uri == "" {
		return fmt.Errorf("favorite %q has no URI", cmp.Or(favorite.Title, favorite.ID))
	}
	// Container favorites (service-side albums, playlists, browsable items)
	// cannot be set as AVTransport URI directly — Sonos rejects them with
	// UPnP 714. Clear the queue, append the container's tracks, then play from
	// the first new track. This matches the Sonos app's behavior when you open
	// an album/playlist favorite. Single-track stream URIs (TuneIn radio, Sonos
	// Radio, etc.) are played directly via SetAVTransportURI; the queue is
	// left untouched, also matching the app's behavior for radio favorites.
	if isContainerFavoriteURI(uri) {
		if err := c.RemoveAllTracksFromQueue(ctx); err != nil {
			return err
		}
		first, err := c.AddURIToQueue(ctx, uri, favorite.ResMD, 0, false)
		if err != nil {
			return err
		}
		if first <= 0 {
			// Some firmware variants may omit FirstTrackNumberEnqueued. Since
			// we just cleared the queue, the first appended track is at 1.
			first = 1
		}
		return c.playFromQueueTrack(ctx, first)
	}
	return c.PlayURI(ctx, uri, favorite.ResMD)
}

// isContainerFavoriteURI reports whether the URI scheme designates a
// browsable container (service-side album, playlist, or browsable item) that
// must be enqueued rather than set directly as the AVTransport URI.
func isContainerFavoriteURI(uri string) bool {
	return strings.HasPrefix(uri, "x-rincon-cpcontainer:")
}

func favoriteURI(favorite DIDLItem) string {
	if favorite.URI != "" {
		return favorite.URI
	}
	if favorite.ResMD == "" {
		return ""
	}
	items, err := ParseDIDLItems(favorite.ResMD)
	if err != nil || len(items) == 0 {
		return ""
	}
	return items[0].URI
}

type FavoriteFolder struct {
	ID          string
	ServiceType string
}

// ParseFavoriteFolder recognises a shortcut to a music service folder. It has no
// URI; its metadata names the service and the folder, after an 8-digit hex prefix.
func ParseFavoriteFolder(favorite DIDLItem) (FavoriteFolder, bool) {
	if favorite.URI != "" {
		return FavoriteFolder{}, false
	}
	items, err := ParseDIDLItems(favorite.ResMD)
	if err != nil || len(items) == 0 {
		return FavoriteFolder{}, false
	}
	item := items[0]
	if item.URI != "" || item.Class != "object.container" || len(item.ID) <= 8 {
		return FavoriteFolder{}, false
	}
	if _, err := hex.DecodeString(item.ID[:8]); err != nil {
		return FavoriteFolder{}, false
	}
	id, err := url.PathUnescape(item.ID[8:])
	if err != nil || strings.TrimSpace(id) == "" {
		return FavoriteFolder{}, false
	}
	desc, ok := strings.CutPrefix(item.serviceDesc, "SA_RINCON")
	if !ok {
		return FavoriteFolder{}, false
	}
	serviceType, _, ok := strings.Cut(desc, "_")
	if n, err := strconv.ParseUint(serviceType, 10, 32); !ok || err != nil || n == 0 {
		return FavoriteFolder{}, false
	}
	return FavoriteFolder{ID: id, ServiceType: serviceType}, true
}

type FavoriteFolderSelection struct {
	Item    SMAPIItem
	Service string
	Total   int
}

func (c *Client) PlayFavoriteFolder(ctx context.Context, folder FavoriteFolder, station int, store SMAPITokenStore) (FavoriteFolderSelection, error) {
	services, err := c.ListAvailableServices(ctx)
	if err != nil {
		return FavoriteFolderSelection{}, err
	}
	for _, service := range services {
		if service.ServiceType != folder.ServiceType {
			continue
		}
		sm, err := NewSMAPIClient(ctx, c, service, store)
		if err != nil {
			return FavoriteFolderSelection{}, err
		}
		selected, err := sm.selectFolderStation(ctx, folder.ID, station)
		if err != nil {
			return FavoriteFolderSelection{}, err
		}
		return selected, c.PlaySMAPIRadio(ctx, service, selected.Item)
	}
	return FavoriteFolderSelection{}, fmt.Errorf("music service with ServiceType %s was not found", folder.ServiceType)
}

func (c *SMAPIClient) selectFolderStation(ctx context.Context, id string, station int) (FavoriteFolderSelection, error) {
	const pageSize = 50
	var found int
	for start := 0; ; {
		page, err := c.GetMetadata(ctx, id, start, pageSize, false)
		if err != nil {
			return FavoriteFolderSelection{}, err
		}
		if page.Count <= 0 {
			break
		}
		if page.Index != start {
			return FavoriteFolderSelection{}, fmt.Errorf("folder %q returned index %d for requested index %d", id, page.Index, start)
		}
		for _, item := range slices.Concat(page.MediaMetadata, page.MediaCollection) {
			if !item.IsRadio() || item.ID == "" {
				continue
			}
			found++
			if found == station {
				return FavoriteFolderSelection{Item: item, Service: c.Service.Name, Total: page.Total}, nil
			}
		}
		start += page.Count
		if start >= page.Total {
			break
		}
	}
	if found == 0 {
		return FavoriteFolderSelection{}, fmt.Errorf("folder has no playable stations, inspect it with `sonos smapi browse --service %q --id %q`", c.Service.Name, id)
	}
	return FavoriteFolderSelection{}, fmt.Errorf("--item %d out of range (folder has %d playable stations)", station, found)
}
