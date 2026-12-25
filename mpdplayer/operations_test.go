package mpdplayer

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func assertCommands(t *testing.T, f *fakeMPD, want ...string) {
	t.Helper()
	if got := f.sent(); !reflect.DeepEqual(got, want) {
		t.Errorf("commands = %q, want %q", got, want)
	}
}

func assertQueue(t *testing.T, f *fakeMPD, want ...string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.queue) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(f.queue, want) {
		t.Errorf("queue = %q, want %q", f.queue, want)
	}
}

func TestStartPlayback(t *testing.T) {
	f := newFakeMPD()
	f.queue = []string{"old/track.flac"}
	client := f.start(t)

	if err := client.StartPlayback("http://radio.example/stream"); err != nil {
		t.Fatal(err)
	}
	assertCommands(t, f, "clear", "add http://radio.example/stream", "play")
	assertQueue(t, f, "http://radio.example/stream")
}

func TestStartPlaylistEntry(t *testing.T) {
	f := newFakeMPD()
	f.queue = []string{"old/track.flac"}
	f.playlists = map[string][]string{"Webradios": {"http://a.example/", "http://b.example/"}}
	client := f.start(t)

	if err := client.StartPlaylistEntry("Webradios", 1); err != nil {
		t.Fatal(err)
	}
	assertCommands(t, f, "clear", "load Webradios 1:2", "play")
	assertQueue(t, f, "http://b.example/")
}

func TestGetFolders(t *testing.T) {
	library, both := Folders{Music: "/m"}, Folders{Music: "/m", Playlists: "/p"}
	tests := []struct {
		name                    string
		refuseConfig, noFolders bool
		configured, want        Folders
		wantCommands            []string
	}{
		{name: "told by MPD", want: Folders{Music: "/music", Playlists: "/playlists"}, wantCommands: []string{"config"}},
		{name: "one configured", configured: library, want: Folders{Music: "/m", Playlists: "/playlists"}, wantCommands: []string{"config"}},
		{name: "configured", configured: both, want: both, wantCommands: []string{}},
		// Over TCP, asking again would not help
		{name: "refused", refuseConfig: true, configured: library, want: library, wantCommands: []string{"config"}},
		{name: "not told", noFolders: true, wantCommands: []string{"config"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeMPD()
			f.refuseConfig, f.noFolders = tt.refuseConfig, tt.noFolders
			got, err := f.start(t).GetFolders(tt.configured)
			if err != nil || got != tt.want {
				t.Errorf("GetFolders() = %+v, %v, want %+v", got, err, tt.want)
			}
			assertCommands(t, f, tt.wantCommands...)
		})
	}
}

func TestStartDiscPlayback(t *testing.T) {
	const (
		inLibrary = ".disc-cuer/disc/playlist.cue"
		local     = "/music/.disc-cuer/disc/playlist.cue"
	)
	tests := []struct {
		name        string
		sheet       string // the only path MPD finds the sheet at
		refuseLocal bool
		want        []string
	}{
		{"sheet in the library, over TCP", inLibrary, true, []string{"clear", "load " + inLibrary, "play"}},
		// MPDLibraryFolder is not the folder MPD uses
		{"sheet out of the library, over the socket", local, false, []string{"clear", "load " + inLibrary, "load " + local, "play"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeMPD()
			f.playlists = map[string][]string{tt.sheet: {"cdda:///1", "cdda:///2"}}
			f.refuseLocal = tt.refuseLocal
			f.queue = []string{"old/track.flac"}
			client := f.start(t)

			if err := client.StartDiscPlayback(context.Background(), "/dev/sr0", local); err != nil {
				t.Fatal(err)
			}
			assertCommands(t, f, tt.want...)
			assertQueue(t, f, "cdda:///1", "cdda:///2")
		})
	}
}

func TestCueURIs(t *testing.T) {
	const cuePath = "/music/discs/9c0bf40c/playlist.cue"
	tests := []struct {
		name, cueFolder, cuePath string
		want                     []string
	}{
		{"cache in the library", "discs", cuePath, []string{"discs/9c0bf40c/playlist.cue", cuePath}},
		{"cleaned as the cache path is", "/cache/../discs/", cuePath, []string{"discs/9c0bf40c/playlist.cue", cuePath}},
		{"cache at the library root", ".", "/music/9c0bf40c/playlist.cue", []string{"9c0bf40c/playlist.cue", "/music/9c0bf40c/playlist.cue"}},
		{"cache out of the library", "../discs", cuePath, []string{cuePath}},
		{"no sheet", "discs", "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cueURIs(tt.cueFolder, tt.cuePath); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("cueURIs(%q, %q) = %q, want %q", tt.cueFolder, tt.cuePath, got, tt.want)
			}
		})
	}
}

