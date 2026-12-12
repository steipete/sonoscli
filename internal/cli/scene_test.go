package cli

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/steipete/sonoscli/internal/scenes"
	"github.com/steipete/sonoscli/internal/sonos"
)

type fakeSceneStore struct {
	scenes map[string]scenes.Scene
	put    scenes.Scene

	listCalls   int
	deleteCalls int
	deletedName string
}

func (f *fakeSceneStore) List() ([]scenes.SceneMeta, error) {
	f.listCalls++
	out := make([]scenes.SceneMeta, 0, len(f.scenes))
	for _, s := range f.scenes {
		out = append(out, scenes.SceneMeta{Name: s.Name, CreatedAt: s.CreatedAt})
	}
	return out, nil
}

func (f *fakeSceneStore) Get(name string) (scenes.Scene, bool, error) {
	sc, ok := f.scenes[name]
	return sc, ok, nil
}

func (f *fakeSceneStore) Put(scene scenes.Scene) error {
	if f.scenes == nil {
		f.scenes = map[string]scenes.Scene{}
	}
	f.put = scene
	f.scenes[scene.Name] = scene
	return nil
}

func (f *fakeSceneStore) Delete(name string) error {
	f.deleteCalls++
	f.deletedName = name
	delete(f.scenes, name)
	return nil
}

type fakeSceneTopologyGetter struct {
	top sonos.Topology
	err error
}

func (f *fakeSceneTopologyGetter) GetTopology(ctx context.Context) (sonos.Topology, error) {
	return f.top, f.err
}

type fakeSceneSpeaker struct {
	ip    string
	calls *[]string

	volume int
	mute   bool

	leaveCalls int
	joinCalls  int
	joinUUID   string
	joinErr    error

	setVolCalls int
	setVolValue int
	setVolErr   error

	setMuteCalls int
	setMuteValue bool
	setMuteErr   error

	leaveErr  error
	volumeErr error
	muteErr   error
}

func (f *fakeSceneSpeaker) LeaveGroup(ctx context.Context) error {
	f.record("leave")
	f.leaveCalls++
	return f.leaveErr
}

func (f *fakeSceneSpeaker) JoinGroup(ctx context.Context, coordinatorUUID string) error {
	f.record("join " + coordinatorUUID)
	f.joinCalls++
	f.joinUUID = coordinatorUUID
	return f.joinErr
}

func (f *fakeSceneSpeaker) GetVolume(ctx context.Context) (int, error) { return f.volume, f.volumeErr }

func (f *fakeSceneSpeaker) SetVolume(ctx context.Context, volume int) error {
	f.record("set volume")
	f.setVolCalls++
	f.setVolValue = volume
	return f.setVolErr
}
func (f *fakeSceneSpeaker) GetMute(ctx context.Context) (bool, error) { return f.mute, f.muteErr }
func (f *fakeSceneSpeaker) SetMute(ctx context.Context, mute bool) error {
	f.record("set mute")
	f.setMuteCalls++
	f.setMuteValue = mute
	return f.setMuteErr
}

func (f *fakeSceneSpeaker) record(action string) {
	if f.calls != nil {
		*f.calls = append(*f.calls, f.ip+" "+action)
	}
}

