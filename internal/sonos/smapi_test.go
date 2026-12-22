package sonos

import (
	"cmp"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type memTokenStore struct {
	m                map[string]SMAPITokenPair
	saveErr          error
	loadErr          error
	loadErrAfterSave error
}

func newMemTokenStore() *memTokenStore {
	return &memTokenStore{m: map[string]SMAPITokenPair{}}
}

func (s *memTokenStore) Load(serviceID, householdID string) (SMAPITokenPair, bool, error) {
	if s.loadErr != nil {
		return SMAPITokenPair{}, false, s.loadErr
	}
	p, ok := s.m[smapiTokenKey(serviceID, householdID)]
	return p, ok, nil
}

func (s *memTokenStore) Save(serviceID, householdID string, pair SMAPITokenPair) error {
	if s.saveErr != nil {
		return s.saveErr
	}
	s.m[smapiTokenKey(serviceID, householdID)] = pair
	s.loadErr = s.loadErrAfterSave
	return nil
}

func TestSMAPISearch(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ service, category, token, key string }{
		{"9", "tracks", "T1", "K1"},
		{"233", "shows", "TOKEN", ""},
	} {
		t.Run(tc.category, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := r.Header.Get("SOAPACTION"); got != `"http://www.sonos.com/Services/1.1#search"` {
					t.Errorf("SOAPACTION: %q", got)
				}
				body, _ := ioReadAllLimit(r.Body, 1<<20)
				if !checkSMAPIArgOrder(t, w, body, "id", "term", "index", "count") {
					return
				}
				text := string(body)
				if !strings.Contains(text, "<token>"+tc.token+"</token>") || strings.Contains(text, "<key>") != (tc.key != "") || tc.key != "" && !strings.Contains(text, "<key>"+tc.key+"</key>") {
					t.Errorf("unexpected credentials: %s", text)
				}
				_, _ = io.WriteString(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body>
 <searchResponse xmlns="http://www.sonos.com/Services/1.1"><searchResult>
 <index>0</index><count>1</count><total>1</total>
 <mediaMetadata><id>spotify:track:abc</id><itemType>track</itemType><title>Gareth Emery</title><mimeType>audio/x-spotify</mimeType></mediaMetadata>
 </searchResult></searchResponse></s:Body></s:Envelope>`)
			}))
			t.Cleanup(srv.Close)
			store := newMemTokenStore()
			if err := store.Save(tc.service, "Sonos_ABC", SMAPITokenPair{AuthToken: tc.token, PrivateKey: tc.key}); err != nil {
				t.Fatal(err)
			}
			c := &SMAPIClient{
				httpClient: srv.Client(), Service: MusicServiceDescriptor{ID: tc.service, SecureURI: srv.URL, Auth: MusicServiceAuthDeviceLink},
				HouseholdID: "Sonos_ABC", DeviceID: "DEV", TokenStore: store, searchPrefixMap: map[string]string{tc.category: "search:track"},
			}
			res, err := c.Search(t.Context(), tc.category, "gareth", 0, 10)
			if err != nil || res.Total != 1 || len(res.MediaMetadata) != 1 || res.MediaMetadata[0].ID != "spotify:track:abc" {
				t.Fatalf("Search = %+v, %v", res, err)
			}
		})
	}
}

func TestSMAPI_TokenRefresh(t *testing.T) {
	t.Parallel()
	saveErr := errors.New("could not write tokens")
	loadErr := errors.New("could not read tokens")
	for _, tc := range []struct {
		name       string
		storedKey  string
		privateKey string // returned by the service
		saveErr    error
		loadErr    error
	}{
		{name: "full pair", storedKey: "OLDK", privateKey: "NEWK"},
		{name: "service omits the unchanged key", storedKey: "OLDK"},
		{name: "token-only account"},
		{name: "save failure", storedKey: "OLDK", privateKey: "NEWK", saveErr: saveErr},
		{name: "credential reload failure", storedKey: "OLDK", privateKey: "NEWK", loadErr: loadErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var keyXML string
			if tc.privateKey != "" {
				keyXML = "<ms:privateKey>" + tc.privateKey + "</ms:privateKey>"
			}
			wantKey := cmp.Or(tc.privateKey, tc.storedKey)
			calls := 0
			client := &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				body, err := ioReadAllLimit(r.Body, 1<<20)
				if err != nil {
					return nil, err
				}
				text := string(body)
				if calls == 1 {
					if !strings.Contains(text, "<token>OLD</token>") || strings.Contains(text, "<key>OLDK</key>") != (tc.storedKey != "") {
						t.Errorf("first request missing original credentials: %s", text)
					}
					return httpResponse(http.StatusInternalServerError, `<?xml version="1.0"?>
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/">
  <s:Body>
    <s:Fault>
      <faultcode>Client.TokenRefreshRequired</faultcode>
      <faultstring>TokenRefreshRequired</faultstring>
      <detail xmlns:ms="http://www.sonos.com/Services/1.1">
        <ms:RefreshAuthTokenResult>
          <ms:authToken>NEW</ms:authToken>`+keyXML+`
        </ms:RefreshAuthTokenResult>
      </detail>
    </s:Fault>
  </s:Body>
</s:Envelope>`), nil
				}

				if !strings.Contains(text, "<token>NEW</token>") {
					t.Errorf("retry missing refreshed token: %s", text)
				}
				if wantKey == "" && strings.Contains(text, "<key>") {
					t.Errorf("token-only retry unexpectedly included a key: %s", text)
				}
				if wantKey != "" && !strings.Contains(text, "<key>"+wantKey+"</key>") {
					t.Errorf("retry missing key %q: %s", wantKey, text)
				}
				return httpResponse(http.StatusOK, `<?xml version="1.0"?>
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/">
  <s:Body>
    <searchResponse xmlns="http://www.sonos.com/Services/1.1">
      <searchResult><index>0</index><count>0</count><total>0</total></searchResult>
    </searchResponse>
  </s:Body>
</s:Envelope>`), nil
			})}
			store := newMemTokenStore()
			if err := store.Save("9", "Sonos_ABC", SMAPITokenPair{AuthToken: "OLD", PrivateKey: tc.storedKey}); err != nil {
				t.Fatalf("Save: %v", err)
			}
			store.saveErr = tc.saveErr
			store.loadErrAfterSave = tc.loadErr
			c := &SMAPIClient{
				httpClient: client,
				Service: MusicServiceDescriptor{
					ID:        "9",
					Name:      "Spotify",
					SecureURI: "https://smapi.example",
					Auth:      MusicServiceAuthDeviceLink,
				},
				HouseholdID:     "Sonos_ABC",
				DeviceID:        "DEV",
				TokenStore:      store,
				searchPrefixMap: map[string]string{"tracks": "search:track"},
			}

			_, err := c.Search(t.Context(), "tracks", "x", 0, 10)
			wantErr := tc.saveErr
			if wantErr == nil {
				wantErr = tc.loadErr
			}
			if wantErr != nil {
				if !errors.Is(err, wantErr) {
					t.Errorf("Search: got %v, want %v", err, wantErr)
				}
				if calls != 1 {
					t.Errorf("got %d requests, want one before the token store error", calls)
				}
				return
			}
			if err != nil || calls != 2 {
				t.Fatalf("Search: got %d requests and %v, want two requests and success", calls, err)
			}
			p, ok, err := store.Load("9", "Sonos_ABC")
			if err != nil || !ok || p.AuthToken != "NEW" || p.PrivateKey != wantKey {
				t.Fatalf("expected refreshed tokens to be stored, got %#v, %v", p, err)
			}
		})
	}
}

func TestSMAPI_OptionalLoginToken(t *testing.T) {
	t.Parallel()
	loadErr := errors.New("token store unavailable")
	const hint = "service not authenticated: run `sonos auth smapi begin`/`complete`"
	for _, tc := range []struct {
		name        string
		auth        MusicServiceAuthType
		linked      bool
		loadErr     error
		fault       string
		wantMessage string
	}{
		{name: "unlinked DeviceLink success", auth: MusicServiceAuthDeviceLink},
		{name: "unlinked AppLink success", auth: MusicServiceAuthAppLink},
		{name: "unlinked DeviceLink fault", auth: MusicServiceAuthDeviceLink, fault: "authTokenExpired", wantMessage: hint},
		{name: "unlinked AppLink fault", auth: MusicServiceAuthAppLink, fault: "Login token is required.", wantMessage: hint},
		{name: "linked success", auth: MusicServiceAuthDeviceLink, linked: true},
		{name: "linked fault", auth: MusicServiceAuthAppLink, linked: true, fault: "authTokenExpired", wantMessage: "smapi fault: s:Client:"},
		{name: "store failure", auth: MusicServiceAuthDeviceLink, loadErr: loadErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				body, err := ioReadAllLimit(r.Body, 1<<20)
				if err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if bytesHaveLogin := strings.Contains(string(body), "<loginToken>"); bytesHaveLogin != tc.linked {
					t.Errorf("login token header present = %v, want %v", bytesHaveLogin, tc.linked)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				const start = `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body>`
				const end = `</s:Body></s:Envelope>`
				if tc.fault != "" {
					w.WriteHeader(http.StatusInternalServerError)
					_, _ = io.WriteString(w, start+`<s:Fault><faultcode>s:Client</faultcode><faultstring>`+tc.fault+`</faultstring></s:Fault>`+end)
					return
				}
				_, _ = io.WriteString(w, start+`<searchResponse><searchResult><total>1</total></searchResult></searchResponse>`+end)
			}))
			t.Cleanup(srv.Close)

			store := newMemTokenStore()
			if tc.linked {
				if err := store.Save("303", "Sonos_ABC", SMAPITokenPair{AuthToken: "stored-token", PrivateKey: "stored-key"}); err != nil {
					t.Fatal(err)
				}
			}
			store.loadErr = tc.loadErr
			c := &SMAPIClient{
				httpClient: srv.Client(), Service: MusicServiceDescriptor{ID: "303", Auth: tc.auth, SecureURI: srv.URL},
				HouseholdID: "Sonos_ABC", DeviceID: "DEV", TokenStore: store,
				searchPrefixMap: map[string]string{"stations": "search:station"},
			}
			res, err := c.Search(t.Context(), "stations", "x", 0, 10)
			if tc.loadErr != nil {
				if !errors.Is(err, tc.loadErr) || calls.Load() != 0 {
					t.Fatalf("Search: %v, requests: %d", err, calls.Load())
				}
				return
			}
			if calls.Load() != 1 {
				t.Fatalf("got %d requests, want 1", calls.Load())
			}
			if tc.fault == "" {
				if err != nil || res.Total != 1 {
					t.Fatalf("Search: %+v, %v", res, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantMessage) || !strings.Contains(err.Error(), tc.fault) {
				t.Fatalf("Search: %v, want %q and %q", err, tc.wantMessage, tc.fault)
			}
			if tc.linked && strings.Contains(err.Error(), hint) {
				t.Fatalf("linked service reported as not linked: %v", err)
			}
		})
	}
}

func TestSMAPI_GetMetadata_Success(t *testing.T) {
	t.Parallel()
	var seenBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("SOAPACTION"); got != `"http://www.sonos.com/Services/1.1#getMetadata"` {
			t.Errorf("unexpected SOAPACTION: %q", got)
		}
		b, _ := ioReadAllLimit(r.Body, 1<<20)
		seenBody = string(b)
		if !checkSMAPIArgOrder(t, w, b, "id", "index", "count", "recursive") {
			return
		}
		w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
		_, _ = w.Write([]byte(`<?xml version="1.0"?>
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/">
  <s:Body>
    <getMetadataResponse xmlns="http://www.sonos.com/Services/1.1">
      <getMetadataResult>
        <index>0</index><count>2</count><total>2</total>
        <mediaCollection>
          <id>spotify:playlist:pl123</id>
          <itemType>playlist</itemType>
          <title>My Playlist</title>
        </mediaCollection>
        <mediaMetadata>
          <id>spotify:track:abc</id>
          <itemType>track</itemType>
          <title>Track Title</title>
          <mimeType>audio/x-spotify</mimeType>
        </mediaMetadata>
      </getMetadataResult>
    </getMetadataResponse>
  </s:Body>
</s:Envelope>`))
	}))
	defer srv.Close()

	store := newMemTokenStore()
	if err := store.Save("9", "Sonos_ABC", SMAPITokenPair{AuthToken: "T1", PrivateKey: "K1", UpdatedAt: time.Now().UTC()}); err != nil {
		t.Fatalf("Save: %v", err)
	}

	c := &SMAPIClient{
		httpClient: srv.Client(),
		Service: MusicServiceDescriptor{
			ID:        "9",
			Name:      "Spotify",
			SecureURI: srv.URL,
			Auth:      MusicServiceAuthDeviceLink,
		},
		HouseholdID:     "Sonos_ABC",
		DeviceID:        "DEV",
		TokenStore:      store,
		searchPrefixMap: map[string]string{"tracks": "search:track"},
	}

	res, err := c.GetMetadata(t.Context(), "root", 0, 50, false)
	if err != nil {
		t.Fatalf("GetMetadata: %v", err)
	}
	if res.Total != 2 {
		t.Fatalf("unexpected total: %d", res.Total)
	}
	if len(res.MediaCollection) != 1 || res.MediaCollection[0].ID != "spotify:playlist:pl123" {
		t.Fatalf("unexpected mediaCollection: %#v", res.MediaCollection)
	}
	if len(res.MediaMetadata) != 1 || res.MediaMetadata[0].ID != "spotify:track:abc" {
		t.Fatalf("unexpected mediaMetadata: %#v", res.MediaMetadata)
	}
	if !strings.Contains(seenBody, "<token>T1</token>") || !strings.Contains(seenBody, "<key>K1</key>") {
		t.Fatalf("request missing credentials header: %s", seenBody)
	}
}

func checkSMAPIArgOrder(t *testing.T, w http.ResponseWriter, body []byte, want ...string) bool {
	t.Helper()
	var request struct {
		Args []struct{ XMLName xml.Name } `xml:",any"`
	}
	err := decodeSOAPBody(body, &request)
	var names []string
	for _, arg := range request.Args {
		names = append(names, arg.XMLName.Local)
	}
	if err != nil || !slices.Equal(names, want) {
		t.Errorf("SMAPI arguments = %v, want %v (decode error: %v)", names, want, err)
		w.WriteHeader(http.StatusBadRequest)
		return false
	}
	return true
}

func TestNewSMAPIClient(t *testing.T) {
	t.Parallel()

	if _, err := NewSMAPIClient(t.Context(), nil, MusicServiceDescriptor{SecureURI: "x"}, newMemTokenStore()); err == nil {
		t.Fatalf("expected error for nil speaker")
	}
	if _, err := NewSMAPIClient(t.Context(), &Client{}, MusicServiceDescriptor{}, newMemTokenStore()); err == nil {
		t.Fatalf("expected error for missing SecureURI")
	}
	if _, err := NewSMAPIClient(t.Context(), &Client{}, MusicServiceDescriptor{SecureURI: "x"}, nil); err == nil {
		t.Fatalf("expected error for nil token store")
	}

	rt := roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		action := r.Header.Get("SOAPACTION")
		switch {
		case strings.Contains(action, "DeviceProperties:1#GetHouseholdID"):
			return httpResponse(200, `<?xml version="1.0"?>
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/">
  <s:Body>
    <u:GetHouseholdIDResponse xmlns:u="urn:schemas-upnp-org:service:DeviceProperties:1">
      <CurrentHouseholdID>Sonos_TEST</CurrentHouseholdID>
    </u:GetHouseholdIDResponse>
  </s:Body>
</s:Envelope>`), nil
		case strings.Contains(action, "SystemProperties:1#GetString"):
			return httpResponse(200, `<?xml version="1.0"?>
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/">
  <s:Body>
    <u:GetStringResponse xmlns:u="urn:schemas-upnp-org:service:SystemProperties:1">
      <StringValue>RINCON_DEVICEID</StringValue>
    </u:GetStringResponse>
  </s:Body>
</s:Envelope>`), nil
		default:
			t.Fatalf("unexpected SOAPACTION: %q", action)
			return nil, nil
		}
	})

	speaker := &Client{
		IP:   "192.0.2.1",
		Port: 1400,
		HTTP: &http.Client{Timeout: time.Second, Transport: rt},
	}
	store := newMemTokenStore()
	svc := MusicServiceDescriptor{ID: "2311", Name: "Spotify", SecureURI: "https://example.invalid/smapi", Auth: MusicServiceAuthDeviceLink}

	sm, err := NewSMAPIClient(t.Context(), speaker, svc, store)
	if err != nil {
		t.Fatalf("NewSMAPIClient: %v", err)
	}
	if sm.HouseholdID != "Sonos_TEST" || sm.DeviceID != "RINCON_DEVICEID" {
		t.Fatalf("unexpected ids: household=%q device=%q", sm.HouseholdID, sm.DeviceID)
	}
}

func TestSMAPIRefreshOnlyOnce(t *testing.T) {
	t.Parallel()
	store := newMemTokenStore()
	if err := store.Save("9", "house", SMAPITokenPair{AuthToken: "old"}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	c := &SMAPIClient{Service: MusicServiceDescriptor{ID: "9", SecureURI: "https://service.invalid", Auth: MusicServiceAuthDeviceLink}, HouseholdID: "house", TokenStore: store}
	c.httpClient = &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		body, _ := ioReadAllLimit(r.Body, 1<<20)
		if calls > 2 {
			t.Fatal("retried a second refresh")
		}
		if calls == 2 && !strings.Contains(string(body), "<token>new</token><key>key</key>") {
			t.Errorf("missing refreshed credentials: %s", body)
		}
		return httpResponse(500, `<env xmlns:x="urn:fault"><extra><x:Fault><x:faultcode> Client.TokenRefreshRequired </x:faultcode><faultstring> again </faultstring>
 <detail><nested xmlns="urn:refresh"><keyInfo><privateKey> key </privateKey></keyInfo><authToken> new </authToken></nested></detail>
 </x:Fault></extra></env>`), nil
	})}
	_, err := c.GetMetadata(t.Context(), "", 0, 0, false)
	if calls != 2 || err == nil || err.Error() != "smapi fault after refresh: Client.TokenRefreshRequired: again" {
		t.Fatalf("requests %d, error %v", calls, err)
	}
}
