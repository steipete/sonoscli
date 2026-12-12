package cli

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
)

type fakeSourceClient struct {
	setCalls  int
	uri       string
	meta      string
	playCalls int
}

func (f *fakeSourceClient) SetAVTransportURI(ctx context.Context, uri, meta string) error {
	f.setCalls++
	f.uri = uri
	f.meta = meta
	return nil
}

func (f *fakeSourceClient) Play(ctx context.Context) error {
	f.playCalls++
	return nil
}

func TestPlayURICmdRadio(t *testing.T) {
	flags := &rootFlags{Name: "Kitchen", Timeout: 2 * time.Second}
	cmd := newPlayURICmd(flags)

	fake := &fakeSourceClient{}
	origClient := newSourceClient
	t.Cleanup(func() { newSourceClient = origClient })
	newSourceClient = func(ctx context.Context, flags *rootFlags) (sourceClient, error) {
		return fake, nil
	}

	cmd.SetOut(newDiscardWriter())
	cmd.SetErr(newDiscardWriter())
	cmd.SetArgs([]string{"--radio", "--title", "My Station", "http://example.com/stream"})
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if fake.setCalls != 1 || fake.playCalls != 1 {
		t.Fatalf("expected set+play once, got set=%d play=%d", fake.setCalls, fake.playCalls)
	}
	if fake.uri != "x-rincon-mp3radio://example.com/stream" {
		t.Fatalf("unexpected uri: %q", fake.uri)
	}
	if !strings.Contains(fake.meta, "My Station") {
		t.Fatalf("expected meta to include title, got: %q", fake.meta)
	}
}

func TestSourcesResolveOneTopologyFromExplicitIP(t *testing.T) {
	for _, tt := range []struct {
		name   string
		newCmd func(*rootFlags) *cobra.Command
		args   []string
		uri    string
	}{
		{"linein with source", newLineInCmd, []string{"--from", "Kit"}, "x-rincon-stream:RINCON_KITCHEN1400"},
		{"linein without source", newLineInCmd, []string{}, "x-rincon-stream:RINCON_DEN1400"},
		{"tv", newTVCmd, []string{}, "x-sonos-htastream:RINCON_DEN1400:spdif"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stubDirectTopology(t, testDenIP)
			var calls []string
			stubSonosHTTP(t, func(r *http.Request) (*http.Response, error) {
				host, action := r.URL.Hostname(), r.Header.Get("SOAPACTION")
				switch {
				case strings.Contains(action, "#GetZoneGroupState"):
					calls = append(calls, "topology "+host)
					return testTopologyResponse(), nil
				case strings.Contains(action, "#SetAVTransportURI"):
					calls = append(calls, "set "+host)
					b, err := io.ReadAll(r.Body)
					if err != nil || !strings.Contains(string(b), "<CurrentURI>"+tt.uri+"</CurrentURI>") {
						t.Errorf("SetAVTransportURI body = %s, %v", b, err)
					}
					return httpResponse(200, soapActionResponse("urn:schemas-upnp-org:service:AVTransport:1", "SetAVTransportURI", "")), nil
				case strings.Contains(action, "#Play"):
					calls = append(calls, "play "+host)
					return httpResponse(200, soapActionResponse("urn:schemas-upnp-org:service:AVTransport:1", "Play", "")), nil
				default:
					t.Errorf("unexpected action: %s", action)
					return httpResponse(500, ""), nil
				}
			})
			cmd := tt.newCmd(&rootFlags{IP: testDenIP, Name: "Kitchen", Timeout: time.Second})
			cmd.SetArgs(tt.args)
			cmd.SetOut(newDiscardWriter())
			cmd.SetErr(newDiscardWriter())
			if err := cmd.ExecuteContext(t.Context()); err != nil {
				t.Fatal(err)
			}
			want := []string{"topology " + testDenIP, "set " + testCoordinatorIP, "play " + testCoordinatorIP}
			if !slices.Equal(calls, want) {
				t.Fatalf("requests = %v, want %v", calls, want)
			}
		})
	}
}
