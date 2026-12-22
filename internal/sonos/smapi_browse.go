package sonos

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

type SMAPIItem struct {
	ID       string `json:"id"`
	ItemType string `json:"itemType"`
	Title    string `json:"title"`
	Summary  string `json:"summary,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
}

type smapiMediaItem struct {
	ID       string `xml:"id"`
	ItemType string `xml:"itemType"`
	Title    string `xml:"title"`
	Summary  string `xml:"summary"`
}

func (i smapiMediaItem) item(mimeType string) SMAPIItem {
	return SMAPIItem{
		ID:       strings.TrimSpace(i.ID),
		ItemType: strings.TrimSpace(i.ItemType),
		Title:    strings.TrimSpace(i.Title),
		Summary:  strings.TrimSpace(i.Summary),
		MimeType: strings.TrimSpace(mimeType),
	}
}

type smapiMediaList struct {
	Index    int `xml:"index"`
	Count    int `xml:"count"`
	Total    int `xml:"total"`
	Metadata []struct {
		smapiMediaItem
		MimeType string `xml:"mimeType"`
	} `xml:"mediaMetadata"`
	Collections []smapiMediaItem `xml:"mediaCollection"`
}

func (r smapiMediaList) items() (metadata, collections []SMAPIItem) {
	for _, item := range r.Metadata {
		metadata = append(metadata, item.item(item.MimeType))
	}
	for _, item := range r.Collections {
		collections = append(collections, item.item(""))
	}
	return metadata, collections
}

type SMAPISearchResult struct {
	Category        string      `json:"category"`
	Term            string      `json:"term"`
	Index           int         `json:"index"`
	Count           int         `json:"count"`
	Total           int         `json:"total"`
	MediaMetadata   []SMAPIItem `json:"mediaMetadata,omitempty"`
	MediaCollection []SMAPIItem `json:"mediaCollection,omitempty"`
}

func (c *SMAPIClient) Search(ctx context.Context, category, term string, index, count int) (SMAPISearchResult, error) {
	category = strings.TrimSpace(category)
	term = strings.TrimSpace(term)
	if category == "" {
		return SMAPISearchResult{}, errors.New("category is required")
	}
	if count <= 0 {
		count = 10
	}
	index = max(0, index)

	pmap, err := c.searchCategories(ctx)
	if err != nil {
		return SMAPISearchResult{}, err
	}
	searchID, ok := pmap[category]
	if !ok || strings.TrimSpace(searchID) == "" {
		return SMAPISearchResult{}, fmt.Errorf("service %q does not support search category %q", c.Service.Name, category)
	}

	var out struct {
		Result smapiMediaList `xml:"searchResult"`
	}

	if err := c.smapiCallInto(ctx, "search", []soapArg{
		{"id", searchID},
		{"term", term},
		{"index", strconv.Itoa(index)},
		{"count", strconv.Itoa(count)},
	}, &out, smapiCallOptions{}); err != nil {
		return SMAPISearchResult{}, err
	}

	metadata, collections := out.Result.items()
	return SMAPISearchResult{
		Category:        category,
		Term:            term,
		Index:           out.Result.Index,
		Count:           out.Result.Count,
		Total:           out.Result.Total,
		MediaMetadata:   metadata,
		MediaCollection: collections,
	}, nil
}

func (c *SMAPIClient) SearchCategories(ctx context.Context) ([]string, error) {
	m, err := c.searchCategories(ctx)
	if err != nil {
		return nil, err
	}
	categories := slices.AppendSeq(make([]string, 0, len(m)), maps.Keys(m))
	slices.Sort(categories)
	return categories, nil
}

type SMAPIBrowseResult struct {
	ID              string      `json:"id"`
	Index           int         `json:"index"`
	Count           int         `json:"count"`
	Total           int         `json:"total"`
	MediaMetadata   []SMAPIItem `json:"mediaMetadata,omitempty"`
	MediaCollection []SMAPIItem `json:"mediaCollection,omitempty"`
}

func (c *SMAPIClient) GetMetadata(ctx context.Context, id string, index, count int, recursive bool) (SMAPIBrowseResult, error) {
	id = cmp.Or(strings.TrimSpace(id), "root")
	if count <= 0 {
		count = 50
	}
	index = max(0, index)

	var out struct {
		Result smapiMediaList `xml:"getMetadataResult"`
	}

	if err := c.smapiCallInto(ctx, "getMetadata", []soapArg{
		{"id", id},
		{"index", strconv.Itoa(index)},
		{"count", strconv.Itoa(count)},
		{"recursive", soapBool(recursive)},
	}, &out, smapiCallOptions{}); err != nil {
		return SMAPIBrowseResult{}, err
	}

	metadata, collections := out.Result.items()
	return SMAPIBrowseResult{
		ID:              id,
		Index:           out.Result.Index,
		Count:           out.Result.Count,
		Total:           out.Result.Total,
		MediaMetadata:   metadata,
		MediaCollection: collections,
	}, nil
}
