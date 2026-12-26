package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jochenvg/go-udev"

	"github.com/b0bbywan/go-disc-cuer/cue"
	"github.com/b0bbywan/go-disc-cuer/types"

	"github.com/b0bbywan/go-mpd-discplayer/hwcontrol/detect"
	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
)

var errFake = errors.New("fake error")

// fakeClient records the MPD operations, as "name arg". Operations listed in
// fail return errFake.
type fakeClient struct {
	calls    []string
	fail     map[string]bool
	mounts   []mpdplayer.Mount
	playback mpdplayer.Playback
	queued   mpdplayer.QueuedDisc
	// folders and foldersErr are what GetFolders returns
	folders    mpdplayer.Folders
	foldersErr error
	// reading, when set, is told of each read of the playback, which then
	// waits until it is closed
	reading chan<- struct{}
	release <-chan struct{}
}

func (c *fakeClient) record(name, arg string) error {
	call := name
	if arg != "" {
		call += " " + arg
	}
	c.calls = append(c.calls, call)
	if c.fail[name] {
		return errFake
	}
	return nil
}

func (c *fakeClient) StartDiscPlayback(ctx context.Context, device, cuePath string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return c.record("StartDiscPlayback", strings.TrimSpace(device+" "+cuePath))
}
func (c *fakeClient) StartUSBPlayback(_ context.Context, label string) error {
	return c.record("StartUSBPlayback", label)
}
func (c *fakeClient) StartPlayback(uri string) error { return c.record("StartPlayback", uri) }
func (c *fakeClient) StartPlaylistEntry(name string, pos int) error {
	return c.record("StartPlaylistEntry", fmt.Sprintf("%s %d", name, pos))
}
func (c *fakeClient) Play() error     { return c.record("Play", "") }
func (c *fakeClient) Pause() error    { return c.record("Pause", "") }
func (c *fakeClient) Next() error     { return c.record("Next", "") }
func (c *fakeClient) Previous() error { return c.record("Previous", "") }
func (c *fakeClient) Stop() error     { return c.record("Stop", "") }
func (c *fakeClient) StopIfPlaying(prefixes ...string) error {
	return c.record("StopIfPlaying", strings.Join(prefixes, " "))
}
func (c *fakeClient) StopAndRemove(prefixes ...string) error {
	return c.record("StopAndRemove", strings.Join(prefixes, " "))
}
func (c *fakeClient) DiscPrefixes() []string { return []string{"cdda://", ".disc-cuer/"} }
func (c *fakeClient) CueURIs(cuePath string) []string {
	return []string{".disc-cuer" + strings.TrimPrefix(cuePath, "/cache"), cuePath}
}
func (c *fakeClient) Unmount(label string) error { return c.record("Unmount", label) }
func (c *fakeClient) UpdateDB(uri string) error  { return c.record("UpdateDB", uri) }
func (c *fakeClient) Disconnect()                { _ = c.record("Disconnect", "") }

func (c *fakeClient) USBMounts() ([]mpdplayer.Mount, error) {
	return c.mounts, c.record("USBMounts", "")
}

func (c *fakeClient) Status() (mpdplayer.Status, error) {
	return mpdplayer.Status{Playback: c.playback, Mounts: c.mounts}, c.record("Status", "")
}

func (c *fakeClient) QueuedDisc() (mpdplayer.QueuedDisc, error) {
	return c.queued, c.record("QueuedDisc", "")
}

func (c *fakeClient) SongCover(uri string) ([]byte, error) {
	return []byte("image"), c.record("SongCover", uri)
}

func (c *fakeClient) GetFolders(mpdplayer.Folders) (mpdplayer.Folders, error) {
	_ = c.record("GetFolders", "")
	return c.folders, c.foldersErr
}

// Watch returns at once, the tests calling the watch themselves.
func (c *fakeClient) Watch(context.Context, mpdplayer.Watch) {}

// Playback records the names of the mounts it is given.
func (c *fakeClient) Playback(mounts []mpdplayer.Mount) (mpdplayer.Playback, error) {
	names := make([]string, len(mounts))
	for i, m := range mounts {
		names[i] = m.Name
	}
	if c.reading != nil {
		c.reading <- struct{}{}
		<-c.release
	}
	return c.playback, c.record("Playback", strings.Join(names, " "))
}