func TestStartDiscPlaybackFallsBackToDrive(t *testing.T) {
	tests := []struct {
		name    string
		cuePath string
		want    []string
	}{
		{"no cue", "", []string{"clear"}},
		{"cue failing to load", "/music/.disc-cuer/missing/playlist.cue", []string{"clear", "load .disc-cuer/missing/playlist.cue", "load /music/.disc-cuer/missing/playlist.cue"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeMPD()
			client := f.start(t)

			// The fallback reads the drive, which is not one here
			if err := client.StartDiscPlayback(context.Background(), filepath.Join(t.TempDir(), "sr0"), tt.cuePath); err == nil {
				t.Fatal("expected error reading the tracks of a missing drive")
			}
			assertCommands(t, f, tt.want...)
		})
	}
}

func TestStartDiscPlaybackCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f := newFakeMPD()
	f.queue = []string{"old/track.flac"}
	client := f.start(t)

	if err := client.StartDiscPlayback(ctx, "/dev/sr0", ""); !errors.Is(err, context.Canceled) {
		t.Errorf("StartDiscPlayback() error = %v, want context.Canceled", err)
	}
	assertQueue(t, f, "old/track.flac")
}

func TestStartUSBPlayback(t *testing.T) {
	f := newFakeMPD()
	client := f.start(t)

	if err := client.StartUSBPlayback(context.Background(), "MYUSB"); err != nil {
		t.Fatal(err)
	}
	assertCommands(t, f, "update MYUSB", "status", "clear", "add MYUSB", "play")
}

func TestStartUSBPlaybackWaitsForUpdate(t *testing.T) {
	f := newFakeMPD()
	f.updating = 2
	client := f.start(t)

	if err := client.StartUSBPlayback(context.Background(), "MYUSB"); err != nil {
		t.Fatal(err)
	}
	// The queue is replaced once the update is over
	assertCommands(t, f, "update MYUSB", "status", "status", "status", "clear", "add MYUSB", "play")
}