func TestSceneTopologyExplicitIPBypassesDiscovery(t *testing.T) {
	orig := newSceneTopologyGetter
	t.Cleanup(func() { newSceneTopologyGetter = orig })
	newSceneTopologyGetter = func(context.Context, time.Duration) (sceneTopologyGetter, error) {
		t.Fatal("explicit IP must bypass discovery")
		return nil, nil
	}
	getter, err := sceneTopologyClient(context.Background(), &rootFlags{IP: "127.0.0.1", Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	client, ok := getter.(*sonos.Client)
	if !ok || client.IP != "127.0.0.1" {
		t.Fatalf("unexpected direct topology client: %#v", getter)
	}
}

func TestSceneSaveCapturesGroupsAndDeviceAudio(t *testing.T) {
	flags := &rootFlags{Timeout: 2 * time.Second}
	cmd := newSceneCmd(flags)

	top := sonos.Topology{
		Groups: []sonos.Group{
			{
				ID: "G1",
				Coordinator: sonos.Member{
					Name:          "Living Room",
					IP:            "192.168.1.10",
					UUID:          "RINCON_LR1400",
					IsCoordinator: true,
					IsVisible:     true,
				},
				Members: []sonos.Member{
					{Name: "Living Room", IP: "192.168.1.10", UUID: "RINCON_LR1400", IsCoordinator: true, IsVisible: true},
					{Name: "Kitchen", IP: "192.168.1.11", UUID: "RINCON_K1400", IsVisible: true},
					{Name: "Sub", IP: "192.168.1.12", UUID: "RINCON_SUB", IsVisible: false},
				},
			},
		},
		ByIP: map[string]sonos.Member{
			"192.168.1.10": {Name: "Living Room", IP: "192.168.1.10", UUID: "RINCON_LR1400", IsVisible: true},
			"192.168.1.11": {Name: "Kitchen", IP: "192.168.1.11", UUID: "RINCON_K1400", IsVisible: true},
			"192.168.1.12": {Name: "Sub", IP: "192.168.1.12", UUID: "RINCON_SUB", IsVisible: false},
		},
	}

	store := &fakeSceneStore{}
	speakers := map[string]*fakeSceneSpeaker{
		"192.168.1.10": {ip: "192.168.1.10", volume: 10, mute: false},
		"192.168.1.11": {ip: "192.168.1.11", volume: 20, mute: true},
		"192.168.1.12": {ip: "192.168.1.12", volume: 1, mute: false},
	}

	origStore := newSceneStore
	origTG := newSceneTopologyGetter
	origClient := newSceneSpeakerClient
	t.Cleanup(func() {
		newSceneStore = origStore
		newSceneTopologyGetter = origTG
		newSceneSpeakerClient = origClient
	})

	newSceneStore = func() (scenes.Store, error) { return store, nil }
	newSceneTopologyGetter = func(ctx context.Context, timeout time.Duration) (sceneTopologyGetter, error) {
		return &fakeSceneTopologyGetter{top: top}, nil
	}
	newSceneSpeakerClient = func(ip string, timeout time.Duration) sceneSpeakerClient {
		s, ok := speakers[ip]
		if !ok {
			return &fakeSceneSpeaker{ip: ip}
		}
		return s
	}

	cmd.SetOut(newDiscardWriter())
	cmd.SetErr(newDiscardWriter())
	cmd.SetArgs([]string{"save", "Morning"})
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if store.put.Name != "Morning" {
		t.Fatalf("scene name: %q", store.put.Name)
	}
	if len(store.put.Groups) != 1 {
		t.Fatalf("expected 1 group, got %d", len(store.put.Groups))
	}
	// Invisible/bonded devices should not be included in scenes.
	if len(store.put.Devices) != 2 {
		t.Fatalf("expected 2 visible devices, got %d", len(store.put.Devices))
	}
}

func TestSceneApplyUngroupsJoinsAndRestoresAudio(t *testing.T) {
	flags := &rootFlags{Timeout: 2 * time.Second}
	cmd := newSceneCmd(flags)

	scene := scenes.Scene{
		Name: "Work",
		Groups: []scenes.SceneGroup{
			{
				CoordinatorUUID: "RINCON_A1400",
				CoordinatorName: "A",
				MemberUUIDs:     []string{"RINCON_A1400", "RINCON_B1400", "RINCON_C_INVISIBLE"},
			},
		},
		Devices: []scenes.SceneDevice{
			{UUID: "RINCON_A1400", Name: "A", IP: "192.168.1.10", Volume: 5, Mute: false},
			{UUID: "RINCON_B1400", Name: "B", IP: "192.168.1.11", Volume: 15, Mute: true},
			{UUID: "RINCON_C_INVISIBLE", Name: "C", IP: "192.168.1.12", Volume: 1, Mute: false},
		},
	}

	top := sonos.Topology{
		ByIP: map[string]sonos.Member{
			"192.168.1.10": {Name: "A", IP: "192.168.1.10", UUID: "RINCON_A1400", IsVisible: true},
			"192.168.1.11": {Name: "B", IP: "192.168.1.11", UUID: "RINCON_B1400", IsVisible: true},
			"192.168.1.12": {Name: "C", IP: "192.168.1.12", UUID: "RINCON_C_INVISIBLE", IsVisible: false},
		},
	}
	top.Groups = []sonos.Group{{
		Coordinator: top.ByIP["192.168.1.11"],
		Members:     []sonos.Member{top.ByIP["192.168.1.11"], top.ByIP["192.168.1.10"], top.ByIP["192.168.1.12"]},
	}}

	store := &fakeSceneStore{scenes: map[string]scenes.Scene{"Work": scene}}
	var calls []string
	speakers := map[string]*fakeSceneSpeaker{
		"192.168.1.10": {ip: "192.168.1.10", calls: &calls},
		"192.168.1.11": {ip: "192.168.1.11", calls: &calls},
		"192.168.1.12": {ip: "192.168.1.12", calls: &calls},
	}

	origStore := newSceneStore
	origTG := newSceneTopologyGetter
	origClient := newSceneSpeakerClient
	t.Cleanup(func() {
		newSceneStore = origStore
		newSceneTopologyGetter = origTG
		newSceneSpeakerClient = origClient
	})

	newSceneStore = func() (scenes.Store, error) { return store, nil }
	newSceneTopologyGetter = func(ctx context.Context, timeout time.Duration) (sceneTopologyGetter, error) {
		return &fakeSceneTopologyGetter{top: top}, nil
	}
	newSceneSpeakerClient = func(ip string, timeout time.Duration) sceneSpeakerClient {
		s := speakers[ip]
		if s == nil {
			return &fakeSceneSpeaker{ip: ip}
		}
		return s
	}

	cmd.SetOut(newDiscardWriter())
	cmd.SetErr(newDiscardWriter())
	cmd.SetArgs([]string{"apply", "Work"})
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// A leaves to take over as coordinator. B leaves before joining A.
	if speakers["192.168.1.10"].leaveCalls != 1 {
		t.Fatalf("expected A leaveCalls=1, got %d", speakers["192.168.1.10"].leaveCalls)
	}
	if speakers["192.168.1.11"].leaveCalls != 1 {
		t.Fatalf("expected B leaveCalls=1, got %d", speakers["192.168.1.11"].leaveCalls)
	}

	// B should join coordinator A.
	if speakers["192.168.1.11"].joinCalls != 1 || speakers["192.168.1.11"].joinUUID != "RINCON_A1400" {
		t.Fatalf("expected B join to RINCON_A1400, got calls=%d uuid=%q", speakers["192.168.1.11"].joinCalls, speakers["192.168.1.11"].joinUUID)
	}

	// Audio restored.
	if speakers["192.168.1.10"].setVolCalls != 1 || speakers["192.168.1.10"].setVolValue != 5 {
		t.Fatalf("expected A setVol=5 once, got calls=%d val=%d", speakers["192.168.1.10"].setVolCalls, speakers["192.168.1.10"].setVolValue)
	}
	if speakers["192.168.1.11"].setMuteCalls != 1 || speakers["192.168.1.11"].setMuteValue != true {
		t.Fatalf("expected B setMute=true once, got calls=%d val=%v", speakers["192.168.1.11"].setMuteCalls, speakers["192.168.1.11"].setMuteValue)
	}
	// Invisible device should be ignored.
	if s := speakers["192.168.1.12"]; s != nil && (s.leaveCalls != 0 || s.joinCalls != 0 || s.setVolCalls != 0 || s.setMuteCalls != 0) {
		t.Fatalf("expected invisible device untouched, got %+v", s)
	}
	want := []string{
		"192.168.1.10 leave", "192.168.1.11 leave",
		"192.168.1.10 set volume", "192.168.1.10 set mute",
		"192.168.1.11 set mute", "192.168.1.11 set volume", // ends up muted, so mute first
		"192.168.1.11 join RINCON_A1400",
	}
	if !slices.Equal(calls, want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
}

func TestSceneApplyReportsLeaveAndLevelErrors(t *testing.T) {
	flags := &rootFlags{Timeout: 2 * time.Second, Format: formatJSON}
	scene := scenes.Scene{
		Name: "Work",
		Groups: []scenes.SceneGroup{{
			CoordinatorUUID: "RINCON_A1400",
			MemberUUIDs:     []string{"RINCON_A1400", "RINCON_B1400"},
		}},
		Devices: []scenes.SceneDevice{
			{UUID: "RINCON_A1400", Name: "A", IP: "192.168.1.10", Volume: 5, Mute: false},
			{UUID: "RINCON_B1400", Name: "B", IP: "192.168.1.11", Volume: 15, Mute: true},
		},
	}
	top := sonos.Topology{
		ByIP: map[string]sonos.Member{
			"192.168.1.10": {Name: "A", IP: "192.168.1.10", UUID: "RINCON_A1400", IsVisible: true},
			"192.168.1.11": {Name: "B", IP: "192.168.1.11", UUID: "RINCON_B1400", IsVisible: true},
		},
	}
	top.Groups = []sonos.Group{{
		Coordinator: top.ByIP["192.168.1.11"],
		Members:     []sonos.Member{top.ByIP["192.168.1.11"], top.ByIP["192.168.1.10"]},
	}}
	origStore := newSceneStore
	origTG := newSceneTopologyGetter
	origClient := newSceneSpeakerClient
	t.Cleanup(func() {
		newSceneStore = origStore
		newSceneTopologyGetter = origTG
		newSceneSpeakerClient = origClient
	})
	newSceneTopologyGetter = func(ctx context.Context, timeout time.Duration) (sceneTopologyGetter, error) {
		return &fakeSceneTopologyGetter{top: top}, nil
	}

	cases := []struct {
		name    string
		speaker *fakeSceneSpeaker
		want    string
	}{
		{name: "leave", speaker: &fakeSceneSpeaker{ip: "192.168.1.10", leaveErr: errors.New("busy")}, want: "leave group for A"},
		{name: "join", speaker: &fakeSceneSpeaker{ip: "192.168.1.11", joinErr: errors.New("busy")}, want: "join group for B"},
		{name: "mute", speaker: &fakeSceneSpeaker{ip: "192.168.1.10", setMuteErr: errors.New("busy")}, want: "set mute for A"},
		{name: "volume", speaker: &fakeSceneSpeaker{ip: "192.168.1.10", setVolErr: errors.New("busy")}, want: "set volume for A"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeSceneStore{scenes: map[string]scenes.Scene{"Work": scene}}
			speakers := map[string]*fakeSceneSpeaker{
				"192.168.1.10": {ip: "192.168.1.10"},
				"192.168.1.11": {ip: "192.168.1.11"},
			}
			speakers[tc.speaker.ip] = tc.speaker
			newSceneStore = func() (scenes.Store, error) { return store, nil }
			newSceneSpeakerClient = func(ip string, timeout time.Duration) sceneSpeakerClient {
				return speakers[ip]
			}
			cmd := newSceneCmd(flags)
			var out strings.Builder
			cmd.SetOut(&out)
			cmd.SetErr(newDiscardWriter())
			cmd.SetArgs([]string{"apply", "Work"})
			cmd.SilenceErrors = true
			cmd.SilenceUsage = true
			err := cmd.ExecuteContext(context.Background())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
			if strings.Contains(out.String(), "scene.apply") {
				t.Fatalf("printed success: %s", out.String())
			}
		})
	}
}

func TestSceneApplyMissingScene(t *testing.T) {
	flags := &rootFlags{Timeout: 2 * time.Second}
	cmd := newSceneCmd(flags)

	store := &fakeSceneStore{scenes: map[string]scenes.Scene{}}

	origStore := newSceneStore
	origTG := newSceneTopologyGetter
	t.Cleanup(func() {
		newSceneStore = origStore
		newSceneTopologyGetter = origTG
	})

	newSceneStore = func() (scenes.Store, error) { return store, nil }
	newSceneTopologyGetter = func(ctx context.Context, timeout time.Duration) (sceneTopologyGetter, error) {
		return nil, errors.New("should not be called")
	}

	cmd.SetOut(newDiscardWriter())
	cmd.SetErr(newDiscardWriter())
	cmd.SetArgs([]string{"apply", "Nope"})
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	if err := cmd.ExecuteContext(context.Background()); err == nil {
		t.Fatalf("expected error")
	}
}

func TestSceneApplyStandalone(t *testing.T) {
	a := sonos.Member{Name: "A", UUID: "RINCON_A1400", IP: "192.168.1.10", IsVisible: true, IsCoordinator: true}
	b := sonos.Member{Name: "B", UUID: "RINCON_B1400", IP: "192.168.1.11", IsVisible: true}
	top := sonos.Topology{
		ByName: map[string]sonos.Member{"A": a, "B": b},
		ByIP:   map[string]sonos.Member{a.IP: a, b.IP: b},
		Groups: []sonos.Group{{Coordinator: a, Members: []sonos.Member{a, b}}},
	}
	scene := scenes.Scene{
		Name:    "Work",
		Groups:  []scenes.SceneGroup{{CoordinatorUUID: a.UUID, MemberUUIDs: []string{a.UUID}}},
		Devices: []scenes.SceneDevice{{UUID: a.UUID, Name: a.Name, IP: "192.0.2.123", Volume: 5}},
	}
	origStore := newSceneStore
	origTG := newSceneTopologyGetter
	origClient := newSceneSpeakerClient
	t.Cleanup(func() {
		newSceneStore = origStore
		newSceneTopologyGetter = origTG
		newSceneSpeakerClient = origClient
	})
	newSceneStore = func() (scenes.Store, error) {
		return &fakeSceneStore{scenes: map[string]scenes.Scene{"Work": scene}}, nil
	}
	cases := []struct {
		name    string
		only    string
		groups  []sonos.Group
		want    []string
		wantErr string
	}{
		{
			name:    "only rejects a room outside the scene before speaker commands",
			only:    "b",
			groups:  top.Groups,
			wantErr: `room "B" is not part of scene "Work"`,
		},
		{
			name:   "only detaches the saved standalone room",
			only:   "A",
			groups: top.Groups,
			want:   []string{a.IP + " leave", a.IP + " set volume", a.IP + " set mute"},
		},
		{
			name: "full apply restores audio without regrouping a matching scene",
			groups: []sonos.Group{
				{Coordinator: a, Members: []sonos.Member{a}},
				{Coordinator: b, Members: []sonos.Member{b}},
			},
			want: []string{a.IP + " set volume", a.IP + " set mute"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			top.Groups = tc.groups
			newSceneTopologyGetter = func(context.Context, time.Duration) (sceneTopologyGetter, error) {
				return &fakeSceneTopologyGetter{top: top}, nil
			}
			var calls []string
			newSceneSpeakerClient = func(ip string, _ time.Duration) sceneSpeakerClient {
				return &fakeSceneSpeaker{ip: ip, calls: &calls}
			}
			args := []string{"apply", "Work"}
			if tc.only != "" {
				args = append(args, "--only", tc.only)
			}
			cmd := newSceneCmd(&rootFlags{Timeout: 2 * time.Second})
			cmd.SetOut(newDiscardWriter())
			cmd.SetErr(newDiscardWriter())
			cmd.SetArgs(args)
			cmd.SilenceErrors = true
			cmd.SilenceUsage = true
			err := cmd.ExecuteContext(context.Background())
			if tc.wantErr != "" {
				if err == nil || err.Error() != tc.wantErr {
					t.Fatalf("error = %v, want %q", err, tc.wantErr)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(calls, tc.want) {
				t.Fatalf("calls = %v, want %v", calls, tc.want)
			}
		})
	}
}

func TestSceneListPlain(t *testing.T) {
	flags := &rootFlags{Timeout: 2 * time.Second, Format: formatPlain}
	cmd := newSceneCmd(flags)

	store := &fakeSceneStore{scenes: map[string]scenes.Scene{
		"Morning": {Name: "Morning", CreatedAt: time.Date(2025, 12, 13, 0, 0, 0, 0, time.UTC)},
	}}

	origStore := newSceneStore
	t.Cleanup(func() { newSceneStore = origStore })
	newSceneStore = func() (scenes.Store, error) { return store, nil }

	var out captureWriter
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"list"})
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if store.listCalls != 1 {
		t.Fatalf("expected listCalls=1, got %d", store.listCalls)
	}
	if !strings.Contains(out.String(), "Morning") {
		t.Fatalf("unexpected output: %q", out.String())
	}
}

func TestSceneDeleteJSON(t *testing.T) {
	flags := &rootFlags{Timeout: 2 * time.Second, Format: formatJSON}
	cmd := newSceneCmd(flags)

	store := &fakeSceneStore{scenes: map[string]scenes.Scene{
		"Work": {Name: "Work"},
	}}

	origStore := newSceneStore
	t.Cleanup(func() { newSceneStore = origStore })
	newSceneStore = func() (scenes.Store, error) { return store, nil }

	var out captureWriter
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"delete", "Work"})
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if store.deleteCalls != 1 || store.deletedName != "Work" {
		t.Fatalf("expected delete Work once, got calls=%d name=%q", store.deleteCalls, store.deletedName)
	}
	if !strings.Contains(out.String(), "\"action\": \"scene.delete\"") {
		t.Fatalf("unexpected output: %q", out.String())
	}
}

