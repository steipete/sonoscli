package sonos

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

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
			Result smapiDeviceLink `xml:"getDeviceLinkCodeResult"`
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

type smapiDeviceLink struct {
	RegURL       string `xml:"regUrl"`
	LinkCode     string `xml:"linkCode"`
	LinkDeviceID string `xml:"linkDeviceId"`
}

type smapiAppLinkAction struct {
	AppURL         string          `xml:"appUrl"`
	AppURLStringID string          `xml:"appUrlStringId"`
	DeviceLink     smapiDeviceLink `xml:"deviceLink"`
}

func appLinkCallbackPath(serviceID, householdID string) string {
	state := "sid=" + strings.TrimSpace(serviceID) + "&OAuthDeviceID=" + strings.TrimSpace(householdID) + "&callbackPath=/addAccount"
	return "sonos://x-callback-url/addAccount?state=" + url.QueryEscape(state)
}

func (c *SMAPIClient) CompleteAuthentication(ctx context.Context, linkCode, linkDeviceID string) (SMAPITokenPair, error) {
	linkCode = strings.TrimSpace(linkCode)
	linkDeviceID = cmp.Or(strings.TrimSpace(linkDeviceID), c.DeviceID)
	if linkCode == "" {
		return SMAPITokenPair{}, errors.New("linkCode is required")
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

func (c *SMAPIClient) refreshToken(raw []byte, code string) error {
	var token, key string
	_ = decodeFirst(raw, "authToken", &token)
	_ = decodeFirst(raw, "privateKey", &key)
	token, key = strings.TrimSpace(token), strings.TrimSpace(key)
	if token == "" {
		return fmt.Errorf("token refresh required but no new token found: %s", code)
	}
	if key == "" {
		// Services must repeat an unchanged key. If one forgets, dropping the stored
		// key would force the user to relink; token-only accounts have none to keep.
		stored, _, err := c.TokenStore.Load(c.Service.ID, c.HouseholdID)
		if err != nil {
			return err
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
		return fmt.Errorf("save refreshed SMAPI credentials: %w", err)
	}
	return nil
}

func (c *SMAPIClient) loginToken(refreshed bool) (*SMAPITokenPair, error) {
	stored, ok, err := c.TokenStore.Load(c.Service.ID, c.HouseholdID)
	if err != nil {
		return nil, err
	}
	if ok {
		return &stored, nil
	}
	if refreshed {
		return nil, errors.New(authHint)
	}
	return nil, nil
}

func (c *SMAPIClient) usesLinkAuth() bool {
	return c.Service.Auth == MusicServiceAuthDeviceLink || c.Service.Auth == MusicServiceAuthAppLink
}

func (c *SMAPIClient) buildCredentialsHeader(pair *SMAPITokenPair) string {
	header := `<credentials xmlns="` + smapiNamespace + `"><deviceId>` + xmlEscapeText(c.DeviceID) + `</deviceId><deviceProvider>Sonos</deviceProvider>`
	if c.usesLinkAuth() {
		header += "<context></context>"
		if pair != nil {
			header += "<loginToken><token>" + xmlEscapeText(pair.AuthToken) + "</token>"
			if pair.PrivateKey != "" {
				header += "<key>" + xmlEscapeText(pair.PrivateKey) + "</key>"
			}
			header += "<householdId>" + xmlEscapeText(c.HouseholdID) + "</householdId></loginToken>"
		}
	}
	return header + "</credentials>"
}
