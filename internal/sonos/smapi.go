package sonos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const smapiNamespace = "http://www.sonos.com/Services/1.1"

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
		httpClient:  speaker.HTTP,
		Service:     svc,
		HouseholdID: hh,
		DeviceID:    deviceID,
		TokenStore:  store,
	}, nil
}

const authHint = "service not authenticated: run `sonos auth smapi begin`/`complete`"

type smapiCallOptions struct {
	AllowUnauthed bool
}

func (c *SMAPIClient) smapiCallInto(ctx context.Context, method string, args []soapArg, out any, opts smapiCallOptions) error {
	endpointURL := strings.TrimSpace(c.Service.SecureURI)
	if endpointURL == "" {
		return errors.New("missing service SecureUri")
	}

	for refreshed := false; ; refreshed = true {
		var pair *SMAPITokenPair
		loadToken := c.usesLinkAuth() && (!opts.AllowUnauthed || refreshed)
		if loadToken {
			var err error
			pair, err = c.loginToken(refreshed)
			if err != nil {
				return err
			}
		}
		resp, err := c.sendSMAPIRequest(ctx, endpointURL, method, args, pair)
		if err != nil {
			return err
		}
		if resp.statusCode == http.StatusOK {
			return decodeSOAPBody(resp.body, out)
		}
		fault, err := resp.fault()
		if err != nil {
			return err
		}
		if err := fault.checkRefresh(loadToken && pair == nil, refreshed); err != nil {
			return err
		}
		if err := c.refreshToken(resp.body, fault.FaultCode); err != nil {
			return err
		}
	}
}

func (f soapFault) checkRefresh(unlinked, refreshed bool) error {
	switch {
	case unlinked:
		return fmt.Errorf("%s (%s: %s)", authHint, f.FaultCode, f.FaultString)
	case refreshed:
		return fmt.Errorf("smapi fault after refresh: %s: %s", f.FaultCode, f.FaultString)
	case !strings.Contains(f.FaultCode, "Client.TokenRefreshRequired"):
		return fmt.Errorf("smapi fault: %s: %s", f.FaultCode, f.FaultString)
	}
	return nil
}

type smapiResponse struct {
	statusCode int
	status     string
	body       []byte
}

func (c *SMAPIClient) sendSMAPIRequest(ctx context.Context, endpointURL, method string, args []soapArg, pair *SMAPITokenPair) (smapiResponse, error) {
	req, err := newSOAPRequest(ctx, endpointURL, smapiNamespace, method, c.buildCredentialsHeader(pair), args)
	if err != nil {
		return smapiResponse{}, err
	}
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

type soapFault struct {
	FaultCode   string `xml:"faultcode"`
	FaultString string `xml:"faultstring"`
}

func (r smapiResponse) fault() (soapFault, error) {
	var f soapFault
	if r.statusCode == http.StatusInternalServerError && decodeFirst(r.body, "Fault", &f) == nil {
		f.FaultCode = strings.TrimSpace(f.FaultCode)
		f.FaultString = strings.TrimSpace(f.FaultString)
		if f.FaultCode != "" || f.FaultString != "" {
			return f, nil
		}
	}
	return f, smapiHTTPError(r.statusCode, r.status, r.body)
}
