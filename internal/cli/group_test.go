package cli

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/steipete/sonoscli/internal/sonos"
)

type fakeGroupingClient struct {
	joinedUUID string
	joinCalls  int
	leaveCalls int
	joinErr    error
	leaveErr   error
}

func (f *fakeGroupingClient) JoinGroup(ctx context.Context, coordinatorUUID string) error {
	f.joinCalls++
	f.joinedUUID = coordinatorUUID
	return f.joinErr
}

func (f *fakeGroupingClient) LeaveGroup(ctx context.Context) error {
	f.leaveCalls++
	return f.leaveErr
}

func TestGroupJoinByName(t *testing.T) {
	flags := &rootFlags{Name: "Bedroom", Timeout: 2 * time.Second}
	cmd := newGroupJoinCmd(flags)

	top := sonos.Topology{
		Groups: []sonos.Group{
			{
				ID: "G1",
				Coordinator: sonos.Member{
					Name:          "Living Room",
					IP:            "192.168.1.10",
					UUID:          "RINCON_LR1400",
					IsCoordinator: true,
				},
				Members: []sonos.Member{
					{Name: "Living Room", IP: "192.168.1.10", UUID: "RINCON_LR1400", IsCoordinator: true, IsVisible: true},
					{Name: "Kitchen", IP: "192.168.1.11", UUID: "RINCON_K1400", IsVisible: true},
				},
			},
			{
				ID: "G2",
				Coordinator: sonos.Member{
					Name:          "Bedroom",
					IP:            "192.168.1.20",
					UUID:          "RINCON_BED1400",
					IsCoordinator: true,
				},
				Members: []sonos.Member{
					{Name: "Bedroom", IP: "192.168.1.20", UUID: "RINCON_BED1400", IsCoordinator: true, IsVisible: true},
				},
			},
		},
	}

	origGC := newGroupingClient
	t.Cleanup(func() {
		newGroupingClient = origGC
	})

	stubCLITopology(t, top)
	fakeClient := &fakeGroupingClient{}
	newGroupingClient = func(ip string, timeout time.Duration) groupingClient {
		if ip != "192.168.1.20" {
			t.Fatalf("unexpected joiner ip: %s", ip)
		}
		return fakeClient
	}

	cmd.SetArgs([]string{"--to", "Kitchen"})
	cmd.SetOut(newDiscardWriter())
	cmd.SetErr(newDiscardWriter())
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if fakeClient.joinCalls != 1 {
		t.Fatalf("expected 1 join call, got %d", fakeClient.joinCalls)
	}
	if fakeClient.joinedUUID != "RINCON_LR1400" {
		t.Fatalf("unexpected coordinator uuid: %q", fakeClient.joinedUUID)
	}
}

type recordingGroupingClient struct {
	ip          string
	joinedUUIDs *[]string
	leaveIPs    *[]string
}

func (r *recordingGroupingClient) JoinGroup(ctx context.Context, coordinatorUUID string) error {
	*r.joinedUUIDs = append(*r.joinedUUIDs, r.ip+"->"+coordinatorUUID)
	return nil
}

func (r *recordingGroupingClient) LeaveGroup(ctx context.Context) error {
	*r.leaveIPs = append(*r.leaveIPs, r.ip)
	return nil
}

