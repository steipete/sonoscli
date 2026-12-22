package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/steipete/sonoscli/internal/sonos"
)

func TestNameCompletion(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newHousehold(t)
		calls := 0
		h.discover = func(_ context.Context, opts sonos.DiscoverOptions) ([]sonos.Device, error) {
			calls++
			if opts.Timeout != 250*time.Millisecond {
				t.Error(opts.Timeout)
			}
			if calls > 1 {
				return nil, errors.New("offline")
			}
			return []sonos.Device{{Name: "Office Sonos"}, {Name: "Living Room"}, {Name: "Kitchen"}, {Name: "Kitchen"}, {Name: " Office "}, {}}, nil
		}
		complete := func(prefix string, want ...string) {
			t.Helper()
			got := h.must(t, "__complete", "--timeout", "250ms", "--name", prefix)
			if got != strings.Join(append(want, ":4", ""), "\n") {
				t.Fatalf("complete %q = %q", prefix, got)
			}
		}
		complete("", "Kitchen", "Living Room", "Office", "Office Sonos")
		complete("li", "Living Room")
		complete("Ki", "Kitchen")
		if calls != 1 {
			t.Fatal(calls)
		}
		info, err := os.Stat(filepath.Join(h.cacheDir, "name-completions.json"))
		if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
			t.Fatalf("cache %v %v", info, err)
		}
		<-time.After(time.Minute)
		complete("of", "Office", "Office Sonos")
		if calls != 2 {
			t.Fatal("did not try to refresh stale cache")
		}
		h.completionDir = ""
		complete("")
		h.discover = func(_ context.Context, opts sonos.DiscoverOptions) ([]sonos.Device, error) {
			return []sonos.Device{{Name: "Kitchen"}}, nil
		}
		complete("k", "Kitchen")
	})
}
