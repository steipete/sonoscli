package ytdlp

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveRejectsInvalidOutput(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ output, want string }{
		{"{", "parse yt-dlp json:"},
		{`{"url":" "}`, "yt-dlp did not return a playable stream url"},
	} {
		path := writeFakeExecutable(t, "#!/bin/sh\nprintf '%s' '"+tc.output+"'\n")
		if _, err := (Runner{Path: path}).Resolve(t.Context(), "https://example.com/video"); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Resolve with %q = %v, want %q", tc.output, err, tc.want)
		}
	}
}

func TestLooksLikeYouTube(t *testing.T) {
	t.Parallel()

	for _, rawURL := range []string{
		"https://www.youtube.com/watch?v=abc",
		"https://music.youtube.com/watch?v=abc",
		"https://youtu.be/abc",
	} {
		if !LooksLikeYouTube(rawURL) {
			t.Errorf("expected %s to look like YouTube", rawURL)
		}
	}
}

func writeFakeExecutable(t *testing.T, script string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "yt-dlp")
	cmd := exec.Command("/bin/sh", "-c", `umask 077; cat > "$1"; chmod 700 "$1"`, "write-test-executable", path)
	cmd.Stdin = strings.NewReader(script)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("write fake yt-dlp: %v: %s", err, output)
	}
	return path
}
