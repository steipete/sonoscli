package sonos

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

const smapiSOAPAction = smapiNamespace + "#"

func TestSMAPIClient_BeginAndCompleteAuthentication_DeviceLink(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/smapi", func(w http.ResponseWriter, r *http.Request) {
		action := strings.Trim(r.Header.Get("SOAPACTION"), `"`)
		body, _ := ioReadAllLimit(r.Body, 1<<20)
		switch action {
		case smapiSOAPAction + "getDeviceLinkCode":
			if !checkSMAPIArgOrder(t, w, body, "householdId") {
				return
			}
			_, _ = w.Write([]byte(`<?xml version="1.0"?>
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/">
  <s:Body>
    <getDeviceLinkCodeResponse xmlns="http://www.sonos.com/Services/1.1">
      <getDeviceLinkCodeResult>
        <regUrl>https://example.com/link</regUrl>
        <linkCode>ABCD</linkCode>
        <linkDeviceId>DEVX</linkDeviceId>
      </getDeviceLinkCodeResult>
    </getDeviceLinkCodeResponse>
  </s:Body>
</s:Envelope>`))
		case smapiSOAPAction + "getDeviceAuthToken":
			if !checkSMAPIArgOrder(t, w, body, "householdId", "linkCode", "linkDeviceId") {
				return
			}
			_, _ = w.Write([]byte(`<?xml version="1.0"?>
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/">
  <s:Body>
    <getDeviceAuthTokenResponse xmlns="http://www.sonos.com/Services/1.1">
      <getDeviceAuthTokenResult>
        <authToken>tok</authToken>
        <privateKey>key</privateKey>
      </getDeviceAuthTokenResult>
    </getDeviceAuthTokenResponse>
  </s:Body>
</s:Envelope>`))
		default:
			t.Errorf("unexpected SOAPACTION: %q", action)
		}
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	store := newMemTokenStore()
	sm := &SMAPIClient{
		httpClient: srv.Client(),
		Service: MusicServiceDescriptor{
			ID:          "2311",
			Name:        "Spotify",
			SecureURI:   srv.URL + "/smapi",
			Auth:        MusicServiceAuthDeviceLink,
			ServiceType: "59271",
		},
		HouseholdID: "Sonos_TEST",
		DeviceID:    "RINCON_DEVICEID",
		TokenStore:  store,
	}

	begin, err := sm.BeginAuthentication(t.Context())
	if err != nil {
		t.Fatalf("BeginAuthentication: %v", err)
	}
	if begin.RegURL != "https://example.com/link" || begin.LinkCode != "ABCD" || begin.LinkDeviceID != "DEVX" {
		t.Fatalf("unexpected begin: %#v", begin)
	}

	pair, err := sm.CompleteAuthentication(t.Context(), begin.LinkCode, "")
	if err != nil {
		t.Fatalf("CompleteAuthentication: %v", err)
	}
	if pair.AuthToken != "tok" || pair.PrivateKey != "key" || pair.UpdatedAt.IsZero() {
		t.Fatalf("unexpected pair: %#v", pair)
	}
	if _, ok, _ := store.Load(sm.Service.ID, sm.HouseholdID); !ok {
		t.Fatalf("expected token to be stored")
	}
}

