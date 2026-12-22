package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/steipete/sonoscli/internal/appconfig"
	"github.com/steipete/sonoscli/internal/sonos"
)

func TestRootDefaults(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	if h.must(t, "--version") != "sonos "+Version+"\n" {
		t.Fatal("wrong version")
	}
	if h.flags.Timeout != sonos.DefaultTimeout {
		t.Fatal(h.flags.Timeout)
	}
	if err := appconfig.NewStore(h.configDir).Save(appconfig.Config{DefaultRoom: "Den", DefaultTimeout: "10s", Format: "json"}); err != nil {
		t.Fatal(err)
	}
	out := h.must(t, "play")
	if h.flags.Timeout != 10*time.Second || h.flags.Name != "Den" || !strings.Contains(out, h.office.ip) {
		t.Fatalf("defaults %+v, output %s", h.flags, out)
	}
	if got := h.must(t, "--name", "Kitchen", "--format", "tsv", "volume", "get"); got != "volume\t13\n" {
		t.Fatal(got)
	}
}

func TestExecute(t *testing.T) {
	home := t.TempDir()
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "AppData"} {
		t.Setenv(key, home)
	}
	oldArgs, oldOut, oldErr := os.Args, os.Stdout, os.Stderr
	t.Cleanup(func() { os.Args, os.Stdout, os.Stderr = oldArgs, oldOut, oldErr })
	capture, err := os.CreateTemp(home, "capture")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = capture.Close() }()
	os.Stdout, os.Stderr = capture, capture
	os.Args = []string{"sonos", "--version"}
	if code := Execute(); code != 0 {
		t.Fatal(code)
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "sonoscli", "config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := Execute(); code != 1 {
		t.Fatal(code)
	}
	got, err := os.ReadFile(capture.Name())
	if err != nil || !strings.HasPrefix(string(got), "sonos "+Version+"\nError: parse ") || !strings.Contains(string(got), path) {
		t.Fatalf("%q %v", got, err)
	}
}

func TestTargetCommandsFailBeforeNetworkWithoutTarget(t *testing.T) {
	t.Parallel()
	for _, line := range []string{
		"mute get", "volume get", "volume set 10", "group volume set 10", "group mute on",
		"play", "pause", "stop", "next", "prev", "linein", "tv", "play-uri http://example.com",
		"play-url http://example.com", "play youtube video", "play spotify foo",
		"queue list", "queue play 1", "queue remove 1", "queue clear", "watch", "status",
		"favorites list", "favorites open --index 1", "group join --to Kitchen",
		"group unjoin", "group solo", "group dissolve", "open ref", "enqueue ref",
	} {
		t.Run(line, func(t *testing.T) {
			t.Parallel()
			h := newHousehold(t)
			h.discoverTopology = func(context.Context, sonos.TopologyOptions) (sonos.Topology, error) {
				t.Fatal("unexpected discovery")
				return sonos.Topology{}, nil
			}
			h.fails(t, "provide --ip or --name", strings.Fields(line)...)
			h.expect(t)
		})
	}
}

func TestCommandErrors(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ args, want string }{
		{"group volume set 200", "Error: volume must be an integer from 0 to 100: \"200\"\n"},
		{"play --format nope", "Error: invalid --format (expected plain|json|tsv): nope\n"},
		{"play --bogus", "Error: unknown flag: --bogus\n"},
	} {
		h := newHousehold(t)
		root, err := h.root()
		if err != nil {
			t.Fatal(err)
		}
		root.SetArgs(strings.Fields(tc.args))
		root.SetErr(&h.stderr)
		if code := execute(t.Context(), root); code != 1 || h.stderr.String() != tc.want {
			t.Errorf("%s: %d %q", tc.args, code, h.stderr.String())
		}
	}
}

func TestExplicitScopeIsRequired(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	h.must(t, "config", "set", "defaultRoom", "Office")
	h.must(t, "scene", "save", "Evening")
	for _, command := range []string{
		"status --ip", "volume set 20 --ip", "status --ip 192.0.2.1 --name", "play --ip 192.0.2.1 --name",
		"scene apply Evening --only", "linein --from", "group join --to", "group party --to",
		"smapi search test --category", "smapi categories --service", "smapi browse --id", "smapi browse --service",
		"play spotify test --service", "play spotify test --category", "search spotify test --type",
		"play-url test --yt-dlp", "play-url test --ffmpeg", "play-url test --media-format", "play-url test --resolver",
		"play youtube test --yt-dlp", "play youtube test --ffmpeg", "play youtube test --media-format",
		"search spotify test --client-id", "auth smapi begin --service", "auth smapi complete --code test --link-device-id", "stream-daemon serve --config",
	} {
		args := strings.Fields(command)
		flag := args[len(args)-1]
		for _, value := range [][]string{{""}, {" \t"}, nil, {"--debug"}} {
			h.requests = nil
			_, err := h.run(t, append(args, value...)...)
			if err == nil || !strings.Contains(err.Error(), flag) || len(h.requests) > 0 {
				t.Errorf("%s %q: want %s error before speaker access, got %v, calls %v", command, value, flag, err, h.requests)
			}
		}
	}
}

func TestBlankDefaultRoomKeepsSelection(t *testing.T) {
	t.Parallel()
	h := newHousehold(t)
	h.must(t, "config", "set", "defaultRoom", "Kitchen")
	for _, key := range []string{"defaultRoom", "default_room"} {
		for _, v := range []string{"", " \t"} {
			h.fails(t, key, "config", "set", key, v)
		}
	}
	if got := h.must(t, "config", "get", "defaultRoom"); !strings.Contains(got, "Kitchen") {
		t.Fatal(got)
	}
}
