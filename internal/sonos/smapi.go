package sonos

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

const (
	smapiNamespace  = "http://www.sonos.com/Services/1.1"
	smapiSOAPAction = "http://www.sonos.com/Services/1.1#"
)

type SMAPIClient struct {
	httpClient *http.Client

	Service     MusicServiceDescriptor
	HouseholdID string
	DeviceID    string
	TokenStore  SMAPITokenStore

	searchPrefixMap map[string]string
}

func NewSMAPIClient(ctx context.Context, speaker *Client, svc MusicServiceDescriptor, store SMAPITokenStore) (*SMAPIClient, error) {
	if speaker == nil {
		return nil, errors.New("speaker client is required")
	}
	if strings.TrimSpace(svc.SecureURI) == "" {
		return nil, errors.New("service SecureUri is required")
	}
	if store == nil {
		return nil, errors.New("token store is required")
	}

	hh, err := speaker.GetHouseholdID(ctx)
	if err != nil {
		return nil, err
	}

	deviceID, _ := speaker.GetString(ctx, "R_TrialZPSerial")
	deviceID = strings.TrimSpace(deviceID)
	if deviceID == "" {
		dd, derr := speaker.GetDeviceDescription(ctx)
		if derr != nil {
			return nil, derr
		}
		deviceID = strings.TrimSpace(dd.UDN)
	}
	if deviceID == "" {
		return nil, errors.New("could not determine device id")
	}

	return &SMAPIClient{
		httpClient:      speaker.HTTP,
		Service:         svc,
		HouseholdID:     hh,
		DeviceID:        deviceID,
		TokenStore:      store,
		searchPrefixMap: nil,
	}, nil
}

type SMAPIBeginAuthResult struct {
	RegURL                   string `json:"regUrl"`
	LinkCode                 string `json:"linkCode"`
	LinkDeviceID             string `json:"linkDeviceId,omitempty"`
	AppURL                   string `json:"appUrl,omitempty"`
	AppURLStringID           string `json:"appUrlStringId,omitempty"`
	CreateAccountURL         string `json:"createAccountUrl,omitempty"`
	CreateAccountURLStringID string `json:"createAccountUrlStringId,omitempty"`
	AppURLEncrypt            bool   `json:"appUrlEncrypt,omitempty"`
}

func (c *SMAPIClient) BeginAuthentication(ctx context.Context) (SMAPIBeginAuthResult, error) {
	switch c.Service.Auth {
	case MusicServiceAuthDeviceLink:
		var out struct {
			Result struct {
				RegURL       string `xml:"regUrl"`
				LinkCode     string `xml:"linkCode"`
				LinkDeviceID string `xml:"linkDeviceId"`
			} `xml:"getDeviceLinkCodeResult"`
		}
		if err := c.smapiCallInto(ctx, "getDeviceLinkCode", []soapArg{
			{"householdId", c.HouseholdID},
		}, &out, smapiCallOptions{AllowUnauthed: true}); err != nil {
			return SMAPIBeginAuthResult{}, err
		}
		return SMAPIBeginAuthResult{
			RegURL:       strings.TrimSpace(out.Result.RegURL),
			LinkCode:     strings.TrimSpace(out.Result.LinkCode),
			LinkDeviceID: strings.TrimSpace(out.Result.LinkDeviceID),
		}, nil
	case MusicServiceAuthAppLink:
		res, err := c.getAppLink(ctx, "CLI", "1.0", "sonoscli", "")
		if err != nil {
			return SMAPIBeginAuthResult{}, err
		}
		if !res.empty() {
			return res, nil
		}

		res, err = c.getAppLink(ctx, "iPhone15,2", "Version 17.5", "ICRU_iPhone15,2", appLinkCallbackPath(c.Service.ID, c.HouseholdID))
		if err != nil {
			return SMAPIBeginAuthResult{}, err
		}
		if res.empty() {
			return SMAPIBeginAuthResult{}, errors.New("service returned no AppLink device link or app URL")
		}
		return res, nil
	default:
		return SMAPIBeginAuthResult{}, fmt.Errorf("service auth type %q does not support begin auth", c.Service.Auth)
	}
}

