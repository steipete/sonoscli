package sonos

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

// fetchAndParsePresentationMap downloads and parses a Sonos SMAPI presentation map.
// It returns a map from human-facing category IDs (e.g. "tracks") to the "mappedId"
// values required for SMAPI search() calls.
func fetchAndParsePresentationMap(ctx context.Context, httpClient *http.Client, uri string) (map[string]string, error) {
	raw, err := getBytes(ctx, uri, "presentation map", 4<<20, httpClient.Do)
	if err != nil {
		return nil, err
	}
	return parsePresentationMapXML(raw)
}

type pmapCategory struct {
	ID       string `xml:"id,attr"`
	MappedID string `xml:"mappedId,attr"`
	AltID    string `xml:"mappedID,attr"` // some services are inconsistent
}

type pmapCustomCategory struct {
	StringID string `xml:"stringId,attr"`
	MappedID string `xml:"mappedId,attr"`
}

func parsePresentationMapXML(raw []byte) (map[string]string, error) {
	out := map[string]string{}

	// SearchCategories is often nested somewhere inside the presentation map XML
	// (e.g. under <PresentationMap type="Search">...). We scan for it rather than
	// assuming it exists at the root.
	var sc struct {
		Categories       []pmapCategory       `xml:"Category"`
		CustomCategories []pmapCustomCategory `xml:"CustomCategory"`
	}
	if err := decodeFirst(raw, "SearchCategories", &sc); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	for _, c := range sc.Categories {
		id := strings.TrimSpace(c.ID)
		mapped := cmp.Or(strings.TrimSpace(c.MappedID), strings.TrimSpace(c.AltID))
		if id != "" && mapped != "" {
			out[id] = mapped
		}
	}
	for _, c := range sc.CustomCategories {
		id := strings.TrimSpace(c.StringID)
		mapped := strings.TrimSpace(c.MappedID)
		if id != "" && mapped != "" {
			out[id] = mapped
		}
	}
	return out, nil
}

func (c *SMAPIClient) searchCategories(ctx context.Context) (map[string]string, error) {
	if c.searchPrefixMap != nil {
		return c.searchPrefixMap, nil
	}
	pmapURI := strings.TrimSpace(c.Service.PresentationMapURI)
	if pmapURI == "" && strings.TrimSpace(c.Service.ManifestURI) != "" {
		u, err := fetchPresentationMapURIFromManifest(ctx, c.httpClient, c.Service.ManifestURI)
		if err == nil {
			pmapURI = u
		}
	}
	if pmapURI == "" {
		c.searchPrefixMap = map[string]string{}
		// Older speakers list TuneIn without a presentation map.
		if strings.EqualFold(c.Service.Name, "TuneIn") {
			c.searchPrefixMap = map[string]string{"stations": "search:station", "podcasts": "search:show"}
		}
		return c.searchPrefixMap, nil
	}

	m, err := fetchAndParsePresentationMap(ctx, c.httpClient, pmapURI)
	if err != nil {
		return nil, err
	}
	c.searchPrefixMap = m
	return c.searchPrefixMap, nil
}

func fetchPresentationMapURIFromManifest(ctx context.Context, httpClient *http.Client, manifestURI string) (string, error) {
	raw, err := getBytes(ctx, manifestURI, "manifest", 2<<20, httpClient.Do)
	if err != nil {
		return "", err
	}
	var payload struct {
		PresentationMap *struct {
			URI string `json:"uri"`
		} `json:"presentationMap"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return "", err
	}
	if payload.PresentationMap == nil {
		return "", errors.New("manifest missing presentationMap")
	}
	return strings.TrimSpace(payload.PresentationMap.URI), nil
}