func TestStartUSBPlaybackLeavesMPDWhileUpdating(t *testing.T) {
	f := newFakeMPD()
	f.updating = 1 << 30
	f.queue = []string{"old/track.flac"}
	f.current = 0
	client := f.start(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	started := make(chan error, 1)
	go func() { started <- client.StartUSBPlayback(ctx, "MYUSB") }()
	waitCommand(t, f, "status")

	stopped := make(chan error, 1)
	go func() { stopped <- client.Stop() }()
	select {
	case err := <-stopped:
		if err != nil {
			t.Errorf("Stop() during the update error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Error("Stop() waits for the end of the update")
	}

	cancel()
	select {
	case err := <-started:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("StartUSBPlayback() error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("StartUSBPlayback() still waits once its context has ended")
	}
	assertQueue(t, f, "old/track.flac")
}

// The storage may be removed as the update ends: its files are not played.
func TestStartUSBPlaybackCanceledAsUpdateEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := newFakeMPD()
	f.onStatus = cancel
	f.queue = []string{"old/track.flac"}
	f.current = 0
	client := f.start(t)

	if err := client.StartUSBPlayback(ctx, "MYUSB"); !errors.Is(err, context.Canceled) {
		t.Errorf("StartUSBPlayback() error = %v, want context.Canceled", err)
	}
	assertCommands(t, f, "update MYUSB", "status")
	assertQueue(t, f, "old/track.flac")
}

func TestStartUSBPlaybackKeepsQueueWhenUpdateFails(t *testing.T) {
	f := newFakeMPD()
	f.failUpdate = true
	f.queue = []string{"old/track.flac"}
	f.current = 0
	client := f.start(t)

	if err := client.StartUSBPlayback(context.Background(), "MYUSB"); !errors.Is(err, ErrMPD) {
		t.Errorf("StartUSBPlayback() error = %v, want ErrMPD", err)
	}
	assertCommands(t, f, "update MYUSB")
	assertQueue(t, f, "old/track.flac")
}

func TestStartUSBPlaybackKeepsQueueWhenMPDRestarts(t *testing.T) {
	f := newFakeMPD()
	f.updating = 1 << 30
	f.restartOnStatus = true
	f.queue = []string{"old/track.flac"}
	f.current = 0
	client := f.start(t)

	if err := client.StartUSBPlayback(context.Background(), "MYUSB"); !errors.Is(err, ErrMPD) {
		t.Errorf("StartUSBPlayback() error = %v, want ErrMPD", err)
	}
	assertCommands(t, f, "update MYUSB", "status")
	assertQueue(t, f, "old/track.flac")
}

// waitCommand waits for f to receive command.
func waitCommand(t *testing.T, f *fakeMPD, command string) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if slices.Contains(f.sent(), command) {
			return
		}
	}
	t.Fatalf("MPD did not receive %q", command)
}

func TestStopAndRemove(t *testing.T) {
	queue := []string{"cdda:///1", "usb/a.flac", "cdda:///2", "cdda:///3", "usb/b.flac", "cdda:///4"}
	tests := []struct {
		name      string
		prefix    string
		current   int
		wantStop  bool
		wantQueue []string
	}{
		{"prefix playing", CDDAPathPrefix, 2, true, []string{"usb/a.flac", "usb/b.flac"}},
		{"other playing", CDDAPathPrefix, 1, false, []string{"usb/a.flac", "usb/b.flac"}},
		{"nothing playing", CDDAPathPrefix, -1, true, []string{"usb/a.flac", "usb/b.flac"}},
		{"usb prefix", "usb", 0, false, []string{"cdda:///1", "cdda:///2", "cdda:///3", "cdda:///4"}},
		{"prefix absent", "nas", 0, false, queue},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeMPD()
			f.queue = append([]string(nil), queue...)
			f.current = tt.current
			client := f.start(t)

			if err := client.StopAndRemove(tt.prefix); err != nil {
				t.Fatal(err)
			}
			stopped := false
			for _, c := range f.sent() {
				stopped = stopped || c == "stop"
			}
			if stopped != tt.wantStop {
				t.Errorf("stop sent = %v, want %v", stopped, tt.wantStop)
			}
			assertQueue(t, f, tt.wantQueue...)
		})
	}
}

func TestDiscPrefixes(t *testing.T) {
	cue := []string{"cdda://", ".disc-cuer/"}
	cddaOnly := []string{"cdda://"}
	tests := []struct {
		cueFolder string
		want      []string
	}{
		{".disc-cuer", cue},
		// The CUE cache is MPDLibraryFolder joined with cueFolder, which
		// filepath.Join cleans
		{".disc-cuer/", cue},
		{"./.disc-cuer", cue},
		{"/.disc-cuer", cue},
		{"cache/../.disc-cuer", cue},
		{"cache//discs", []string{"cdda://", "cache/discs/"}},
		// The library root or a cache out of the MPD library: no prefix, as
		// an empty one would match the whole library
		{"", cddaOnly},
		{".", cddaOnly},
		{"/", cddaOnly},
		{"..", cddaOnly},
		{"../cuer", cddaOnly},
	}
	for _, tt := range tests {
		if got := discPrefixes(tt.cueFolder); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("discPrefixes(%q) = %q, want %q", tt.cueFolder, got, tt.want)
		}
	}
}

func TestStopAndRemoveDiscTracks(t *testing.T) {
	f := newFakeMPD()
	f.queue = []string{".disc-cuer/6507c409/playlist.cue/track0001", "usb/a.flac", "cdda:///2"}
	f.current = 0
	client := f.start(t)

	if err := client.StopAndRemove(client.DiscPrefixes()...); err != nil {
		t.Fatal(err)
	}
	assertCommands(t, f, "currentsong", "stop", "playlistinfo", "delete 2:3", "delete 0:1")
	assertQueue(t, f, "usb/a.flac")
}