func (r SMAPIBeginAuthResult) empty() bool {
	return r.RegURL == "" && r.LinkCode == "" && r.LinkDeviceID == "" && r.AppURL == "" && r.CreateAccountURL == ""
}

func (c *SMAPIClient) getAppLink(ctx context.Context, hardware, osVersion, appName, callbackPath string) (SMAPIBeginAuthResult, error) {
	var out struct {
		Result struct {
			AuthorizeAccount smapiAppLinkAction `xml:"authorizeAccount"`
			CreateAccount    smapiAppLinkAction `xml:"createAccount"`
			AppURLEncrypt    bool               `xml:"appUrlEncrypt"`
		} `xml:"getAppLinkResult"`
	}
	if err := c.smapiCallInto(ctx, "getAppLink", []soapArg{
		{"householdId", c.HouseholdID},
		{"hardware", hardware},
		{"osVersion", osVersion},
		{"sonosAppName", appName},
		{"callbackPath", callbackPath},
	}, &out, smapiCallOptions{AllowUnauthed: true}); err != nil {
		return SMAPIBeginAuthResult{}, err
	}
	return SMAPIBeginAuthResult{
		RegURL:                   strings.TrimSpace(out.Result.AuthorizeAccount.DeviceLink.RegURL),
		LinkCode:                 strings.TrimSpace(out.Result.AuthorizeAccount.DeviceLink.LinkCode),
		LinkDeviceID:             strings.TrimSpace(out.Result.AuthorizeAccount.DeviceLink.LinkDeviceID),
		AppURL:                   strings.TrimSpace(out.Result.AuthorizeAccount.AppURL),
		AppURLStringID:           strings.TrimSpace(out.Result.AuthorizeAccount.AppURLStringID),
		CreateAccountURL:         strings.TrimSpace(out.Result.CreateAccount.AppURL),
		CreateAccountURLStringID: strings.TrimSpace(out.Result.CreateAccount.AppURLStringID),
		AppURLEncrypt:            out.Result.AppURLEncrypt,
	}, nil
}

type smapiAppLinkAction struct {
	AppURL         string `xml:"appUrl"`
	AppURLStringID string `xml:"appUrlStringId"`
	DeviceLink     struct {
		RegURL       string `xml:"regUrl"`
		LinkCode     string `xml:"linkCode"`
		LinkDeviceID string `xml:"linkDeviceId"`
	} `xml:"deviceLink"`
}

func appLinkCallbackPath(serviceID, householdID string) string {
	state := "sid=" + strings.TrimSpace(serviceID) + "&OAuthDeviceID=" + strings.TrimSpace(householdID) + "&callbackPath=/addAccount"
	return "sonos://x-callback-url/addAccount?state=" + url.QueryEscape(state)
}