func TestSceneSaveDoesNotStoreZeroWhenLevelReadFails(t *testing.T) {
	flags := &rootFlags{Timeout: 2 * time.Second}
	top := sonos.Topology{
		Groups: []sonos.Group{
			{
				ID: "G1",
				Coordinator: sonos.Member{
					Name: "Living Room", IP: "192.168.1.10", UUID: "RINCON_LR1400",
					IsCoordinator: true, IsVisible: true,
				},
				Members: []sonos.Member{
					{Name: "Living Room", IP: "192.168.1.10", UUID: "RINCON_LR1400", IsCoordinator: true, IsVisible: true},
					{Name: "Kitchen", IP: "192.168.1.11", UUID: "RINCON_K1400", IsVisible: true},
				},
			},
		},
	}

	origStore := newSceneStore
	origTG := newSceneTopologyGetter
	origClient := newSceneSpeakerClient
	t.Cleanup(func() {
		newSceneStore = origStore
		newSceneTopologyGetter = origTG
		newSceneSpeakerClient = origClient
	})
	newSceneTopologyGetter = func(ctx context.Context, timeout time.Duration) (sceneTopologyGetter, error) {
		return &fakeSceneTopologyGetter{top: top}, nil
	}

	cases := []struct {
		name    string
		speaker *fakeSceneSpeaker
		want    string
	}{
		{
			name:    "volume",
			speaker: &fakeSceneSpeaker{ip: "192.168.1.11", volumeErr: errors.New("timeout")},
			want:    "get volume for Kitchen",
		},
		{
			name:    "mute",
			speaker: &fakeSceneSpeaker{ip: "192.168.1.11", volume: 20, muteErr: errors.New("timeout")},
			want:    "get mute for Kitchen",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeSceneStore{}
			speakers := map[string]*fakeSceneSpeaker{
				"192.168.1.10": {ip: "192.168.1.10", volume: 15},
				"192.168.1.11": tc.speaker,
			}
			newSceneStore = func() (scenes.Store, error) { return store, nil }
			newSceneSpeakerClient = func(ip string, timeout time.Duration) sceneSpeakerClient {
				return speakers[ip]
			}

			cmd := newSceneCmd(flags)
			cmd.SetOut(newDiscardWriter())
			cmd.SetErr(newDiscardWriter())
			cmd.SetArgs([]string{"save", "Morning"})
			cmd.SilenceErrors = true
			cmd.SilenceUsage = true
			err := cmd.ExecuteContext(context.Background())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
			if store.put.Name != "" {
				t.Fatalf("stored scene %q with volume %d mute %v", store.put.Name, firstVolume(store.put), firstMute(store.put))
			}
		})
	}
}

