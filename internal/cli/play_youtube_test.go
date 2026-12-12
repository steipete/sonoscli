package cli

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestPlayYouTubeCmd(t *testing.T) {
	flags := &rootFlags{Name: "Kitchen", Timeout: 2 * time.Second}
	cmd := newPlayYouTubeCmd(flags)

	fakeSource := &fakeSourceClient{}
	origClient := newSourceClient
	t.Cleanup(func() { newSourceClient = origClient })
	newSourceClient = func(ctx context.Context, flags *rootFlags) (sourceClient, error) {
		return fakeSource, nil
	}
	ytDLP := writeTestExecutable(t, "yt-dlp", `#!/bin/sh
[ "$#" -eq 7 ] && [ "$3" = "-f" ] && [ "$4" = "bestaudio" ] &&
  [ "$6" = "--" ] && [ "$7" = "--version" ] || exit 1
`+fakeYouTubeOutput)

	cmd.SetOut(newDiscardWriter())
	cmd.SetErr(newDiscardWriter())
	cmd.SetArgs([]string{
		"--yt-dlp", ytDLP,
		"--media-format", "bestaudio",
		"--", "--version",
	})
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if fakeSource.uri != "https://rr.example/audio.m4a" {
		t.Fatalf("unexpected uri: %q", fakeSource.uri)
	}
	if !strings.Contains(fakeSource.meta, "Set Title") {
		t.Fatalf("expected title metadata, got: %q", fakeSource.meta)
	}
	if fakeSource.setCalls != 1 || fakeSource.playCalls != 1 {
		t.Fatalf("expected set+play once, got set=%d play=%d", fakeSource.setCalls, fakeSource.playCalls)
	}
}

func TestPlayYouTubeCmdRadio(t *testing.T) {
	flags := &rootFlags{Name: "Kitchen", Timeout: 2 * time.Second}
	cmd := newPlayYouTubeCmd(flags)

	fakeSource := &fakeSourceClient{}
	origClient := newSourceClient
	t.Cleanup(func() { newSourceClient = origClient })
	newSourceClient = func(ctx context.Context, flags *rootFlags) (sourceClient, error) {
		return fakeSource, nil
	}
	ytDLP := writeTestExecutable(t, "yt-dlp", "#!/bin/sh\n"+fakeYouTubeOutput)

	cmd.SetOut(newDiscardWriter())
	cmd.SetErr(newDiscardWriter())
	cmd.SetArgs([]string{"--yt-dlp", ytDLP, "--radio", "https://www.youtube.com/watch?v=abc"})
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if fakeSource.uri != "x-rincon-mp3radio://rr.example/audio.m4a" {
		t.Fatalf("unexpected radio uri: %q", fakeSource.uri)
	}
	if !strings.Contains(fakeSource.meta, "Set Title") {
		t.Fatalf("expected title metadata, got: %q", fakeSource.meta)
	}
}

func TestPlayYouTubeCmdResolverError(t *testing.T) {
	flags := &rootFlags{Name: "Kitchen", Timeout: 2 * time.Second}
	cmd := newPlayYouTubeCmd(flags)

	ytDLP := writeTestExecutable(t, "yt-dlp", "#!/bin/sh\necho boom >&2\nexit 1\n")

	cmd.SetOut(newDiscardWriter())
	cmd.SetErr(newDiscardWriter())
	cmd.SetArgs([]string{"--yt-dlp", ytDLP, "https://www.youtube.com/watch?v=abc"})
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	if err := cmd.ExecuteContext(context.Background()); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("expected resolver error, got: %v", err)
	}
}

const fakeYouTubeOutput = `cat <<'JSON'
{"title":"Set Title","url":"https://rr.example/audio.m4a","format_id":"140","ext":"m4a","acodec":"mp4a.40.2"}
JSON
`