func TestStopIfPlaying(t *testing.T) {
	queue := []string{"usb/a.flac", "cdda:///1", "cdda:///2", "usb2/b.flac"}
	tests := []struct {
		name     string
		prefix   string
		current  int
		wantStop bool
	}{
		{"disc playing", CDDAPathPrefix, 1, true},
		{"other playing", CDDAPathPrefix, 0, false},
		{"mount playing", "usb/", 0, true},
		{"mount with a longer name playing", "usb/", 3, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeMPD()
			f.queue = append([]string(nil), queue...)
			f.current = tt.current
			client := f.start(t)

			if err := client.StopIfPlaying(tt.prefix); err != nil {
				t.Fatal(err)
			}
			stopped := false
			for _, c := range f.sent() {
				stopped = stopped || c == "stop"
			}
			if stopped != tt.wantStop {
				t.Errorf("stop sent = %v, want %v", stopped, tt.wantStop)
			}
			// The queue is kept, unlike StopAndRemove
			assertQueue(t, f, queue...)
		})
	}
}

func TestMount(t *testing.T) {
	const neighbor = "udisks://Kingston-1234-by-uuid-AAAA-BBBB"
	tests := []struct {
		name       string
		mounts     []fakeMount
		neighbors  []string
		ids        []string
		wantErr    string
		wantMounts []fakeMount
	}{
		{
			name:       "neighbor found by uuid",
			neighbors:  []string{"udisks://other", neighbor},
			ids:        []string{"AAAA-BBBB", "Kingston_1234"},
			wantMounts: []fakeMount{{"MYUSB", neighbor}},
		},
		{
			name:       "neighbor found by serial",
			neighbors:  []string{neighbor},
			ids:        []string{"CCCC", "Kingston-1234"},
			wantMounts: []fakeMount{{"MYUSB", neighbor}},
		},
		{
			name:       "already mounted",
			mounts:     []fakeMount{{"MYUSB", neighbor}},
			ids:        []string{"AAAA-BBBB"},
			wantMounts: []fakeMount{{"MYUSB", neighbor}},
		},
		{
			name:      "no neighbor",
			neighbors: []string{"udisks://other"},
			ids:       []string{"AAAA-BBBB"},
			wantErr:   "no neighbor found",
		},
		{
			name:       "label used by another storage",
			mounts:     []fakeMount{{"MYUSB", "udisks://other"}},
			neighbors:  []string{neighbor},
			ids:        []string{"AAAA-BBBB"},
			wantErr:    "Mount point busy",
			wantMounts: []fakeMount{{"MYUSB", "udisks://other"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeMPD()
			f.mounts = tt.mounts
			f.neighbors = tt.neighbors
			client := f.start(t)

			err := client.Mount(tt.ids, "MYUSB")
			if tt.wantErr == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("error = %v, want %q", err, tt.wantErr)
			}
			if !reflect.DeepEqual(f.mounts, tt.wantMounts) {
				t.Errorf("mounts = %v, want %v", f.mounts, tt.wantMounts)
			}
		})
	}
}

func TestMountAlreadyMountedSkipsNeighbors(t *testing.T) {
	f := newFakeMPD()
	f.mounts = []fakeMount{{"MYUSB", "udisks://by-uuid-AAAA"}}
	client := f.start(t)

	if err := client.Mount([]string{"AAAA"}, "MYUSB"); err != nil {
		t.Fatal(err)
	}
	// At boot the udisks neighbor may not be listed yet
	assertCommands(t, f, "listmounts")
}

func TestUnmount(t *testing.T) {
	f := newFakeMPD()
	f.mounts = []fakeMount{{"MYUSB", "udisks://x"}}
	client := f.start(t)

	if err := client.Unmount("MYUSB"); err != nil {
		t.Fatal(err)
	}
	if len(f.mounts) != 0 {
		t.Errorf("mounts = %v, want none", f.mounts)
	}
	// Already unmounted, by an eject from the API before the device is removed
	if err := client.Unmount("MYUSB"); err != nil {
		t.Errorf("unmounting an unknown label = %v, want nil", err)
	}
	assertCommands(t, f, "listmounts", "unmount MYUSB", "listmounts")
}