func TestGroupPartyJoinsAllNonDestinationMembers(t *testing.T) {
	flags := &rootFlags{Timeout: 2 * time.Second}
	cmd := newGroupPartyCmd(flags)

	top := sonos.Topology{
		Groups: []sonos.Group{
			{
				ID: "G1",
				Coordinator: sonos.Member{
					Name:          "Bar",
					IP:            "192.168.1.10",
					UUID:          "RINCON_BAR1400",
					IsCoordinator: true,
					IsVisible:     true,
				},
				Members: []sonos.Member{
					{Name: "Bar", IP: "192.168.1.10", UUID: "RINCON_BAR1400", IsCoordinator: true, IsVisible: true},
					{Name: "Kitchen", IP: "192.168.1.11", UUID: "RINCON_K1400", IsVisible: true},
				},
			},
			{
				ID: "G2",
				Coordinator: sonos.Member{
					Name:          "Office",
					IP:            "192.168.1.20",
					UUID:          "RINCON_OFF1400",
					IsCoordinator: true,
					IsVisible:     true,
				},
				Members: []sonos.Member{
					{Name: "Office", IP: "192.168.1.20", UUID: "RINCON_OFF1400", IsCoordinator: true, IsVisible: true},
					{Name: "Invisible", IP: "192.168.1.21", UUID: "RINCON_INV1400", IsVisible: false},
				},
			},
		},
	}

	origGC := newGroupingClient
	t.Cleanup(func() {
		newGroupingClient = origGC
	})

	stubCLITopology(t, top)
	discoverTopology = func(_ context.Context, opts sonos.TopologyOptions) (sonos.Topology, error) {
		if opts.Match != nil {
			t.Error("group party must collect replies for the full household")
		}
		return top, nil
	}

	var joined []string
	var left []string
	newGroupingClient = func(ip string, timeout time.Duration) groupingClient {
		return &recordingGroupingClient{ip: ip, joinedUUIDs: &joined, leaveIPs: &left}
	}

	cmd.SetArgs([]string{"--to", "Bar"})
	cmd.SetOut(newDiscardWriter())
	cmd.SetErr(newDiscardWriter())
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(joined) != 1 {
		t.Fatalf("expected 1 join call, got %d: %#v", len(joined), joined)
	}
	if joined[0] != "192.168.1.20->RINCON_BAR1400" {
		t.Fatalf("unexpected join operation: %s", joined[0])
	}
}

func TestGroupDissolveLeavesAllMembersCoordinatorLast(t *testing.T) {
	flags := &rootFlags{Name: "Office", Timeout: 2 * time.Second}
	cmd := newGroupDissolveCmd(flags)

	top := sonos.Topology{
		Groups: []sonos.Group{
			{
				ID: "G1",
				Coordinator: sonos.Member{
					Name:          "Bar",
					IP:            "192.168.1.10",
					UUID:          "RINCON_BAR1400",
					IsCoordinator: true,
					IsVisible:     true,
				},
				Members: []sonos.Member{
					{Name: "Bar", IP: "192.168.1.10", UUID: "RINCON_BAR1400", IsCoordinator: true, IsVisible: true},
					{Name: "Office", IP: "192.168.1.20", UUID: "RINCON_OFF1400", IsVisible: true},
				},
			},
		},
	}

	origGC := newGroupingClient
	t.Cleanup(func() {
		newGroupingClient = origGC
	})

	stubCLITopology(t, top)

	var joined []string
	var left []string
	newGroupingClient = func(ip string, timeout time.Duration) groupingClient {
		return &recordingGroupingClient{ip: ip, joinedUUIDs: &joined, leaveIPs: &left}
	}

	cmd.SetArgs([]string{})
	cmd.SetOut(newDiscardWriter())
	cmd.SetErr(newDiscardWriter())
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(left) != 2 {
		t.Fatalf("expected 2 leave calls, got %d: %#v", len(left), left)
	}
	if left[0] != "192.168.1.20" || left[1] != "192.168.1.10" {
		t.Fatalf("expected coordinator last; got: %#v", left)
	}
}

func TestGroupJoinRequiresTo(t *testing.T) {
	flags := &rootFlags{Name: "Bedroom", Timeout: 2 * time.Second}
	cmd := newGroupJoinCmd(flags)
	cmd.SetArgs([]string{})
	cmd.SetOut(newDiscardWriter())
	cmd.SetErr(newDiscardWriter())
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	if err := cmd.ExecuteContext(context.Background()); err == nil {
		t.Fatalf("expected error")
	}
}

type captureWriter struct {
	b []byte
}

func (w *captureWriter) Write(p []byte) (int, error) {
	w.b = append(w.b, p...)
	return len(p), nil
}

func (w *captureWriter) String() string {
	return string(w.b)
}

type discardWriter struct{}

func newDiscardWriter() *discardWriter { return &discardWriter{} }

func (w *discardWriter) Write(p []byte) (int, error) { return len(p), nil }

func TestGroupStatusHidesInvisibleByDefault(t *testing.T) {
	flags := &rootFlags{Timeout: 2 * time.Second, Format: formatPlain}
	cmd := newGroupStatusCmd(flags)

	top := sonos.Topology{
		Groups: []sonos.Group{
			{
				ID: "G1",
				Coordinator: sonos.Member{
					Name:          "Office",
					IP:            "192.168.1.10",
					UUID:          "RINCON_OFF1400",
					IsCoordinator: true,
					IsVisible:     true,
				},
				Members: []sonos.Member{
					{Name: "Office", IP: "192.168.1.10", UUID: "RINCON_OFF1400", IsCoordinator: true, IsVisible: true},
					{Name: "Invisible", IP: "192.168.1.11", UUID: "RINCON_INV1400", IsVisible: false},
				},
			},
		},
	}

	stubCLITopology(t, top)

	var out captureWriter
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true

	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(out.String(), "Invisible") {
		t.Fatalf("expected invisible member to be hidden, got: %s", out.String())
	}
}

