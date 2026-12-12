package spotify

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

type SearchType string

const (
	TypeTrack    SearchType = "track"
	TypeAlbum    SearchType = "album"
	TypePlaylist SearchType = "playlist"
	TypeShow     SearchType = "show"
	TypeEpisode  SearchType = "episode"
)

func ParseSearchType(s string) (SearchType, error) {
	switch SearchType(strings.ToLower(strings.TrimSpace(s))) {
	case TypeTrack, TypeAlbum, TypePlaylist, TypeShow, TypeEpisode:
		return SearchType(strings.ToLower(strings.TrimSpace(s))), nil
	default:
		return "", fmt.Errorf("invalid type %q (use track|album|playlist|show|episode)", s)
	}
}

type Client struct {
	ClientID     string
	ClientSecret string //nolint:gosec // Spotify API client secret is loaded from user config.

	AccountsBaseURL string
	APIBaseURL      string
	HTTP            *http.Client

	mu        sync.Mutex
	token     string
	tokenType string
	expiresAt time.Time
}

func NewFromEnv(httpClient *http.Client) (*Client, error) {
	id := strings.TrimSpace(os.Getenv("SPOTIFY_CLIENT_ID"))
	secret := strings.TrimSpace(os.Getenv("SPOTIFY_CLIENT_SECRET"))
	if id == "" || secret == "" {
		return nil, errors.New("missing SPOTIFY_CLIENT_ID / SPOTIFY_CLIENT_SECRET (Spotify Web API client credentials)")
	}
	return New(id, secret, httpClient), nil
}

func New(clientID, clientSecret string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	return &Client{
		ClientID:        clientID,
		ClientSecret:    clientSecret,
		HTTP:            httpClient,
		tokenType:       "Bearer",
		AccountsBaseURL: "https://accounts.spotify.com",
		APIBaseURL:      "https://api.spotify.com",
	}
}

type Result struct {
	Type     SearchType `json:"type"`
	ID       string     `json:"id"`
	URI      string     `json:"uri"`
	URL      string     `json:"url"`
	Title    string     `json:"title"`
	Subtitle string     `json:"subtitle,omitempty"`
}

func (c *Client) Search(ctx context.Context, query string, typ SearchType, limit int, market string) ([]Result, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("query is required")
	}
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	market = strings.TrimSpace(market)

	authorization, err := c.authorization(ctx)
	if err != nil {
		return nil, err
	}

	u, err := url.Parse(c.APIBaseURL + "/v1/search")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("q", query)
	q.Set("type", string(typ))
	q.Set("limit", strconv.Itoa(limit))
	if market != "" {
		q.Set("market", market)
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", authorization)

	resp, err := c.HTTP.Do(req) //nolint:gosec // Spotify API base URL is explicit client configuration.
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("spotify search: %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}

	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}

	switch typ {
	case TypeTrack, TypeAlbum, TypePlaylist, TypeShow, TypeEpisode:
	default:
		return nil, fmt.Errorf("unsupported type: %s", typ)
	}

	var sections map[string]json.RawMessage
	if err := json.Unmarshal(b, &sections); err != nil {
		return nil, err
	}
	var page struct {
		Items []*searchItem `json:"items"`
	}
	if section, ok := sections[string(typ)+"s"]; ok {
		if err := json.Unmarshal(section, &page); err != nil {
			return nil, err
		}
	}
	out := make([]Result, 0, len(page.Items))
	for _, item := range page.Items {
		if item != nil {
			out = append(out, item.result(typ))
		}
	}
	return out, nil
}

type searchItem struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	URI          string `json:"uri"`
	ExternalURLs struct {
		Spotify string `json:"spotify"`
	} `json:"external_urls"`
	Artists []struct {
		Name string `json:"name"`
	} `json:"artists"`
	Album struct {
		Name string `json:"name"`
	} `json:"album"`
	Owner struct {
		DisplayName string `json:"display_name"`
	} `json:"owner"`
	Tracks struct {
		Total int `json:"total"`
	} `json:"tracks"`
	Publisher string `json:"publisher"`
	Show      struct {
		Name string `json:"name"`
	} `json:"show"`
}

func (i *searchItem) result(typ SearchType) Result {
	var subtitle, detail string
	switch typ {
	case TypeTrack, TypeAlbum:
		var artists []string
		for _, artist := range i.Artists {
			if artist.Name != "" {
				artists = append(artists, artist.Name)
			}
		}
		subtitle = strings.Join(artists, ", ")
		if typ == TypeTrack {
			detail = i.Album.Name
		}
	case TypePlaylist:
		subtitle = strings.TrimSpace(i.Owner.DisplayName)
		if i.Tracks.Total > 0 {
			detail = fmt.Sprintf("%d tracks", i.Tracks.Total)
		}
	case TypeShow:
		subtitle = strings.TrimSpace(i.Publisher)
	case TypeEpisode:
		subtitle = strings.TrimSpace(i.Show.Name)
	}
	if subtitle == "" {
		subtitle = detail
	} else if detail != "" {
		subtitle += " — " + detail
	}
	return Result{
		Type:     typ,
		ID:       i.ID,
		URI:      i.URI,
		URL:      i.ExternalURLs.Spotify,
		Title:    i.Name,
		Subtitle: subtitle,
	}
}

func (c *Client) authorization(ctx context.Context) (string, error) {
	c.mu.Lock()
	if c.token != "" && time.Until(c.expiresAt) > 30*time.Second {
		authorization := c.tokenType + " " + c.token
		c.mu.Unlock()
		return authorization, nil
	}
	c.mu.Unlock()

	token, tokenType, expiresIn, err := c.fetchClientCredentialsToken(ctx)
	if err != nil {
		return "", err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.token = token
	if strings.TrimSpace(tokenType) != "" {
		c.tokenType = strings.TrimSpace(tokenType)
	}
	c.expiresAt = time.Now().Add(time.Duration(expiresIn) * time.Second)
	return c.tokenType + " " + c.token, nil
}

func (c *Client) fetchClientCredentialsToken(ctx context.Context) (token string, tokenType string, expiresIn int, err error) {
	u, err := url.Parse(c.AccountsBaseURL + "/api/token")
	if err != nil {
		return "", "", 0, err
	}
	form := url.Values{}
	form.Set("grant_type", "client_credentials")

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(c.ClientID+":"+c.ClientSecret)))

	resp, err := c.HTTP.Do(req) //nolint:gosec // Spotify token endpoint is explicit client configuration.
	if err != nil {
		return "", "", 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", "", 0, fmt.Errorf("spotify token: %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}

	var tr struct {
		AccessToken string `json:"access_token"` //nolint:gosec // OAuth token parsed from Spotify response.
		TokenType   string `json:"token_type"`
		ExpiresIn   int    `json:"expires_in"`
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", "", 0, err
	}
	if err := json.Unmarshal(b, &tr); err != nil {
		return "", "", 0, err
	}
	if tr.AccessToken == "" {
		return "", "", 0, errors.New("spotify token: empty access_token")
	}
	if tr.ExpiresIn <= 0 {
		tr.ExpiresIn = 3600
	}
	return tr.AccessToken, tr.TokenType, tr.ExpiresIn, nil
}
