package sonos

import (
	"cmp"
	"context"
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

func TestSMAPI_Search_Success(t *testing.T) {
	var seenBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("SOAPACTION"); got != `"http://www.sonos.com/Services/1.1#search"` {
			t.Fatalf("unexpected SOAPACTION: %q", got)
		}
		b, _ := ioReadAllLimit(r.Body, 1<<20)
		seenBody = string(b)
		if !checkSMAPIArgOrder(t, w, b, "id", "term", "index", "count") {
			return
		}
		w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
		_, _ = w.Write([]byte(`<?xml version="1.0"?>
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/">
  <s:Body>
    <searchResponse xmlns="http://www.sonos.com/Services/1.1">
      <searchResult>
        <index>0</index><count>1</count><total>1</total>
        <mediaMetadata>
          <id>spotify:track:abc</id>
          <itemType>track</itemType>
          <title>Gareth Emery</title>
          <mimeType>audio/x-spotify</mimeType>
        </mediaMetadata>
      </searchResult>
    </searchResponse>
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

	res, err := c.Search(context.Background(), "tracks", "gareth", 0, 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if res.Total != 1 || len(res.MediaMetadata) != 1 {
		t.Fatalf("unexpected result: %#v", res)
	}
	if res.MediaMetadata[0].ID != "spotify:track:abc" {
		t.Fatalf("unexpected item id: %q", res.MediaMetadata[0].ID)
	}
	if !strings.Contains(seenBody, "<token>T1</token>") || !strings.Contains(seenBody, "<key>K1</key>") {
		t.Fatalf("request missing credentials header: %s", seenBody)
	}
}

func TestSMAPI_Search_TokenWithoutPrivateKey(t *testing.T) {
	var seenBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := ioReadAllLimit(r.Body, 1<<20)
		seenBody = string(body)
		w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
		_, _ = w.Write([]byte(`<?xml version="1.0"?>
<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/">
  <s:Body>
    <searchResponse xmlns="http://www.sonos.com/Services/1.1">
      <searchResult><index>0</index><count>0</count><total>0</total></searchResult>
    </searchResponse>
  </s:Body>
</s:Envelope>`))
	}))
	defer srv.Close()

	store := newMemTokenStore()
	if err := store.Save("233", "Sonos_ABC", SMAPITokenPair{AuthToken: "TOKEN"}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	c := &SMAPIClient{
		httpClient: srv.Client(),
		Service: MusicServiceDescriptor{
			ID:        "233",
			Name:      "Pocket Casts",
			SecureURI: srv.URL,
			Auth:      MusicServiceAuthDeviceLink,
		},
		HouseholdID:     "Sonos_ABC",
		DeviceID:        "DEV",
		TokenStore:      store,
		searchPrefixMap: map[string]string{"shows": "search:show"},
	}

	if _, err := c.Search(context.Background(), "shows", "test", 0, 10); err != nil {
		t.Fatalf("Search: %v", err)
	}
	if !strings.Contains(seenBody, "<token>TOKEN</token>") {
		t.Fatalf("request missing auth token: %s", seenBody)
	}
	if strings.Contains(seenBody, "<key>") {
		t.Fatalf("request unexpectedly included an empty private key: %s", seenBody)
	}
}

func TestSMAPI_TokenRefresh(t *testing.T) {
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
	var seenBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("SOAPACTION"); got != `"http://www.sonos.com/Services/1.1#getMetadata"` {
			t.Fatalf("unexpected SOAPACTION: %q", got)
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

	res, err := c.GetMetadata(context.Background(), "root", 0, 50, false)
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

func ioReadAllLimit(r io.ReadCloser, limit int64) ([]byte, error) {
	defer func() { _ = r.Close() }()
	return io.ReadAll(io.LimitReader(r, limit))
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

func TestDecodeSOAPBody(t *testing.T) {
	const start = `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Header><title>ignore</title></s:Header><s:Body>`
	const end = `</s:Body></s:Envelope>`
	var out struct {
		Title string `xml:"title"`
	}
	payload := start + `<result xmlns="urn:music"><title>A &amp; B</title></result><other><title>ignore</title></other>` + end
	if err := decodeSOAPBody([]byte(payload), &out); err != nil || out.Title != "A & B" {
		t.Fatalf("title = %q, err = %v", out.Title, err)
	}
	for _, invalid := range []string{start + end, start + "<broken>" + end, "<Body><result/></Body>"} {
		if err := decodeSOAPBody([]byte(invalid), &out); err == nil {
			t.Errorf("accepted invalid response %q", invalid)
		}
	}
}
