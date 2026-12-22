package cli

import (
	"net/http"
	"strings"
	"testing"
)

func spotifyWeb(h *household) {
	h.override["POST /api/token"] = func(*http.Request, string) (*http.Response, error) {
		return response(200, `{"access_token":"fake","expires_in":3600}`), nil
	}
	h.override["GET /v1/search"] = func(*http.Request, string) (*http.Response, error) {
		return response(200, `{"tracks":{"items":[{"id":"t1","uri":"spotify:track:t1","name":"Song 1","artists":[{"name":"Artist"}]}]},"playlists":{"items":[null,{"id":"p1","uri":"spotify:playlist:p1","name":"List"},null]}}`), nil
	}
}

func TestSearchSpotify(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"--open", "--enqueue"} {
		h := newHousehold(t)
		spotifyWeb(h)
		args := []string{"search", "spotify", "song", "--client-id", "fake", "--client-secret", "fake", "--format", "json"}
		got := h.must(t, append(args, "--type", "playlist")...)
		if strings.Contains(got, "null") || strings.Count(got, `"type"`) != 1 || !strings.Contains(got, "spotify:playlist:p1") {
			t.Fatal(got)
		}
		args = append(args, action, "--ip", h.den.ip)
		h.fails(t, "--index 2 out of range (got 1 results)", append(args, "--index", "2")...)
		out := h.must(t, append(args, "--index", "0")...)
		if len(h.office.queue) != 1 || !strings.Contains(h.office.queue[0].URI, "spotify%3atrack%3at1") || (h.office.state == "PLAYING") != (action == "--open") || !strings.Contains(out, `"selected":`) {
			t.Fatalf("%s %+v", out, h.requests)
		}
	}
}

func TestSearchSpotifyNoCredentials(t *testing.T) {
	t.Setenv("SPOTIFY_CLIENT_ID", "")
	t.Setenv("SPOTIFY_CLIENT_SECRET", "")
	newHousehold(t).fails(t, "missing SPOTIFY_CLIENT_ID / SPOTIFY_CLIENT_SECRET", "search", "spotify", "song")
}

func TestSearchSelectionRequiresTarget(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	for _, line := range []string{"smapi search query", "smapi browse", "search spotify query"} {
		args := append(strings.Fields(line), "--open")
		h.fails(t, "--open/--enqueue require --ip or --name", args...)
		h.fails(t, "use only one of --open or --enqueue", append(args, "--enqueue")...)
	}
	h.expect(t)
}