func TestCompleteAuthenticationToken(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, result string
		valid        bool
	}{
		{"token only", "<authToken> token-only </authToken>", true},
		{"missing token", "<privateKey>refresh-key</privateKey>", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := &FileSMAPITokenStore{path: filepath.Join(t.TempDir(), "tokens.json")}
			sm := &SMAPIClient{Service: MusicServiceDescriptor{ID: "233", SecureURI: "http://service.invalid", Auth: MusicServiceAuthDeviceLink}, HouseholdID: "Sonos_TEST", DeviceID: "RINCON_DEVICEID", TokenStore: store}
			sm.httpClient = &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
				if action := strings.Trim(r.Header.Get("SOAPACTION"), `"`); action != smapiSOAPAction+"getDeviceAuthToken" {
					t.Fatalf("unexpected SOAPACTION: %q", action)
				}
				return httpResponse(200, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body>
 <getDeviceAuthTokenResponse xmlns="http://www.sonos.com/Services/1.1"><getDeviceAuthTokenResult>`+tc.result+`</getDeviceAuthTokenResult></getDeviceAuthTokenResponse>
 </s:Body></s:Envelope>`), nil
			})}
			pair, err := sm.CompleteAuthentication(t.Context(), "ABCD", "")
			if (err == nil) != tc.valid {
				t.Fatalf("CompleteAuthentication: %v", err)
			}
			stored, ok, err := store.Load(sm.Service.ID, sm.HouseholdID)
			if err != nil || ok != tc.valid {
				t.Fatalf("Load: ok=%v err=%v", ok, err)
			}
			if tc.valid && (pair.AuthToken != "token-only" || stored.AuthToken != pair.AuthToken || pair.PrivateKey != "" || stored.PrivateKey != "") {
				t.Fatalf("unexpected pair: %+v stored %+v", pair, stored)
			}
		})
	}
}

func TestBeginAppLink(t *testing.T) {
	t.Parallel()
	var seenAppLinkBody string
	mux := http.NewServeMux()
	mux.HandleFunc("/smapi", func(w http.ResponseWriter, r *http.Request) {
		action := strings.Trim(r.Header.Get("SOAPACTION"), `"`)
		if action != smapiSOAPAction+"getAppLink" {
			t.Errorf("SOAPACTION: %q", action)
		}
		body, _ := ioReadAllLimit(r.Body, 1<<20)
		if !checkSMAPIArgOrder(t, w, body, "householdId", "hardware", "osVersion", "sonosAppName", "callbackPath") {
			return
		}
		seenAppLinkBody = string(body)
		_, _ = w.Write([]byte(`<?xml version="1.0"?>
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/">
  <s:Body>
    <getAppLinkResponse xmlns="http://www.sonos.com/Services/1.1">
      <getAppLinkResult>
        <authorizeAccount>
          <deviceLink>
            <regUrl>https://example.com/applink</regUrl>
            <linkCode>WXYZ</linkCode>
            <linkDeviceId>DEVY</linkDeviceId>
          </deviceLink>
        </authorizeAccount>
      </getAppLinkResult>
    </getAppLinkResponse>
  </s:Body>
</s:Envelope>`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	sm := &SMAPIClient{
		httpClient:  srv.Client(),
		Service:     MusicServiceDescriptor{Name: "Svc", SecureURI: srv.URL + "/smapi", Auth: MusicServiceAuthAppLink},
		HouseholdID: "Sonos_TEST",
		DeviceID:    "DEV",
		TokenStore:  newMemTokenStore(),
	}
	begin, err := sm.BeginAuthentication(t.Context())
	if err != nil {
		t.Fatalf("BeginAuthentication(AppLink): %v", err)
	}
	if begin.LinkCode != "WXYZ" || begin.RegURL != "https://example.com/applink" {
		t.Fatalf("unexpected begin: %#v", begin)
	}
	for _, want := range []string{
		"<callbackPath></callbackPath>",
		"<hardware>CLI</hardware>",
		"<osVersion>1.0</osVersion>",
		"<sonosAppName>sonoscli</sonosAppName>",
	} {
		if !strings.Contains(seenAppLinkBody, want) {
			t.Fatalf("expected AppLink request to contain %s, got: %s", want, seenAppLinkBody)
		}
	}
}

func TestBeginNativeAppLink(t *testing.T) {
	t.Parallel()
	// Some AppLink services, including Apple Music, return only native app URLs
	// when the request looks like it came from a Sonos mobile controller.
	var appLinkRequests int
	mux := http.NewServeMux()
	mux.HandleFunc("/smapi", func(w http.ResponseWriter, r *http.Request) {
		appLinkRequests++
		body, _ := ioReadAllLimit(r.Body, 1<<20)
		if !checkSMAPIArgOrder(t, w, body, "householdId", "hardware", "osVersion", "sonosAppName", "callbackPath") {
			return
		}
		bodyText := string(body)
		if appLinkRequests == 1 {
			_, _ = w.Write([]byte(`<?xml version="1.0"?>
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/">
  <s:Body>
    <ns2:getAppLinkResponse xmlns:ns2="http://www.sonos.com/Services/1.1">
      <ns2:getAppLinkResult>
        <ns2:callToAction/>
        <ns2:appUrlEncrypt>true</ns2:appUrlEncrypt>
      </ns2:getAppLinkResult>
    </ns2:getAppLinkResponse>
  </s:Body>
</s:Envelope>`))
			return
		}
		for _, want := range []string{
			"<hardware>iPhone15,2</hardware>",
			"<osVersion>Version 17.5</osVersion>",
			"<sonosAppName>ICRU_iPhone15,2</sonosAppName>",
			"sid%3D204%26OAuthDeviceID%3DSonos_TEST%26callbackPath%3D%2FaddAccount",
		} {
			if !strings.Contains(bodyText, want) {
				t.Errorf("expected AppLink retry request to contain %s, got: %s", want, bodyText)
			}
		}
		_, _ = w.Write([]byte(`<?xml version="1.0"?>
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/">
  <s:Body>
    <ns2:getAppLinkResponse xmlns:ns2="http://www.sonos.com/Services/1.1">
      <ns2:getAppLinkResult>
        <ns2:authorizeAccount>
          <ns2:appUrl>music://authorize</ns2:appUrl>
          <ns2:appUrlStringId>LoginAppleMusic</ns2:appUrlStringId>
        </ns2:authorizeAccount>
        <ns2:createAccount>
          <ns2:appUrl>music://trial</ns2:appUrl>
          <ns2:appUrlStringId>StartTrial</ns2:appUrlStringId>
        </ns2:createAccount>
        <ns2:appUrlEncrypt>true</ns2:appUrlEncrypt>
      </ns2:getAppLinkResult>
    </ns2:getAppLinkResponse>
  </s:Body>
</s:Envelope>`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	smApple := &SMAPIClient{
		httpClient:  srv.Client(),
		Service:     MusicServiceDescriptor{ID: "204", Name: "Apple Music", SecureURI: srv.URL + "/smapi", Auth: MusicServiceAuthAppLink},
		HouseholdID: "Sonos_TEST",
		DeviceID:    "DEV",
		TokenStore:  newMemTokenStore(),
	}
	appleBegin, err := smApple.BeginAuthentication(t.Context())
	if err != nil {
		t.Fatalf("BeginAuthentication(native AppLink): %v", err)
	}
	if appleBegin.AppURL != "music://authorize" || appleBegin.AppURLStringID != "LoginAppleMusic" || !appleBegin.AppURLEncrypt {
		t.Fatalf("unexpected native AppLink result: %#v", appleBegin)
	}
	if appleBegin.CreateAccountURL != "music://trial" || appleBegin.CreateAccountURLStringID != "StartTrial" {
		t.Fatalf("unexpected create-account AppLink result: %#v", appleBegin)
	}
	if appLinkRequests != 2 {
		t.Fatalf("expected AppLink retry, got %d requests", appLinkRequests)
	}
}

func TestBeginAnonymousService(t *testing.T) {
	t.Parallel()
	sm := &SMAPIClient{Service: MusicServiceDescriptor{Name: "Svc", Auth: MusicServiceAuthAnonymous}}
	if _, err := sm.BeginAuthentication(t.Context()); err == nil {
		t.Fatalf("expected error for unsupported auth")
	}
}

func TestSMAPI_BeginAuthentication_APIClientIdentityError(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name     string
		status   int
		body     string
		wantHint bool
	}{
		{"unregistered caller", http.StatusForbidden, `{"error":{"code":403,"status":"PERMISSION_DENIED","message":"Method doesn't allow unregistered callers (callers without established identity). Please use API Key or other form of API consumer identity to call this API. private account detail"}}`, true},
		{"other permission error", http.StatusForbidden, `{"error":{"status":"PERMISSION_DENIED","message":"private account detail"}}`, false},
		{"non JSON response", http.StatusForbidden, `<html>private account detail</html>`, false},
		{"other HTTP status", http.StatusUnauthorized, `{"error":{"status":"PERMISSION_DENIED","message":"Method doesn't allow unregistered callers. private account detail"}}`, false},
		{"other API status", http.StatusForbidden, `{"error":{"status":"UNAUTHENTICATED","message":"Method doesn't allow unregistered callers. private account detail"}}`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()
			c := &SMAPIClient{
				httpClient:  srv.Client(),
				Service:     MusicServiceDescriptor{ID: "284", Auth: MusicServiceAuthAppLink, SecureURI: srv.URL},
				HouseholdID: "test-household", DeviceID: "test-device", TokenStore: newMemTokenStore(),
			}
			_, err := c.BeginAuthentication(t.Context())
			if err == nil || !strings.Contains(err.Error(), http.StatusText(tt.status)) {
				t.Fatalf("expected HTTP status in error, got %v", err)
			}
			if got := strings.Contains(err.Error(), "API client identity"); got != tt.wantHint {
				t.Fatalf("API identity hint = %v, want %v: %v", got, tt.wantHint, err)
			}
			if tt.wantHint && (!strings.Contains(err.Error(), "Sonos app") || !strings.Contains(err.Error(), "sonos play-url") || !strings.Contains(err.Error(), "not account authentication")) {
				t.Fatalf("missing supported playback alternative and authentication distinction: %v", err)
			}
			if strings.Contains(err.Error(), "private account detail") {
				t.Fatalf("error exposed response body: %v", err)
			}
		})
	}
}
