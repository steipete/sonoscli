package streamproxy

import (
	"slices"
	"testing"
)

func TestStreamHeaders(t *testing.T) {
	t.Parallel()

	srv := NewServer(ServerConfig{Bitrate: "256k"})
	common := []streamHeader{{"Content-Type", "audio/mpeg"}, {"Cache-Control", "no-store"}, {"Connection", "close"}}
	// Neither kind may declare a Content-Length: the transcoded size is unknown.
	for name, tc := range map[string]struct {
		src  Source
		icy  bool
		want []streamHeader
	}{
		"finite track":       {Source{Title: "Track", Provider: "YouTube", DurationSeconds: 60}, true, []streamHeader{{"Accept-Ranges", "none"}}},
		"live":               {Source{Title: "Live", Provider: "Internet"}, false, []streamHeader{{"icy-name", "Sonos CLI"}, {"icy-description", "Live"}, {"icy-genre", "Internet"}, {"icy-br", "256"}}},
		"live with metadata": {Source{Title: "Live", Provider: "Internet"}, true, []streamHeader{{"icy-name", "Sonos CLI"}, {"icy-description", "Live"}, {"icy-genre", "Internet"}, {"icy-br", "256"}, {"icy-metaint", "8192"}}},
	} {
		if got, want := srv.streamHeaders(tc.src, tc.icy), slices.Concat(common, tc.want); !slices.Equal(got, want) {
			t.Errorf("%s: headers %q, want %q", name, got, want)
		}
	}
}
