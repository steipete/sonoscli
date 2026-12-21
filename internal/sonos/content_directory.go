package sonos

import (
	"context"
	"strconv"
)

type BrowseResponse struct {
	Result         string
	NumberReturned int
	TotalMatches   int
	UpdateID       int
}

func (c *Client) Browse(ctx context.Context, objectID string, start, count int) (BrowseResponse, error) {
	resp, err := c.soapCall(ctx, controlContentDirectory, urnContentDirectory, "Browse", map[string]string{
		"ObjectID":       objectID,
		"BrowseFlag":     "BrowseDirectChildren",
		"Filter":         "*",
		"StartingIndex":  strconv.Itoa(start),
		"RequestedCount": strconv.Itoa(count),
		"SortCriteria":   "",
	})
	if err != nil {
		return BrowseResponse{}, err
	}

	out := BrowseResponse{Result: resp["Result"]}
	if v, err := strconv.Atoi(resp["NumberReturned"]); err == nil {
		out.NumberReturned = v
	}
	if v, err := strconv.Atoi(resp["TotalMatches"]); err == nil {
		out.TotalMatches = v
	}
	if v, err := strconv.Atoi(resp["UpdateID"]); err == nil {
		out.UpdateID = v
	}
	return out, nil
}

type ContentItem struct {
	Position int      `json:"position"` // 1-based
	Item     DIDLItem `json:"item"`
}

type ContentPage struct {
	Items          []ContentItem `json:"items"`
	NumberReturned int           `json:"numberReturned"`
	TotalMatches   int           `json:"totalMatches"`
	UpdateID       int           `json:"updateID"`
}

func (c *Client) listContent(ctx context.Context, objectID string, start, count int) (ContentPage, error) {
	if start < 0 {
		start = 0
	}
	if count <= 0 {
		count = 100
	}
	br, err := c.Browse(ctx, objectID, start, count)
	if err != nil {
		return ContentPage{}, err
	}
	didlItems, err := ParseDIDLItems(br.Result)
	if err != nil {
		return ContentPage{}, err
	}
	items := make([]ContentItem, 0, len(didlItems))
	for i, it := range didlItems {
		items = append(items, ContentItem{
			Position: start + i + 1,
			Item:     it,
		})
	}
	return ContentPage{
		Items:          items,
		NumberReturned: br.NumberReturned,
		TotalMatches:   br.TotalMatches,
		UpdateID:       br.UpdateID,
	}, nil
}