func TestGroupStatusAllShowsInvisible(t *testing.T) {
	flags := &rootFlags{Timeout: 2 * time.Second, Format: formatTSV}
	cmd := newGroupStatusCmd(flags)

	top := sonos.Topology{
		Groups: []sonos.Group{
			{
				ID: "G1",
				Coordinator: sonos.Member{
					Name:          "Office",
					IP:            "192.168.1.10",
					UUID:          "RINCON_OFF1400",
					IsCoordinator: true,
					IsVisible:     true,
				},
				Members: []sonos.Member{
					{Name: "Office", IP: "192.168.1.10", UUID: "RINCON_OFF1400", IsCoordinator: true, IsVisible: true},
					{Name: "Invisible", IP: "192.168.1.11", UUID: "RINCON_INV1400", IsVisible: false},
				},
			},
		},
	}

	stubCLITopology(t, top)

	cmd.SetArgs([]string{"--all"})
	var out captureWriter
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true

	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out.String(), "\tInvisible\t") {
		t.Fatalf("expected invisible member in TSV output, got: %s", out.String())
	}
}

func TestGroupSoloLeavesOthersThenTarget(t *testing.T) {
	flags := &rootFlags{Name: "Office", Timeout: 2 * time.Second, Format: formatJSON}
	cmd := newGroupSoloCmd(flags)

	top := sonos.Topology{
		Groups: []sonos.Group{
			{
				ID: "G1",
				Coordinator: sonos.Member{
					Name:          "Bar",
					IP:            "192.168.1.10",
					UUID:          "RINCON_BAR1400",
					IsCoordinator: true,
					IsVisible:     true,
				},
				Members: []sonos.Member{
					{Name: "Bar", IP: "192.168.1.10", UUID: "RINCON_BAR1400", IsCoordinator: true, IsVisible: true},
					{Name: "Office", IP: "192.168.1.20", UUID: "RINCON_OFF1400", IsVisible: true},
					{Name: "Invisible", IP: "192.168.1.21", UUID: "RINCON_INV1400", IsVisible: false},
				},
			},
		},
	}

	origGC := newGroupingClient
	t.Cleanup(func() {
		newGroupingClient = origGC
	})
	stubCLITopology(t, top)

	var left []string
	newGroupingClient = func(ip string, timeout time.Duration) groupingClient {
		return &recordingGroupingClient{ip: ip, joinedUUIDs: new([]string), leaveIPs: &left}
	}

	var out captureWriter
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true

	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Should have left Bar then Office (target last). Invisible is ignored.
	if len(left) != 2 || left[0] != "192.168.1.10" || left[1] != "192.168.1.20" {
		t.Fatalf("unexpected leave order: %#v", left)
	}
	if !strings.Contains(out.String(), "\"target\"") {
		t.Fatalf("expected json output, got: %s", out.String())
	}
}

func TestGroupUnjoinByIP(t *testing.T) {
	flags := &rootFlags{IP: testDenIP, Timeout: 2 * time.Second}
	cmd := newGroupUnjoinCmd(flags)

	stubDirectTopology(t, flags.IP)
	origGC := newGroupingClient
	t.Cleanup(func() { newGroupingClient = origGC })
	fakeClient := &fakeGroupingClient{}
	newGroupingClient = func(ip string, timeout time.Duration) groupingClient {
		if ip != testDenIP {
			t.Fatalf("unexpected ip: %s", ip)
		}
		return fakeClient
	}

	cmd.SetArgs([]string{})
	cmd.SetOut(newDiscardWriter())
	cmd.SetErr(newDiscardWriter())
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if fakeClient.leaveCalls != 1 {
		t.Fatalf("expected 1 leave call, got %d", fakeClient.leaveCalls)
	}
}