// fakeCuer resolves every disc to res, or fails with err, calling onResolve
// first when set. Its cache, under cacheDir or else /cache, holds the sheet
// of info, or none with cachedErr. It records the calls reading a drive or
// the sheets.
type fakeCuer struct {
	res       *cue.Result
	err       error
	onResolve func()
	info      *types.DiscInfo
	cachedErr error
	cacheDir  string
	calls     []string
}

func (c *fakeCuer) Resolve(_ context.Context, opts cue.Options) (*cue.Result, error) {
	c.calls = append(c.calls, "Resolve "+opts.Device)
	if c.onResolve != nil {
		c.onResolve()
	}
	return c.res, c.err
}

func (c *fakeCuer) Cached(id string) (*types.DiscInfo, error) {
	c.calls = append(c.calls, "Cached "+id)
	return c.info, c.cachedErr
}

func (c *fakeCuer) CuePath(id string) string {
	return filepath.Join(c.cache(), id, "playlist.cue")
}

func (c *fakeCuer) CoverPath(id string) string {
	return filepath.Join(c.cache(), id, "cover.jpg")
}

func (c *fakeCuer) cache() string {
	if c.cacheDir == "" {
		return "/cache"
	}
	return c.cacheDir
}

type fakeMounter struct {
	relPath string
	err     error
	calls   []string
}

func (m *fakeMounter) Mount(context.Context, *udev.Device) (string, error) {
	m.calls = append(m.calls, "Mount")
	return m.relPath, m.err
}

func (m *fakeMounter) Unmount(*udev.Device) (string, error) {
	m.calls = append(m.calls, "Unmount")
	return m.relPath, m.err
}

func newTestPlayer(client *fakeClient, mounter *fakeMounter) *Player {
	return &Player{
		Client:     client,
		Mounter:    mounter,
		newCuer:    func(string) cueResolver { return nil },
		newMounter: func(string) (deviceMounter, error) { return mounter, nil },
	}
}

// newTestTuner is a tuner MPD has already answered.
func newTestTuner(client *fakeClient, mounter *fakeMounter) *Tuner {
	tu := NewTuner(context.Background(), func() {}, newTestPlayer(client, mounter))
	close(tu.ready)
	return tu
}

// callHandler runs the callback of the handler of kind for event.
func callHandler(t *testing.T, tu *Tuner, kind detect.DeviceKind, event detect.EventType) error {
	t.Helper()
	dev := fakeDevice{kind}
	for _, h := range tu.handlers {
		if !h.Handles(kind) {
			continue
		}
		switch event {
		case detect.DeviceAdded:
			return h.OnAdd(tu.ctx, dev)
		case detect.DeviceRemoved:
			return h.OnRemove(tu.ctx, dev)
		case detect.DevicePresent:
			return h.OnPresent(tu.ctx, dev)
		}
	}
	t.Fatalf("no %s handler", kind)
	return nil
}