func TestUSBMounts(t *testing.T) {
	f := newFakeMPD()
	f.mounts = []fakeMount{
		{"", "/var/lib/mpd/music"},
		{"MYUSB", "udisks://Kingston-by-uuid-AAAA"},
		{"NAS", "nfs://nas/music"},
		{"OTHER", "udisks://by-uuid-BBBB"},
	}
	client := f.start(t)

	got, err := client.USBMounts()
	if err != nil {
		t.Fatal(err)
	}
	want := []Mount{
		{Name: "MYUSB", Storage: "udisks://Kingston-by-uuid-AAAA"},
		{Name: "OTHER", Storage: "udisks://by-uuid-BBBB"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("USBMounts() = %v, want %v", got, want)
	}
}

func TestUSBMountsWithoutStorage(t *testing.T) {
	f := newFakeMPD()
	f.noStorage = true
	client := f.start(t)

	if got, err := client.USBMounts(); err != nil || got != nil {
		t.Errorf("USBMounts() = %v, %v, want no mount and no error", got, err)
	}
}

func TestClearStaleMounts(t *testing.T) {
	f := newFakeMPD()
	f.mounts = []fakeMount{
		{"", "/var/lib/mpd/music"},
		{"PLUGGED", "udisks://Kingston-by-uuid-AAAA"},
		{"GONE", "udisks://Sandisk-by-uuid-BBBB"},
		{"NAS", "nfs://nas/music"},
	}
	client := f.start(t)

	if err := client.ClearStaleMounts([]string{"AAAA", "Samsung_SSD"}); err != nil {
		t.Fatal(err)
	}
	want := []fakeMount{
		{"", "/var/lib/mpd/music"},
		{"PLUGGED", "udisks://Kingston-by-uuid-AAAA"},
		{"NAS", "nfs://nas/music"},
	}
	if !reflect.DeepEqual(f.mounts, want) {
		t.Errorf("mounts = %v, want %v", f.mounts, want)
	}
}

func TestClearStaleMountsNothingPlugged(t *testing.T) {
	f := newFakeMPD()
	f.mounts = []fakeMount{{"GONE", "udisks://by-uuid-BBBB"}}
	client := f.start(t)

	if err := client.ClearStaleMounts(nil); err != nil {
		t.Fatal(err)
	}
	if len(f.mounts) != 0 {
		t.Errorf("mounts = %v, want none", f.mounts)
	}
}

func TestUpdateDB(t *testing.T) {
	f := newFakeMPD()
	client := f.start(t)

	if err := client.UpdateDB("MYUSB"); err != nil {
		t.Fatal(err)
	}
	assertCommands(t, f, "update MYUSB")
}

func TestContainsAny(t *testing.T) {
	tests := []struct {
		s    string
		subs []string
		want bool
	}{
		{"udisks://by-uuid-AAAA", []string{"BBBB", "AAAA"}, true},
		{"udisks://by-uuid-AAAA", []string{"BBBB"}, false},
		{"udisks://by-uuid-AAAA", nil, false},
		{"udisks://by-uuid-AAAA", []string{""}, false},
	}
	for _, tt := range tests {
		if got := containsAny(tt.s, tt.subs); got != tt.want {
			t.Errorf("containsAny(%q, %q) = %v, want %v", tt.s, tt.subs, got, tt.want)
		}
	}
}

func TestStop(t *testing.T) {
	f := newFakeMPD()
	f.queue = []string{"cdda:///1", "usb/a.flac"}
	f.current = 1
	client := f.start(t)

	if err := client.Stop(); err != nil {
		t.Fatal(err)
	}
	assertCommands(t, f, "stop")
	assertQueue(t, f, "cdda:///1", "usb/a.flac")
}

func TestTransport(t *testing.T) {
	tests := []struct {
		action func(*ReconnectingMPDClient) error
		want   string
	}{
		{(*ReconnectingMPDClient).Play, "play"},
		{(*ReconnectingMPDClient).Pause, "pause 1"},
		{(*ReconnectingMPDClient).Next, "next"},
		{(*ReconnectingMPDClient).Previous, "previous"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			f := newFakeMPD()
			f.queue = []string{"usb/a.flac", "usb/b.flac"}
			f.current = 0
			client := f.start(t)

			if err := tt.action(client); err != nil {
				t.Fatal(err)
			}
			assertCommands(t, f, tt.want)
			assertQueue(t, f, "usb/a.flac", "usb/b.flac")
		})
	}
}

func TestNextWhileStopped(t *testing.T) {
	if err := newFakeMPD().start(t).Next(); !errors.Is(err, ErrMPD) {
		t.Errorf("Next() error = %v, want ErrMPD", err)
	}
}