func TestGroupStatusOmitsInvisibleOnlyGroupsAndEmitsMemberArrays(t *testing.T) {
	top := testRoomTopology()
	sub := sonos.Member{Name: "Orphan Sub", IP: "192.0.2.15"}
	top.Groups = append(top.Groups,
		sonos.Group{ID: "orphan", Coordinator: sub, Members: []sonos.Member{sub}},
		sonos.Group{ID: "empty"})
	stubCLITopology(t, top)
	discoverTopology = func(_ context.Context, opts sonos.TopologyOptions) (sonos.Topology, error) {
		if opts.Match != nil {
			t.Error("group status should collect replies even when a default room is set")
		}
		return top, nil
	}
	for _, tt := range []struct {
		format string
		args   []string
		all    bool
	}{
		{format: formatJSON, args: []string{}},
		{format: formatPlain, args: []string{}},
		{format: formatJSON, args: []string{"--all"}, all: true},
	} {
		cmd := newGroupStatusCmd(&rootFlags{Name: "Den", Format: tt.format})
		cmd.SetArgs(tt.args)
		var out captureWriter
		cmd.SetOut(&out)
		if err := cmd.ExecuteContext(t.Context()); err != nil {
			t.Fatal(err)
		}
		result := out.String()
		if strings.Contains(result, "Orphan Sub") != tt.all || strings.Contains(result, `"members": null`) {
			t.Fatalf("format %s all=%t: %s", tt.format, tt.all, result)
		}
		if tt.format == formatJSON {
			var decoded sonos.Topology
			if err := json.Unmarshal([]byte(result), &decoded); err != nil {
				t.Fatal(err)
			}
			want := 2
			if tt.all {
				want = 4
			}
			if len(decoded.Groups) != want {
				t.Fatalf("got %d groups, want %d: %s", len(decoded.Groups), want, result)
			}
		} else if strings.Count(result, "Group:") != 2 {
			t.Fatalf("plain output includes empty groups: %s", result)
		}
	}
}

func TestGroupBreakupWaitsForTheMajorityView(t *testing.T) {
	den := sonos.Member{Name: "Den", IP: "192.0.2.10", UUID: "RINCON_DEN", IsVisible: true, IsCoordinator: true}
	for _, action := range []string{"solo", "dissolve"} {
		t.Run(action, func(t *testing.T) {
			stubCLITopology(t, sonos.Topology{})
			discoverTopology = func(_ context.Context, opts sonos.TopologyOptions) (sonos.Topology, error) {
				if opts.Match != nil {
					t.Error("accepts the first answer instead of the view most speakers share")
				}
				return sonos.Topology{Groups: []sonos.Group{{Coordinator: den, Members: []sonos.Member{den}}}}, nil
			}
			origClient := newGroupingClient
			t.Cleanup(func() { newGroupingClient = origClient })
			newGroupingClient = func(string, time.Duration) groupingClient { return &fakeGroupingClient{} }

			cmd := newGroupCmd(&rootFlags{Name: "Den", Timeout: time.Second})
			cmd.SetOut(newDiscardWriter())
			cmd.SetArgs([]string{action})
			if err := cmd.ExecuteContext(t.Context()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestGroupStatusOrderDoesNotDependOnTheSpeaker(t *testing.T) {
	room := func(name, ip string) sonos.Member {
		return sonos.Member{Name: name, IP: ip, UUID: "RINCON_" + ip, IsVisible: true}
	}
	attic, den, kitchen := room("Attic", "192.0.2.9"), room("Den", "192.0.2.8"), room("Kitchen", "192.0.2.7")
	var outputs []string
	for _, groups := range [][]sonos.Group{
		{{Coordinator: kitchen, Members: []sonos.Member{kitchen, den}}, {Coordinator: attic, Members: []sonos.Member{attic}}},
		{{Coordinator: attic, Members: []sonos.Member{attic}}, {Coordinator: kitchen, Members: []sonos.Member{den, kitchen}}},
	} {
		stubCLITopology(t, sonos.Topology{Groups: groups})
		var out strings.Builder
		cmd := newGroupCmd(&rootFlags{Format: formatTSV, Timeout: time.Second})
		cmd.SetOut(&out)
		cmd.SetArgs([]string{"status"})
		if err := cmd.ExecuteContext(t.Context()); err != nil {
			t.Fatal(err)
		}
		outputs = append(outputs, out.String())
	}
	if outputs[0] != outputs[1] || !strings.HasPrefix(outputs[0], "\tAttic\t") {
		t.Fatalf("order depends on the answering speaker:\n%s\n%s", outputs[0], outputs[1])
	}
}
