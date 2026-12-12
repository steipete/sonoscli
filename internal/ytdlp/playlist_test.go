package ytdlp

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestEnumerateYTDLPPlaylistParsesIDsTitlesAndDurations(t *testing.T) {
	t.Parallel()

	path := writeFakePlaylist(t, `https://music.youtube.com/watch?v=aaa	https://music.youtube.com/watch?v=aaa	Youtube	aaa	191	First Track
https://music.youtube.com/watch?v=bbb	https://music.youtube.com/watch?v=bbb	Youtube	bbb	245.5	Second Track
NA	NA	Youtube	ccc	NA	Third Track
`)

	tracks, err := (Runner{Path: path}).Playlist(context.Background(), "https://music.youtube.com/playlist?list=foo", 0)
	if err != nil {
		t.Fatalf("enumerate: %v", err)
	}
	if len(tracks) != 3 {
		t.Fatalf("len(tracks) = %d, want 3", len(tracks))
	}
	if tracks[0].Title != "First Track" {
		t.Fatalf("tracks[0] = %+v", tracks[0])
	}
	if tracks[0].Duration != 191*time.Second {
		t.Fatalf("tracks[0].Duration = %s, want 3m11s", tracks[0].Duration)
	}
	if tracks[1].Duration != time.Duration(245.5*float64(time.Second)) {
		t.Fatalf("tracks[1].Duration = %s, want 4m05.5s", tracks[1].Duration)
	}
	if tracks[2].Duration != 0 {
		t.Fatalf("tracks[2].Duration = %s, want zero (NA)", tracks[2].Duration)
	}
	if tracks[2].Provider != "Youtube" {
		t.Fatalf("tracks[2].Provider = %q", tracks[2].Provider)
	}
	if tracks[2].URL != "https://www.youtube.com/watch?v=ccc" {
		t.Fatalf("tracks[2].URL = %q", tracks[2].URL)
	}
}

func TestEnumerateYTDLPPlaylistFallsBackToIDWhenTitleMissing(t *testing.T) {
	t.Parallel()

	// Two lines: one with only an id+missing duration, one fully populated.
	path := writeFakePlaylist(t, "NA\tNA\tYoutube\tloneid\tNA\t\nNA\tNA\tYoutube\tidtwo\t120\tWith Title\n")

	tracks, err := (Runner{Path: path}).Playlist(context.Background(), "https://example.com/playlist", 0)
	if err != nil {
		t.Fatalf("enumerate: %v", err)
	}
	if len(tracks) != 2 {
		t.Fatalf("len(tracks) = %d, want 2", len(tracks))
	}
	if tracks[0].Title != "loneid" {
		t.Fatalf("expected fallback title = id, got %q", tracks[0].Title)
	}
	if tracks[1].Title != "With Title" || tracks[1].Duration != 2*time.Minute {
		t.Fatalf("tracks[1] = %+v", tracks[1])
	}
}

func TestEnumerateYTDLPPlaylistUsesGenericWebpageURLs(t *testing.T) {
	t.Parallel()

	path := writeFakePlaylist(t, "https://example.com/watch/1\tNA\tExample	ex1\t42\tExternal Track\n")

	tracks, err := (Runner{Path: path}).Playlist(context.Background(), "https://example.com/playlist", 0)
	if err != nil {
		t.Fatalf("enumerate: %v", err)
	}
	if len(tracks) != 1 {
		t.Fatalf("len(tracks) = %d, want 1", len(tracks))
	}
	if tracks[0].URL != "https://example.com/watch/1" {
		t.Fatalf("URL = %q", tracks[0].URL)
	}
	if tracks[0].Provider != "Example" {
		t.Fatalf("Provider = %q", tracks[0].Provider)
	}
}

func TestEnumerateYTDLPPlaylistErrorsWithoutUsableNonYouTubeURL(t *testing.T) {
	t.Parallel()

	path := writeFakePlaylist(t, "NA\tlocal-id\tGeneric\tabc\t12\tNo URL\n")

	_, err := (Runner{Path: path}).Playlist(context.Background(), "https://example.com/playlist", 0)
	if err == nil || !strings.Contains(err.Error(), "usable URL") {
		t.Fatalf("expected usable URL error, got %v", err)
	}
}

func TestEnumerateYTDLPPlaylistReturnsErrorWhenYTDLPFails(t *testing.T) {
	t.Parallel()

	script := "#!/bin/sh\necho 'ERROR: invalid url' 1>&2\nexit 1\n"
	path := writeFakeExecutable(t, script)

	_, err := (Runner{Path: path}).Playlist(context.Background(), "https://example.com/x", 0)
	if err == nil || !strings.Contains(err.Error(), "yt-dlp failed: ERROR: invalid url") {
		t.Fatalf("expected yt-dlp failure with stderr, got %v", err)
	}
}

func writeFakePlaylist(t *testing.T, output string) string {
	t.Helper()

	return writeFakeExecutable(t, "#!/bin/sh\ncat <<'EOF'\n"+output+"EOF\n")
}

func TestPlaylistPassesURLAfterOptions(t *testing.T) {
	t.Parallel()

	path := writeFakeExecutable(t, `#!/bin/sh
[ "$#" -eq 8 ] && [ "$5" = "--playlist-end" ] && [ "$6" = "10" ] &&
  [ "$7" = "--" ] && [ "$8" = "--version" ] || exit 1
printf 'NA\tNA\tYoutube\tid\tNA\tTitle\n'
`)
	tracks, err := (Runner{Path: path}).Playlist(t.Context(), "--version", 10)
	if err != nil || len(tracks) != 1 {
		t.Fatalf("Playlist = %+v, %v", tracks, err)
	}
}
