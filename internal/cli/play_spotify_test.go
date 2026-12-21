package cli

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/steipete/sonoscli/internal/sonos"
)

type fakeSpotifyEnqueuer struct {
	input string
	opts  sonos.EnqueueOptions
	err   error
}

func (f *fakeSpotifyEnqueuer) EnqueueSpotify(ctx context.Context, input string, opts sonos.EnqueueOptions) (int, error) {
	f.input = input
	f.opts = opts
	return 7, f.err
}

type fakeSMAPISearcher struct {
	result sonos.SMAPISearchResult
	err    error
}

func (f fakeSMAPISearcher) Search(ctx context.Context, category, term string, index, count int) (sonos.SMAPISearchResult, error) {
	return f.result, f.err
}

func TestPlaySpotifyCmdSuccessJSON(t *testing.T) {
	stubCLITopology(t, testRoomTopology())
	flags := &rootFlags{Name: "Den", Timeout: 2 * time.Second, Format: formatJSON}
	cmd := newPlaySpotifyCmd(flags)

	enq := &fakeSpotifyEnqueuer{}
	origEnq := newSpotifyEnqueuer
	origSearch := newSMAPISearcher
	t.Cleanup(func() {
		newSpotifyEnqueuer = origEnq
		newSMAPISearcher = origSearch
	})
	newSpotifyEnqueuer = func(ip string, _ time.Duration) sonosEnqueuer {
		if ip != testCoordinatorIP {
			t.Errorf("enqueue client IP = %s", ip)
		}
		return enq
	}
	newSMAPISearcher = func(ctx context.Context, speaker *sonos.Client, serviceName string) (smapiSearcher, sonos.MusicServiceDescriptor, error) {
		if speaker.IP != testDenIP {
			t.Errorf("search speaker IP = %s", speaker.IP)
		}
		return fakeSMAPISearcher{result: sonos.SMAPISearchResult{
			MediaMetadata: []sonos.SMAPIItem{{ID: "spotify:track:abc", Title: "Track"}},
		}}, sonos.MusicServiceDescriptor{ID: "2311", Name: serviceName, Auth: sonos.MusicServiceAuthDeviceLink}, nil
	}

	out, err := execute(t, cmd, "--enqueue", "--title", "Override", "query")
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		CoordinatorIP string
		EnqueuedPos   int
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil || result.CoordinatorIP != testCoordinatorIP || result.EnqueuedPos != 7 {
		t.Fatalf("play spotify output = %s, %v", out, err)
	}
	if enq.input != "spotify:track:abc" {
		t.Fatalf("input = %q", enq.input)
	}
	if enq.opts.Title != "Override" || enq.opts.PlayNow {
		t.Fatalf("opts = %+v", enq.opts)
	}
}

func TestPlaySpotifyCmdResultErrors(t *testing.T) {
	tests := []struct {
		name   string
		result sonos.SMAPISearchResult
		args   []string
		want   string
	}{
		{name: "no results", result: sonos.SMAPISearchResult{}, args: []string{"query"}, want: "no results"},
		{name: "out of range", result: sonos.SMAPISearchResult{MediaMetadata: []sonos.SMAPIItem{{ID: "spotify:track:abc", Title: "Track"}}}, args: []string{"--index", "2", "query"}, want: "out of range"},
		{name: "not spotify", result: sonos.SMAPISearchResult{MediaMetadata: []sonos.SMAPIItem{{ID: "track:abc", Title: "Track"}}}, args: []string{"query"}, want: "not a playable Spotify ref"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubCLITopology(t, testRoomTopology())
			flags := &rootFlags{Name: "Den", Timeout: 2 * time.Second}
			cmd := newPlaySpotifyCmd(flags)

			origEnq := newSpotifyEnqueuer
			origSearch := newSMAPISearcher
			t.Cleanup(func() {
				newSpotifyEnqueuer = origEnq
				newSMAPISearcher = origSearch
			})
			newSpotifyEnqueuer = func(string, time.Duration) sonosEnqueuer {
				return &fakeSpotifyEnqueuer{}
			}
			newSMAPISearcher = func(ctx context.Context, speaker *sonos.Client, serviceName string) (smapiSearcher, sonos.MusicServiceDescriptor, error) {
				return fakeSMAPISearcher{result: tt.result}, sonos.MusicServiceDescriptor{ID: "2311", Name: "Spotify"}, nil
			}

			cmd.SetOut(newDiscardWriter())
			cmd.SetErr(newDiscardWriter())
			cmd.SetArgs(tt.args)
			cmd.SilenceErrors = true
			cmd.SilenceUsage = true
			err := cmd.ExecuteContext(context.Background())
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("expected %q error, got %v", tt.want, err)
			}
		})
	}
}

func TestPlaySpotifyCmdDependencyErrors(t *testing.T) {
	stubCLITopology(t, testRoomTopology())
	flags := &rootFlags{Name: "Den", Timeout: 2 * time.Second}
	cmd := newPlaySpotifyCmd(flags)

	discoverTopology = func(context.Context, sonos.TopologyOptions) (sonos.Topology, error) {
		return sonos.Topology{}, errors.New("topology unavailable")
	}

	cmd.SetOut(newDiscardWriter())
	cmd.SetErr(newDiscardWriter())
	cmd.SetArgs([]string{"query"})
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	err := cmd.ExecuteContext(context.Background())
	if err == nil || !strings.Contains(err.Error(), "topology unavailable") {
		t.Fatalf("expected dependency error, got %v", err)
	}
}