func TestDeviceHandlers(t *testing.T) {
	tests := []struct {
		kind        detect.DeviceKind
		event       detect.EventType
		mountErr    error
		fail        string
		wantMounter []string
		wantClient  []string
		wantErr     bool
	}{
		// Disc: the speed cannot be set on the fake device, which is only logged
		{kind: detect.DeviceDisc, event: detect.DeviceAdded, wantClient: []string{"StartDiscPlayback /dev/fake-disc"}},
		{kind: detect.DeviceDisc, event: detect.DeviceAdded, fail: "StartDiscPlayback", wantClient: []string{"StartDiscPlayback /dev/fake-disc"}, wantErr: true},
		{kind: detect.DeviceDisc, event: detect.DeviceRemoved, wantClient: []string{"StopAndRemove cdda:// .disc-cuer/"}},
		// Kept once MPD tells no disc is playing, without starting playback
		{kind: detect.DeviceDisc, event: detect.DevicePresent, wantClient: []string{"Playback"}},

		// The mounts of the state are refreshed after each mount and unmount
		{kind: detect.DeviceUSB, event: detect.DeviceAdded, wantMounter: []string{"Mount"}, wantClient: []string{"USBMounts", "StartUSBPlayback KEY"}},
		{kind: detect.DeviceUSB, event: detect.DeviceAdded, mountErr: errFake, wantMounter: []string{"Mount"}, wantErr: true},
		{kind: detect.DeviceUSB, event: detect.DeviceAdded, fail: "StartUSBPlayback", wantMounter: []string{"Mount"}, wantClient: []string{"USBMounts", "StartUSBPlayback KEY"}, wantErr: true},
		{kind: detect.DeviceUSB, event: detect.DeviceRemoved, wantMounter: []string{"Unmount"}, wantClient: []string{"USBMounts", "StopAndRemove KEY/"}},
		{kind: detect.DeviceUSB, event: detect.DeviceRemoved, mountErr: errFake, wantMounter: []string{"Unmount"}, wantClient: []string{"USBMounts"}, wantErr: true},
		{kind: detect.DeviceUSB, event: detect.DevicePresent, wantMounter: []string{"Mount"}, wantClient: []string{"USBMounts", "UpdateDB KEY"}},
		{kind: detect.DeviceUSB, event: detect.DevicePresent, mountErr: errFake, wantMounter: []string{"Mount"}, wantErr: true},
		{kind: detect.DeviceUSB, event: detect.DevicePresent, fail: "UpdateDB", wantMounter: []string{"Mount"}, wantClient: []string{"USBMounts", "UpdateDB KEY"}, wantErr: true},
	}
	for _, tt := range tests {
		name := fmt.Sprintf("%s_%s_mountErr=%v_fail=%s", tt.kind, tt.event, tt.mountErr != nil, tt.fail)
		t.Run(name, func(t *testing.T) {
			client := &fakeClient{fail: map[string]bool{tt.fail: true}}
			mounter := &fakeMounter{relPath: "KEY", err: tt.mountErr}
			tu := newTestTuner(client, mounter)

			err := callHandler(t, tu, tt.kind, tt.event)
			if (err != nil) != tt.wantErr {
				t.Errorf("error = %v, wantErr %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(mounter.calls, tt.wantMounter) {
				t.Errorf("mounter calls = %v, want %v", mounter.calls, tt.wantMounter)
			}
			if !reflect.DeepEqual(client.calls, tt.wantClient) {
				t.Errorf("client calls = %v, want %v", client.calls, tt.wantClient)
			}
		})
	}
}

func TestPlayerActions(t *testing.T) {
	notADrive := filepath.Join(t.TempDir(), "sr0")
	run := func(a Action) func(p *Player) error {
		return func(p *Player) error { return p.ExecuteAction(context.Background(), io.Discard, a) }
	}
	tests := []struct {
		name    string
		action  func(p *Player) error
		want    []string
		wantErr bool
	}{
		{"PlayDisc", func(p *Player) error { return p.PlayDisc(context.Background(), "/dev/sr1") }, []string{"StartDiscPlayback /dev/sr1"}, false},
		{"PlayStream", func(p *Player) error { return p.PlayStream("http://radio/stream") }, []string{"StartPlayback http://radio/stream"}, false},
		{"Stop", func(p *Player) error { return p.Stop() }, []string{"Stop"}, false},
		{"StopDisc", func(p *Player) error { return p.StopDisc() }, []string{"StopIfPlaying cdda:// .disc-cuer/"}, false},
		{"ClearDisc", func(p *Player) error { return p.ClearDisc() }, []string{"StopAndRemove cdda:// .disc-cuer/"}, false},
		// Playback is stopped before ejecting, even when the eject fails
		{"EjectDisc", func(p *Player) error { return p.EjectDisc(notADrive) }, []string{"StopAndRemove cdda:// .disc-cuer/"}, true},
		// The mounts are left to the caller to check
		{"PlayMount", func(p *Player) error { return p.PlayMount(context.Background(), "MYUSB") }, []string{"StartUSBPlayback MYUSB"}, false},
		{"StopMount", func(p *Player) error { return p.StopMount("MYUSB") }, []string{"StopIfPlaying MYUSB/"}, false},
		{"ClearMount", func(p *Player) error { return p.ClearMount("MYUSB") }, []string{"StopAndRemove MYUSB/"}, false},
		{"EjectMount", func(p *Player) error { return p.EjectMount("MYUSB") }, []string{"StopAndRemove MYUSB/", "Unmount MYUSB"}, false},
		{"CheckMount", func(p *Player) error { return p.CheckMount("MYUSB") }, []string{"USBMounts"}, false},
		{"ExecuteAction disc play", run(Action{Name: ActionDiscPlay, Device: "/dev/sr1"}), []string{"GetFolders", "StartDiscPlayback /dev/sr1"}, false},
		{"ExecuteAction disc stop", run(Action{Name: ActionDiscStop}), []string{"StopIfPlaying cdda:// .disc-cuer/"}, false},
		{"ExecuteAction disc clear", run(Action{Name: ActionDiscClear}), []string{"StopAndRemove cdda:// .disc-cuer/"}, false},
		{"ExecuteAction disc eject", run(Action{Name: ActionDiscEject, Device: notADrive}), []string{"StopAndRemove cdda:// .disc-cuer/"}, true},
		{"ExecuteAction mount list", run(Action{Name: ActionMountList}), []string{"USBMounts"}, false},
		{"ExecuteAction mount play", run(Action{Name: ActionMountPlay, Mount: "MYUSB"}), []string{"USBMounts", "StartUSBPlayback MYUSB"}, false},
		{"ExecuteAction mount stop", run(Action{Name: ActionMountStop, Mount: "MYUSB"}), []string{"USBMounts", "StopIfPlaying MYUSB/"}, false},
		{"ExecuteAction mount clear", run(Action{Name: ActionMountClear, Mount: "MYUSB"}), []string{"USBMounts", "StopAndRemove MYUSB/"}, false},
		{"ExecuteAction mount eject", run(Action{Name: ActionMountEject, Mount: "MYUSB"}), []string{"USBMounts", "StopAndRemove MYUSB/", "Unmount MYUSB"}, false},
		// An unknown mount is rejected before touching the player
		{"ExecuteAction mount play unknown", run(Action{Name: ActionMountPlay, Mount: "NAS"}), []string{"USBMounts"}, true},
		{"ExecuteAction mount stop unknown", run(Action{Name: ActionMountStop, Mount: "NAS"}), []string{"USBMounts"}, true},
		{"ExecuteAction mount clear unknown", run(Action{Name: ActionMountClear, Mount: "NAS"}), []string{"USBMounts"}, true},
		{"ExecuteAction mount eject unknown", run(Action{Name: ActionMountEject, Mount: "MYUSB2"}), []string{"USBMounts"}, true},
		{"ExecuteAction stream play", run(Action{Name: ActionStreamPlay, URL: "http://radio/stream"}), []string{"StartPlayback http://radio/stream"}, false},
		{"ExecuteAction play", run(Action{Name: ActionPlay}), []string{"Play"}, false},
		{"ExecuteAction pause", run(Action{Name: ActionPause}), []string{"Pause"}, false},
		{"ExecuteAction next", run(Action{Name: ActionNext}), []string{"Next"}, false},
		{"ExecuteAction previous", run(Action{Name: ActionPrevious}), []string{"Previous"}, false},
		{"ExecuteAction stop", run(Action{Name: ActionStop}), []string{"Stop"}, false},
		{"ExecuteAction status", run(Action{Name: ActionStatus}), []string{"Status"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &fakeClient{mounts: []mpdplayer.Mount{{Name: "MYUSB", Storage: "udisks://x"}}}
			err := tt.action(newTestPlayer(client, &fakeMounter{}))
			if (err != nil) != tt.wantErr {
				t.Errorf("error = %v, wantErr %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(client.calls, tt.want) {
				t.Errorf("client calls = %v, want %v", client.calls, tt.want)
			}
		})
	}
}

func TestPlayDiscResolvesCue(t *testing.T) {
	tests := []struct {
		name string
		cuer cueResolver
		want []string
	}{
		{"resolved", &fakeCuer{res: &cue.Result{CuePath: "/cache/x/playlist.cue"}}, []string{"StartDiscPlayback /dev/sr1 /cache/x/playlist.cue"}},
		// Without a CUE sheet the tracks are played without metadata
		{"resolve error", &fakeCuer{err: errFake}, []string{"StartDiscPlayback /dev/sr1"}},
		// An HTTP timeout is not the end of the context
		{"resolve timeout", &fakeCuer{err: context.DeadlineExceeded}, []string{"StartDiscPlayback /dev/sr1"}},
		{"no cuer", nil, []string{"StartDiscPlayback /dev/sr1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &fakeClient{}
			p := newTestPlayer(client, &fakeMounter{})
			p.Cuer = tt.cuer
			if err := p.PlayDisc(context.Background(), "/dev/sr1"); err != nil {
				t.Fatalf("PlayDisc() error = %v", err)
			}
			if !reflect.DeepEqual(client.calls, tt.want) {
				t.Errorf("client calls = %v, want %v", client.calls, tt.want)
			}
		})
	}
}

func TestPlayerPlayDiscCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	client := &fakeClient{}
	p := newTestPlayer(client, &fakeMounter{})
	p.Cuer = &fakeCuer{err: context.Canceled}
	if err := p.PlayDisc(ctx, "/dev/sr1"); !errors.Is(err, context.Canceled) {
		t.Errorf("PlayDisc() error = %v, want context.Canceled", err)
	}
	if len(client.calls) != 0 {
		t.Errorf("client calls = %v, want none", client.calls)
	}
}

func TestUnknownMountError(t *testing.T) {
	p := newTestPlayer(&fakeClient{}, &fakeMounter{})
	if err := p.CheckMount("MYUSB"); !errors.Is(err, mpdplayer.ErrUnknownMount) {
		t.Errorf("CheckMount() = %v, want ErrUnknownMount", err)
	}
}

func TestPrintMounts(t *testing.T) {
	client := &fakeClient{mounts: []mpdplayer.Mount{
		{Name: "MYUSB", Storage: "udisks://a"},
		{Name: "OTHER", Storage: "udisks://b"},
	}}
	var out strings.Builder
	if err := newTestPlayer(client, &fakeMounter{}).ExecuteAction(context.Background(), &out, Action{Name: ActionMountList}); err != nil {
		t.Fatal(err)
	}
	if want := "MYUSB\tudisks://a\nOTHER\tudisks://b\n"; out.String() != want {
		t.Errorf("output = %q, want %q", out.String(), want)
	}
}

func ptr(f float64) *float64 { return &f }

func TestPrintStatus(t *testing.T) {
	usb := []mpdplayer.Mount{{Name: "MUSIC", Storage: "udisks://a"}}
	tests := []struct {
		name     string
		playback mpdplayer.Playback
		mounts   []mpdplayer.Mount
		want     string
	}{
		{"disc", mpdplayer.Playback{State: "play", Source: mpdplayer.SourceDisc,
			Title: "Bruxelles", Artist: "Benabar", Album: "Reprise des negociations",
			Position: 4, Length: 12, Elapsed: ptr(102.3), Duration: ptr(224)}, usb,
			"state: play\nsource: disc\ntitle: Bruxelles\nartist: Benabar\nalbum: Reprise des negociations\n" +
				"position: 4\nlength: 12\nelapsed: 102.3\nduration: 224\nmounts: MUSIC\tudisks://a\n"},
		{"mount", mpdplayer.Playback{State: "pause", Source: mpdplayer.SourceMount, Mount: "MUSIC",
			Position: 1, Length: 1, Elapsed: ptr(0)}, usb,
			"state: pause\nsource: mount\nmount: MUSIC\nposition: 1\nlength: 1\nelapsed: 0\nmounts: MUSIC\tudisks://a\n"},
		{"stream", mpdplayer.Playback{State: "play", Source: mpdplayer.SourceStream, URL: "https://radio/live",
			Title: "Live", Name: "Radio", Position: 1, Length: 1, Elapsed: ptr(12)}, nil,
			"state: play\nsource: stream\ntitle: Live\nname: Radio\nurl: https://radio/live\nposition: 1\nlength: 1\nelapsed: 12\n"},
		{"stopped", mpdplayer.Playback{State: "stop"}, nil, "state: stop\nlength: 0\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &fakeClient{playback: tt.playback, mounts: tt.mounts}
			var out strings.Builder
			if err := newTestPlayer(client, &fakeMounter{}).ExecuteAction(context.Background(), &out, Action{Name: ActionStatus}); err != nil {
				t.Fatal(err)
			}
			if out.String() != tt.want {
				t.Errorf("output =\n%s\nwant\n%s", out.String(), tt.want)
			}
		})
	}
}