func TestSceneSaveKeepsAReportedZeroVolume(t *testing.T) {
	flags := &rootFlags{Timeout: 2 * time.Second}
	top := sonos.Topology{
		Groups: []sonos.Group{
			{
				ID: "G1",
				Coordinator: sonos.Member{
					Name: "Living Room", IP: "192.168.1.10", UUID: "RINCON_LR1400",
					IsCoordinator: true, IsVisible: true,
				},
				Members: []sonos.Member{
					{Name: "Living Room", IP: "192.168.1.10", UUID: "RINCON_LR1400", IsCoordinator: true, IsVisible: true},
				},
			},
		},
	}
	store := &fakeSceneStore{}
	origStore := newSceneStore
	origTG := newSceneTopologyGetter
	origClient := newSceneSpeakerClient
	t.Cleanup(func() {
		newSceneStore = origStore
		newSceneTopologyGetter = origTG
		newSceneSpeakerClient = origClient
	})
	newSceneStore = func() (scenes.Store, error) { return store, nil }
	newSceneTopologyGetter = func(ctx context.Context, timeout time.Duration) (sceneTopologyGetter, error) {
		return &fakeSceneTopologyGetter{top: top}, nil
	}
	newSceneSpeakerClient = func(ip string, timeout time.Duration) sceneSpeakerClient {
		return &fakeSceneSpeaker{ip: ip, volume: 0, mute: false}
	}

	cmd := newSceneCmd(flags)
	cmd.SetOut(newDiscardWriter())
	cmd.SetErr(newDiscardWriter())
	cmd.SetArgs([]string{"save", "Quiet"})
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(store.put.Devices) != 1 || store.put.Devices[0].Volume != 0 || store.put.Devices[0].Mute {
		t.Fatalf("device = %+v", store.put.Devices)
	}
}