func (c *SMAPIClient) CompleteAuthentication(ctx context.Context, linkCode, linkDeviceID string) (SMAPITokenPair, error) {
	linkCode = strings.TrimSpace(linkCode)
	linkDeviceID = strings.TrimSpace(linkDeviceID)
	if linkCode == "" {
		return SMAPITokenPair{}, errors.New("linkCode is required")
	}
	if linkDeviceID == "" {
		linkDeviceID = c.DeviceID
	}

	var out struct {
		Result struct {
			AuthToken  string `xml:"authToken"`  //nolint:gosec // SMAPI token returned by Sonos and stored intentionally.
			PrivateKey string `xml:"privateKey"` //nolint:gosec // SMAPI key returned by Sonos and stored intentionally.
		} `xml:"getDeviceAuthTokenResult"`
	}
	if err := c.smapiCallInto(ctx, "getDeviceAuthToken", []soapArg{
		{"householdId", c.HouseholdID},
		{"linkCode", linkCode},
		{"linkDeviceId", linkDeviceID},
	}, &out, smapiCallOptions{AllowUnauthed: true}); err != nil {
		return SMAPITokenPair{}, err
	}

	pair := SMAPITokenPair{
		AuthToken:   strings.TrimSpace(out.Result.AuthToken),
		PrivateKey:  strings.TrimSpace(out.Result.PrivateKey),
		UpdatedAt:   time.Now().UTC(),
		LinkCode:    linkCode,
		DeviceID:    c.DeviceID,
		HouseholdID: c.HouseholdID,
	}
	if pair.AuthToken == "" {
		return SMAPITokenPair{}, errors.New("empty auth token in response")
	}
	if err := c.TokenStore.Save(c.Service.ID, c.HouseholdID, pair); err != nil {
		return SMAPITokenPair{}, err
	}
	return pair, nil
}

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
	if index < 0 {
		index = 0
	}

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
		{"index", fmt.Sprintf("%d", index)},
		{"count", fmt.Sprintf("%d", count)},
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
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out, nil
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
	id = strings.TrimSpace(id)
	if id == "" {
		id = "root"
	}
	if count <= 0 {
		count = 50
	}
	if index < 0 {
		index = 0
	}

	var out struct {
		Result smapiMediaList `xml:"getMetadataResult"`
	}

	if err := c.smapiCallInto(ctx, "getMetadata", []soapArg{
		{"id", id},
		{"index", fmt.Sprintf("%d", index)},
		{"count", fmt.Sprintf("%d", count)},
		{"recursive", fmt.Sprintf("%d", boolToInt(recursive))},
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, manifestURI, nil)
	if err != nil {
		return "", err
	}
	resp, err := httpClient.Do(req) //nolint:gosec // SMAPI manifest URL is provided by the selected Sonos service.
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("manifest: http %s", resp.Status)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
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

type smapiCallOptions struct {
	AllowUnauthed bool
}

type soapArg struct {
	name  string
	value string
}

func (c *SMAPIClient) smapiCallInto(ctx context.Context, method string, args []soapArg, out any, opts smapiCallOptions) error {
	raw, err := c.smapiCall(ctx, method, args, opts)
	if err != nil {
		return err
	}
	return xml.Unmarshal(raw, out)
}

func (c *SMAPIClient) smapiCall(ctx context.Context, method string, args []soapArg, opts smapiCallOptions) ([]byte, error) {
	endpointURL := strings.TrimSpace(c.Service.SecureURI)
	if endpointURL == "" {
		return nil, errors.New("missing service SecureUri")
	}

	linkAuth := c.Service.Auth == MusicServiceAuthDeviceLink || c.Service.Auth == MusicServiceAuthAppLink
	const authHint = "service not authenticated: run `sonos auth smapi begin`/`complete`"
	for refreshed := false; ; refreshed = true {
		var pair *SMAPITokenPair
		loadToken := linkAuth && (!opts.AllowUnauthed || refreshed)
		if loadToken {
			stored, ok, err := c.TokenStore.Load(c.Service.ID, c.HouseholdID)
			if err != nil {
				return nil, err
			}
			if ok {
				pair = &stored
			} else if refreshed {
				return nil, errors.New(authHint)
			}
		}
		resp, err := c.sendSMAPIRequest(ctx, endpointURL, method, args, pair)
		if err != nil {
			return nil, err
		}
		if resp.statusCode == http.StatusOK {
			return extractSOAPBodyFirstChild(resp.body)
		}
		if resp.statusCode != http.StatusInternalServerError {
			return nil, smapiHTTPError(resp.statusCode, resp.status, resp.body)
		}
		fault, ok := parseSOAPFault(resp.body)
		if !ok {
			return nil, smapiHTTPError(resp.statusCode, resp.status, resp.body)
		}
		if loadToken && pair == nil {
			return nil, fmt.Errorf("%s (%s: %s)", authHint, fault.FaultCode, fault.FaultString)
		}
		if refreshed {
			return nil, fmt.Errorf("smapi fault after refresh: %s: %s", fault.FaultCode, fault.FaultString)
		}
		if !strings.Contains(fault.FaultCode, "Client.TokenRefreshRequired") {
			return nil, fmt.Errorf("smapi fault: %s: %s", fault.FaultCode, fault.FaultString)
		}

		token, key := extractAuthTokenPair(resp.body)
		if token == "" {
			return nil, fmt.Errorf("token refresh required but no new token found: %s", fault.FaultCode)
		}
		if key == "" {
			// Services must repeat an unchanged key. If one forgets, dropping the stored
			// key would force the user to relink; token-only accounts have none to keep.
			stored, _, err := c.TokenStore.Load(c.Service.ID, c.HouseholdID)
			if err != nil {
				return nil, err
			}
			key = stored.PrivateKey
		}
		if err := c.TokenStore.Save(c.Service.ID, c.HouseholdID, SMAPITokenPair{
			AuthToken:   token,
			PrivateKey:  key,
			UpdatedAt:   time.Now().UTC(),
			DeviceID:    c.DeviceID,
			HouseholdID: c.HouseholdID,
		}); err != nil {
			return nil, fmt.Errorf("save refreshed SMAPI credentials: %w", err)
		}
	}
}

type smapiResponse struct {
	statusCode int
	status     string
	body       []byte
}

func (c *SMAPIClient) sendSMAPIRequest(ctx context.Context, endpointURL, method string, args []soapArg, pair *SMAPITokenPair) (smapiResponse, error) {
	body := buildSMAPISOAPEnvelope(method, args, c.buildCredentialsHeader(pair))

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL, bytes.NewReader(body))
	if err != nil {
		return smapiResponse{}, err
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("SOAPACTION", fmt.Sprintf("%q", smapiSOAPAction+method))

	resp, err := c.httpClient.Do(req) //nolint:gosec // SMAPI endpoint is discovered from Sonos service metadata.
	if err != nil {
		return smapiResponse{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return smapiResponse{}, err
	}
	return smapiResponse{statusCode: resp.StatusCode, status: resp.Status, body: raw}, nil
}

// Recognize API gateway rejection without exposing arbitrary service response
// bodies, which may contain account details or credentials.
func smapiHTTPError(statusCode int, status string, raw []byte) error {
	if statusCode == http.StatusForbidden {
		var payload struct {
			Error struct {
				Status  string `json:"status"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(raw, &payload) == nil &&
			payload.Error.Status == "PERMISSION_DENIED" &&
			strings.Contains(payload.Error.Message, "Method doesn't allow unregistered callers") {
			return fmt.Errorf("smapi soap http %s: service requires a registered API client identity (API key or equivalent); account linking alone cannot resolve this; start playback in the Sonos app and control it with sonos, or use sonos play-url with a public URL (playback only, not account authentication)", status)
		}
	}
	return fmt.Errorf("smapi soap http %s", status)
}

func (c *SMAPIClient) buildCredentialsHeader(pair *SMAPITokenPair) string {
	creds := strings.Builder{}
	creds.WriteString(`<credentials xmlns="`)
	creds.WriteString(xmlEscapeAttr(smapiNamespace))
	creds.WriteString(`">`)
	creds.WriteString(`<deviceId>`)
	creds.WriteString(xmlEscapeText(c.DeviceID))
	creds.WriteString(`</deviceId>`)
	creds.WriteString(`<deviceProvider>Sonos</deviceProvider>`)

	switch c.Service.Auth {
	case MusicServiceAuthDeviceLink, MusicServiceAuthAppLink:
		creds.WriteString(`<context></context>`)
		if pair != nil {
			creds.WriteString(`<loginToken>`)
			creds.WriteString(`<token>`)
			creds.WriteString(xmlEscapeText(pair.AuthToken))
			creds.WriteString(`</token>`)
			if pair.PrivateKey != "" {
				creds.WriteString(`<key>`)
				creds.WriteString(xmlEscapeText(pair.PrivateKey))
				creds.WriteString(`</key>`)
			}
			creds.WriteString(`<householdId>`)
			creds.WriteString(xmlEscapeText(c.HouseholdID))
			creds.WriteString(`</householdId>`)
			creds.WriteString(`</loginToken>`)
		}
	}

	creds.WriteString(`</credentials>`)
	return creds.String()
}

func buildSMAPISOAPEnvelope(method string, args []soapArg, soapHeader string) []byte {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0"?>`)
	b.WriteString(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/">`)
	if strings.TrimSpace(soapHeader) != "" {
		b.WriteString(`<s:Header>`)
		b.WriteString(soapHeader)
		b.WriteString(`</s:Header>`)
	}
	b.WriteString(`<s:Body>`)
	b.WriteString(`<`)
	b.WriteString(xmlEscapeTag(method))
	b.WriteString(` xmlns="`)
	b.WriteString(xmlEscapeAttr(smapiNamespace))
	b.WriteString(`">`)
	// Some SMAPI servers require arguments in WSDL order.
	for _, arg := range args {
		writeSOAPArg(&b, arg.name, arg.value)
	}
	b.WriteString(`</`)
	b.WriteString(xmlEscapeTag(method))
	b.WriteString(`>`)
	b.WriteString(`</s:Body></s:Envelope>`)
	return []byte(b.String())
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func extractSOAPBodyFirstChild(raw []byte) ([]byte, error) {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	const soapEnvNS = "http://schemas.xmlsoap.org/soap/envelope/"
	inBody := false
	bodyDepth := 0
	var buf bytes.Buffer
	var enc *xml.Encoder
	var captureDepth int

	for {
		tok, err := dec.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if !inBody {
				if t.Name.Space == soapEnvNS && t.Name.Local == "Body" {
					inBody = true
					bodyDepth = 1
				}
				continue
			}
			if inBody && captureDepth == 0 && bodyDepth == 1 {
				// First child of Body.
				enc = xml.NewEncoder(&buf)
				_ = enc.EncodeToken(t)
				captureDepth = 1
				continue
			}
			if captureDepth > 0 {
				_ = enc.EncodeToken(t)
				captureDepth++
				continue
			}
			bodyDepth++
		case xml.EndElement:
			if captureDepth > 0 {
				_ = enc.EncodeToken(t)
				captureDepth--
				if captureDepth == 0 {
					_ = enc.Flush()
					return buf.Bytes(), nil
				}
				continue
			}
			if inBody {
				bodyDepth--
				if bodyDepth == 0 {
					inBody = false
				}
			}
		case xml.CharData:
			if captureDepth > 0 {
				_ = enc.EncodeToken(t)
			}
		}
	}
	return nil, errors.New("missing soap body content")
}

type soapFault struct {
	FaultCode   string `xml:"faultcode"`
	FaultString string `xml:"faultstring"`
}

func parseSOAPFault(raw []byte) (soapFault, bool) {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	var inFault bool
	var f soapFault
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "Fault" {
				inFault = true
				continue
			}
			if !inFault {
				continue
			}
			switch t.Name.Local {
			case "faultcode":
				var v string
				_ = dec.DecodeElement(&v, &t)
				f.FaultCode = strings.TrimSpace(v)
			case "faultstring":
				var v string
				_ = dec.DecodeElement(&v, &t)
				f.FaultString = strings.TrimSpace(v)
			}
		case xml.EndElement:
			if inFault && t.Name.Local == "Fault" {
				return f, f.FaultCode != "" || f.FaultString != ""
			}
		}
	}
	return soapFault{}, false
}

func extractAuthTokenPair(raw []byte) (authToken, privateKey string) {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "authToken":
			var v string
			_ = dec.DecodeElement(&v, &se)
			authToken = strings.TrimSpace(v)
		case "privateKey":
			var v string
			_ = dec.DecodeElement(&v, &se)
			privateKey = strings.TrimSpace(v)
		}
		if authToken != "" && privateKey != "" {
			return authToken, privateKey
		}
	}
	return authToken, privateKey
}
