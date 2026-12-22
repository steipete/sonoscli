package sonos

import "testing"

func TestParseSpotifyRef(t *testing.T) {
	t.Parallel()
	const track = "6NmXV4o6bmp704aPGyTVVG"
	const album = "4o9BvaaFDTBLFxzK70GT1E"
	const playlist = "37i9dQZF1DXcBWIGoYBM5M"
	for _, tc := range []struct {
		input string
		kind  SpotifyKind
		id    string
	}{
		{"spotify:track:" + track, SpotifyTrack, track},
		{"https://open.spotify.com/track/" + track + "?si=abc", SpotifyTrack, track},
		{"https://open.spotify.com/album/" + album + "?si=lIUg4fVYRveYAovvDeac5g", SpotifyAlbum, album},
		{"spotify:user:spotify:playlist:" + playlist, SpotifyPlaylist, playlist},
	} {
		ref, ok := ParseSpotifyRef(tc.input)
		if !ok || ref.Kind != tc.kind || ref.ID != tc.id || ref.Canonical != "spotify:"+string(tc.kind)+":"+tc.id || ref.EncodedID != "spotify%3a"+string(tc.kind)+"%3a"+tc.id {
			t.Errorf("ParseSpotifyRef(%q) = %+v, %v", tc.input, ref, ok)
		}
	}
}