func TestSceneApplyOnlyKeepsGroup(t *testing.T) {
	flags := &rootFlags{Timeout: 2 * time.Second}
	scene := scenes.Scene{
		Name: "Work",
		Groups: []scenes.SceneGroup{
			{
				CoordinatorUUID: "RINCON_A1400",
				CoordinatorName: "A",
				MemberUUIDs:     []string{"RINCON_A1400", "RINCON_B1400"},
			},
		},
		Devices: []scenes.SceneDevice{
			{UUID: "RINCON_A1400", Name: "A", IP: "192.168.1.10", Volume: 5, Mute: false},
			{UUID: "RINCON_B1400", Name: "B", IP: "192.168.1.11", Volume: 15, Mute: true},
		},
	}
	top := sonos.Topology{
		ByName: map[string]sonos.Member{
			"A": {Name: "A", IP: "192.168.1.10", UUID: "RINCON_A1400", IsVisible: true},
			"B": {Name: "B", IP: "192.168.1.11", UUID: "RINCON_B1400", IsVisible: true},
		},
		ByIP: map[string]sonos.Member{
			"192.168.1.10": {Name: "A", IP: "192.168.1.10", UUID: "RINCON_A1400", IsVisible: true},
			"192.168.1.11": {Name: "B", IP: "192.168.1.11", UUID: "RINCON_B1400", IsVisible: true},
		},
	}
	a := top.ByName["A"]
	b := top.ByName["B"]
	top.Groups = []sonos.Group{
		{Coordinator: a, Members: []sonos.Member{a}},
		{Coordinator: b, Members: []sonos.Member{b}},
	}

	run := func(t *testing.T, args []string) map[string]*fakeSceneSpeaker {
		t.Helper()
		speakers := map[string]*fakeSceneSpeaker{
			"192.168.1.10": {ip: "192.168.1.10"},
			"192.168.1.11": {ip: "192.168.1.11"},
		}
		origStore := newSceneStore
		origTG := newSceneTopologyGetter
		origClient := newSceneSpeakerClient
		t.Cleanup(func() {
			newSceneStore = origStore
			newSceneTopologyGetter = origTG
			newSceneSpeakerClient = origClient
		})
		newSceneStore = func() (scenes.Store, error) {
			return &fakeSceneStore{scenes: map[string]scenes.Scene{"Work": scene}}, nil
		}
		newSceneTopologyGetter = func(ctx context.Context, timeout time.Duration) (sceneTopologyGetter, error) {
			return &fakeSceneTopologyGetter{top: top}, nil
		}
		newSceneSpeakerClient = func(ip string, timeout time.Duration) sceneSpeakerClient {
			s := speakers[ip]
			if s == nil {
				return &fakeSceneSpeaker{ip: ip}
			}
			return s
		}

		cmd := newSceneCmd(flags)
		cmd.SetOut(newDiscardWriter())
		cmd.SetErr(newDiscardWriter())
		cmd.SetArgs(args)
		cmd.SilenceErrors = true
		cmd.SilenceUsage = true
		if err := cmd.ExecuteContext(context.Background()); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		return speakers
	}

	t.Run("member", func(t *testing.T) {
		speakers := run(t, []string{"apply", "Work", "--only", "B"})
		b := speakers["192.168.1.11"]
		if b.leaveCalls != 0 {
			t.Fatalf("LeaveGroup ungrouped B: %d calls", b.leaveCalls)
		}
		if b.joinCalls != 1 || b.joinUUID != "RINCON_A1400" {
			t.Fatalf("B join = calls %d uuid %q", b.joinCalls, b.joinUUID)
		}
		if b.setVolCalls != 1 || b.setVolValue != 15 {
			t.Fatalf("B volume = calls %d value %d", b.setVolCalls, b.setVolValue)
		}
		if b.setMuteCalls != 1 || !b.setMuteValue {
			t.Fatalf("B mute = calls %d value %v", b.setMuteCalls, b.setMuteValue)
		}
		a := speakers["192.168.1.10"]
		if a.leaveCalls != 0 || a.joinCalls != 0 || a.setVolCalls != 0 || a.setMuteCalls != 0 {
			t.Fatalf("other room changed: %+v", a)
		}
	})

	t.Run("coordinator", func(t *testing.T) {
		speakers := run(t, []string{"apply", "Work", "--only", "A"})
		a := speakers["192.168.1.10"]
		if a.leaveCalls != 0 || a.joinCalls != 0 {
			t.Fatalf("coordinator group changed: leave %d join %d", a.leaveCalls, a.joinCalls)
		}
		if a.setVolCalls != 1 || a.setVolValue != 5 || a.setMuteCalls != 1 || a.setMuteValue {
			t.Fatalf("coordinator audio = vol calls %d value %d mute calls %d value %v", a.setVolCalls, a.setVolValue, a.setMuteCalls, a.setMuteValue)
		}
		b := speakers["192.168.1.11"]
		if b.leaveCalls != 0 || b.joinCalls != 0 || b.setVolCalls != 0 || b.setMuteCalls != 0 {
			t.Fatalf("other room changed: %+v", b)
		}
	})

	t.Run("absent coordinator", func(t *testing.T) {
		savedName := top.ByName
		savedIP := top.ByIP
		savedGroups := top.Groups
		top.ByName = map[string]sonos.Member{"B": savedName["B"]}
		top.ByIP = map[string]sonos.Member{"192.168.1.11": savedIP["192.168.1.11"]}
		top.Groups = savedGroups[1:]
		t.Cleanup(func() {
			top.ByName = savedName
			top.ByIP = savedIP
			top.Groups = savedGroups
		})
		speakers := run(t, []string{"apply", "Work", "--only", "B"})
		b := speakers["192.168.1.11"]
		if b.joinCalls != 0 {
			t.Fatalf("joined absent coordinator, calls %d uuid %q", b.joinCalls, b.joinUUID)
		}
	})
}

