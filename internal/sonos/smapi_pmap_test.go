package sonos

import (
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
)

func TestParsePresentationMapXML(t *testing.T) {
	t.Parallel()
	const categories = `<SearchCategories>
 <Category id="tracks" mappedId="search:track"/><Category id="albums" mappedID="search:album"/>
 <Category id="artists" mappedId="artist"/><CustomCategory stringId="Blogs" mappedId="SBLG"/>
 </SearchCategories>`
	for _, raw := range []string{"<PresentationMap>" + categories + "</PresentationMap>", `<Presentation><PresentationMap type="Search"><Match>` + categories + "</Match></PresentationMap></Presentation>"} {
		got, err := parsePresentationMapXML([]byte(raw))
		want := map[string]string{"tracks": "search:track", "albums": "search:album", "artists": "artist", "Blogs": "SBLG"}
		if err != nil || !maps.Equal(got, want) {
			t.Errorf("categories = %v, %v", got, err)
		}
	}
}

func TestSMAPI_PresentationMapFetching(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/manifest", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"presentationMap":{"uri":"` + r.Host + `/pmap"}}`))
	})
	mux.HandleFunc("/manifest_missing", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	})
	mux.HandleFunc("/pmap", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<?xml version="1.0"?>
<PresentationMap>
  <SearchCategories>
    <Category id="tracks" mappedId="search:track" />
    <Category id="albums" mappedID="search:album" />
    <CustomCategory stringId="Blogs" mappedId="SBLG" />
  </SearchCategories>
</PresentationMap>`))
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	u, _ := url.Parse(srv.URL)
	manifestURL := srv.URL + "/manifest"
	pmapURL, err := fetchPresentationMapURIFromManifest(t.Context(), srv.Client(), manifestURL)
	if err != nil {
		t.Fatalf("fetchPresentationMapURIFromManifest: %v", err)
	}
	if !strings.Contains(pmapURL, u.Host) {
		t.Fatalf("unexpected pmap url: %q", pmapURL)
	}

	m, err := fetchAndParsePresentationMap(t.Context(), srv.Client(), srv.URL+"/pmap")
	if err != nil {
		t.Fatalf("fetchAndParsePresentationMap: %v", err)
	}
	if m["tracks"] != "search:track" || m["albums"] != "search:album" || m["Blogs"] != "SBLG" {
		t.Fatalf("unexpected map: %#v", m)
	}

	if _, err := fetchPresentationMapURIFromManifest(t.Context(), srv.Client(), srv.URL+"/manifest_missing"); err == nil {
		t.Fatalf("expected error for missing presentationMap")
	}
}

func TestSMAPI_TuneInCategoriesWithoutPresentationMap(t *testing.T) {
	t.Parallel()
	c := &SMAPIClient{Service: MusicServiceDescriptor{Name: "TuneIn"}}
	cats, err := c.SearchCategories(t.Context())
	if err != nil || strings.Join(cats, ",") != "podcasts,stations" {
		t.Fatalf("categories = %v, %v", cats, err)
	}
}

func TestSMAPI_TuneInSearchUsesManifestCategories(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.HandleFunc("/manifest", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"presentationMap":{"uri":"http://`+r.Host+`/pmap"}}`)
	})
	mux.HandleFunc("/pmap", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `<PresentationMap><SearchCategories>
<Category id="stations" mappedId="search:station" />
<Category id="podcasts" mappedId="search:show" />
</SearchCategories></PresentationMap>`)
	})
	mux.HandleFunc("/smapi", func(w http.ResponseWriter, r *http.Request) {
		body, _ := ioReadAllLimit(r.Body, 1<<20)
		if !checkSMAPIArgOrder(t, w, body, "id", "term", "index", "count") {
			return
		}
		args, err := parseSOAPResponse(body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><searchResponse><searchResult><count>1</count><total>1</total><mediaMetadata><itemType>stream</itemType>`+
			`<id>`+xmlEscapeText(args["id"])+`</id>`+
			`</mediaMetadata></searchResult></searchResponse></s:Body></s:Envelope>`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := &SMAPIClient{httpClient: srv.Client(), Service: MusicServiceDescriptor{
		Name: "TuneIn", Auth: MusicServiceAuthAnonymous, ManifestURI: srv.URL + "/manifest", SecureURI: srv.URL + "/smapi",
	}}
	cats, err := c.SearchCategories(t.Context())
	if err != nil || strings.Join(cats, ",") != "podcasts,stations" {
		t.Fatalf("TuneIn categories = %v, %v", cats, err)
	}
	for category, id := range map[string]string{"stations": "search:station", "podcasts": "search:show"} {
		res, err := c.Search(t.Context(), category, "test", 0, 10)
		if err != nil || len(res.MediaMetadata) != 1 || res.MediaMetadata[0].ID != id {
			t.Fatalf("search %q = %+v, %v, want %q", category, res, err, id)
		}
	}
}

func TestSMAPICachedCategories(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		categories map[string]string
		want       []string
	}{
		{map[string]string{"tracks": "TR", "albums": "AL"}, []string{"albums", "tracks"}},
		{map[string]string{}, []string{}},
	} {
		c := &SMAPIClient{searchPrefixMap: tc.categories}
		got, err := c.SearchCategories(t.Context())
		if err != nil || got == nil || !slices.Equal(got, tc.want) {
			t.Errorf("categories = %#v, %v", got, err)
		}
	}
}