func firstVolume(scene scenes.Scene) int {
	if len(scene.Devices) == 0 {
		return -1
	}
	return scene.Devices[0].Volume
}

func firstMute(scene scenes.Scene) bool {
	if len(scene.Devices) == 0 {
		return false
	}
	return scene.Devices[0].Mute
}

// An unbonded sub is its own group in the live topology but is not a room.
func TestSceneIgnoresHiddenSpeakers(t *testing.T) {
	room := sonos.Member{Name: "Den", IP: "192.168.1.10", UUID: "RINCON_DEN", IsCoordinator: true, IsVisible: true}
	sub := sonos.Member{Name: "Sub", IP: "192.168.1.11", UUID: "RINCON_SUB", IsCoordinator: true}
	top := sonos.Topology{
		Groups: []sonos.Group{
			{ID: "G1", Coordinator: room, Members: []sonos.Member{room}},
			{ID: "G2", Coordinator: sub, Members: []sonos.Member{sub}},
		},
		ByName: map[string]sonos.Member{"Den": room, "Sub": sub},
		ByIP:   map[string]sonos.Member{room.IP: room, sub.IP: sub},
	}
	store := &fakeSceneStore{}
	speakerCalls := 0
	origStore, origTG, origClient := newSceneStore, newSceneTopologyGetter, newSceneSpeakerClient
	t.Cleanup(func() {
		newSceneStore, newSceneTopologyGetter, newSceneSpeakerClient = origStore, origTG, origClient
	})
	newSceneStore = func() (scenes.Store, error) { return store, nil }
	newSceneTopologyGetter = func(context.Context, time.Duration) (sceneTopologyGetter, error) {
		return &fakeSceneTopologyGetter{top: top}, nil
	}
	newSceneSpeakerClient = func(ip string, _ time.Duration) sceneSpeakerClient {
		speakerCalls++
		return &fakeSceneSpeaker{ip: ip}
	}
	run := func(args ...string) error {
		cmd := newSceneCmd(&rootFlags{Timeout: time.Second})
		cmd.SetOut(newDiscardWriter())
		cmd.SetErr(newDiscardWriter())
		cmd.SilenceErrors, cmd.SilenceUsage = true, true
		cmd.SetArgs(args)
		return cmd.ExecuteContext(t.Context())
	}

	if err := run("save", "Quiet"); err != nil {
		t.Fatal(err)
	}
	if len(store.put.Groups) != 1 || store.put.Groups[0].CoordinatorUUID != room.UUID {
		t.Fatalf("saved groups = %+v, want only the visible room", store.put.Groups)
	}

	store.scenes = map[string]scenes.Scene{"Quiet": store.put}
	speakerCalls = 0
	err := run("apply", "Quiet", "--only", "Sub")
	if err == nil || !strings.Contains(err.Error(), "not a room") {
		t.Fatalf("apply --only hidden speaker: err = %v", err)
	}
	if speakerCalls != 0 {
		t.Fatalf("hidden speaker received %d commands", speakerCalls)
	}
}
