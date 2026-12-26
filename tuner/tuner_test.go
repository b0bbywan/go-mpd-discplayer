package tuner

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/b0bbywan/go-mpd-discplayer/api"
	"github.com/b0bbywan/go-mpd-discplayer/hwcontrol/detect"
	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
	"github.com/b0bbywan/go-mpd-discplayer/player"
	"github.com/b0bbywan/go-mpd-discplayer/state"
	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

func TestDispatch(t *testing.T) {
	tests := []struct {
		event detect.EventType
		kind  detect.DeviceKind
		want  []string
	}{
		{detect.DeviceAdded, detect.DeviceDisc, []string{"disc:add"}},
		{detect.DeviceRemoved, detect.DeviceDisc, []string{"disc:remove"}},
		{detect.DeviceAdded, detect.DeviceUSB, []string{"usb:add"}},
		{detect.DeviceRemoved, detect.DeviceUSB, []string{"usb:remove"}},
		{detect.DevicePresent, detect.DeviceUSB, []string{"usb:present"}},
		{detect.InvalidEvent, detect.DeviceUSB, nil},
	}
	for _, tt := range tests {
		t.Run(string(tt.event)+"_"+string(tt.kind), func(t *testing.T) {
			var calls []string
			tu := &Tuner{
				ctx:    context.Background(),
				player: player.New(player.Config{}),
				handlers: []handler{
					recordingHandler(detect.DeviceDisc, &calls, nil),
					recordingHandler(detect.DeviceUSB, &calls, nil),
				},
			}
			tu.dispatch(context.Background(), detect.DeviceEvent{Type: tt.event, Device: fakeDevice{tt.kind}})
			if !reflect.DeepEqual(calls, tt.want) {
				t.Errorf("calls = %v, want %v", calls, tt.want)
			}
		})
	}
}

func TestDispatchHandlerError(t *testing.T) {
	var calls []string
	tu := &Tuner{
		ctx:      context.Background(),
		player:   player.New(player.Config{}),
		handlers: []handler{recordingHandler(detect.DeviceUSB, &calls, errors.New("boom"))},
	}
	// The error is logged, the dispatcher keeps going
	tu.dispatch(context.Background(), detect.DeviceEvent{Type: detect.DeviceAdded, Device: fakeDevice{detect.DeviceUSB}})
	tu.dispatch(context.Background(), detect.DeviceEvent{Type: detect.DeviceRemoved, Device: fakeDevice{detect.DeviceUSB}})
	if want := []string{"usb:add", "usb:remove"}; !reflect.DeepEqual(calls, want) {
		t.Errorf("calls = %v, want %v", calls, want)
	}
}

func runUntilDone(t *testing.T, tu *Tuner, events <-chan detect.DeviceEvent) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		tu.run(events)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("run() did not return")
	}
}

func TestRunDispatchesUntilEventsClosed(t *testing.T) {
	var calls []string
	ready := make(chan struct{})
	close(ready)
	tu := &Tuner{
		ctx:    context.Background(),
		player: player.New(player.Config{}),
		ready:  ready,
		handlers: []handler{
			recordingHandler(detect.DeviceDisc, &calls, nil),
			recordingHandler(detect.DeviceUSB, &calls, nil),
		},
	}
	events := make(chan detect.DeviceEvent, 2)
	events <- detect.DeviceEvent{Type: detect.DevicePresent, Device: fakeDevice{detect.DeviceUSB}}
	events <- detect.DeviceEvent{Type: detect.DeviceAdded, Device: fakeDevice{detect.DeviceDisc}}
	close(events)

	runUntilDone(t, tu, events)
	if want := []string{"usb:present", "disc:add"}; !reflect.DeepEqual(calls, want) {
		t.Errorf("calls = %v, want %v", calls, want)
	}
}

func TestRunStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	runUntilDone(t, &Tuner{ctx: ctx}, make(chan detect.DeviceEvent))
}

func TestTunerClose(t *testing.T) {
	tu := newTestTuner(&fakeClient{}, &fakeMounter{})
	tu.Start(make(chan detect.DeviceEvent))
	tu.Close() // must not wait for the end of the events
}

func TestTunerActions(t *testing.T) {
	notADrive := filepath.Join(t.TempDir(), "sr0")
	tests := []struct {
		name    string
		action  func(api.Player) error
		want    []string
		wantErr bool
	}{
		{"PlayDisc", func(p api.Player) error { return p.PlayDisc("/dev/sr1") }, []string{"StartDiscPlayback /dev/sr1"}, false},
		{"StopDisc", func(p api.Player) error { return p.StopDisc() }, []string{"StopIfPlaying cdda:// .disc-cuer/"}, false},
		{"ClearDisc", func(p api.Player) error { return p.ClearDisc() }, []string{"StopAndRemove cdda:// .disc-cuer/"}, false},
		{"EjectDisc", func(p api.Player) error { return p.EjectDisc(notADrive) }, []string{"StopAndRemove cdda:// .disc-cuer/"}, true},
		{"PlayStream", func(p api.Player) error { return p.PlayStream(webradios.Webradio{URL: "http://radio/stream"}) }, []string{"StartPlayback http://radio/stream"}, false},
		{"Play", api.Player.Play, []string{"Play"}, false},
		{"Pause", api.Player.Pause, []string{"Pause"}, false},
		{"Next", api.Player.Next, []string{"Next"}, false},
		{"Previous", api.Player.Previous, []string{"Previous"}, false},
		{"Stop", func(p api.Player) error { return p.Stop() }, []string{"Stop"}, false},
		// The mounts are checked against the state, MPD is not asked for them
		{"PlayMount", func(p api.Player) error { return p.PlayMount("MYUSB") }, []string{"StartUSBPlayback MYUSB"}, false},
		{"StopMount", func(p api.Player) error { return p.StopMount("MYUSB") }, []string{"StopIfPlaying MYUSB/"}, false},
		{"ClearMount", func(p api.Player) error { return p.ClearMount("MYUSB") }, []string{"StopAndRemove MYUSB/"}, false},
		// The state is refreshed once the mount is gone
		{"EjectMount", func(p api.Player) error { return p.EjectMount("MYUSB") }, []string{"StopAndRemove MYUSB/", "Unmount MYUSB", "USBMounts"}, false},
		{"PlayMount unknown", func(p api.Player) error { return p.PlayMount("NAS") }, nil, true},
		{"EjectMount unknown", func(p api.Player) error { return p.EjectMount("MYUSB2") }, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &fakeClient{}
			tu := newTestTuner(client, &fakeMounter{})
			tu.store.SetMounts([]mpdplayer.Mount{{Name: "MYUSB", Storage: "udisks://x"}})
			tu.store.SetPlayback(&mpdplayer.Playback{State: "stop"})
			err := tt.action(tu)
			if (err != nil) != tt.wantErr {
				t.Errorf("error = %v, wantErr %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(client.Calls, tt.want) {
				t.Errorf("client calls = %v, want %v", client.Calls, tt.want)
			}
		})
	}
}

func TestTunerUnknownMountError(t *testing.T) {
	tu := newTestTuner(&fakeClient{}, &fakeMounter{})
	// The mounts are not known before the first connection to MPD
	if err := tu.StopMount("MYUSB"); !errors.Is(err, mpdplayer.ErrMPD) {
		t.Errorf("StopMount() before connecting = %v, want ErrMPD", err)
	}

	tu.setPlayback(&mpdplayer.Playback{State: "stop"})
	if err := tu.StopMount("MYUSB"); !errors.Is(err, mpdplayer.ErrUnknownMount) {
		t.Errorf("StopMount() = %v, want ErrUnknownMount", err)
	}
}

func TestRefreshMounts(t *testing.T) {
	usb := []mpdplayer.Mount{{Name: "MYUSB", Storage: "udisks://x"}}
	client := &fakeClient{Mounts: usb}
	tu := newTestTuner(client, &fakeMounter{RelPath: "MYUSB"})

	if err := callHandler(t, tu, detect.DeviceUSB, detect.DeviceAdded); err != nil {
		t.Fatal(err)
	}
	if got := tu.State().Mounts; !reflect.DeepEqual(got, usb) {
		t.Errorf("state mounts = %v, want %v", got, usb)
	}

	// MPD unreachable: the state keeps the previous list
	client.Mounts = nil
	client.Fail = map[string]bool{"USBMounts": true}
	tu.refreshMounts()
	if got := tu.State().Mounts; !reflect.DeepEqual(got, usb) {
		t.Errorf("state mounts after a failed refresh = %v, want %v", got, usb)
	}

	client.Fail = nil
	tu.refreshMounts()
	if got := tu.State().Mounts; got != nil {
		t.Errorf("state mounts after unmount = %v, want none", got)
	}
}

func TestTunerWatchesPlayback(t *testing.T) {
	usb := []mpdplayer.Mount{{Name: "MYUSB", Storage: "udisks://x"}}
	client := &fakeClient{Mounts: usb, Current: mpdplayer.Playback{State: "play", Source: mpdplayer.SourceMount, Mount: "MYUSB"}}
	tu := newTestTuner(client, &fakeMounter{})
	watch := tu.mpdWatch()

	// Nothing is known before the watch connects
	if pb := tu.State().Playback; pb != nil {
		t.Fatalf("playback before connecting = %+v, want none", pb)
	}

	// Connected: the mounts, then the playback with them
	client.Calls = nil
	watch.Connected()
	if want := []string{"USBMounts", "Playback MYUSB"}; !reflect.DeepEqual(client.Calls, want) {
		t.Errorf("client calls on connect = %v, want %v", client.Calls, want)
	}
	st := tu.State()
	if st.Playback == nil || st.Playback.State != "play" || !reflect.DeepEqual(st.Mounts, usb) {
		t.Errorf("state = %+v", st)
	}

	// PlaybackChanged: the playback only
	client.Calls = nil
	client.Current = mpdplayer.Playback{State: "pause"}
	watch.PlaybackChanged()
	if want := []string{"Playback MYUSB"}; !reflect.DeepEqual(client.Calls, want) {
		t.Errorf("client calls on change = %v, want %v", client.Calls, want)
	}
	if pb := tu.State().Playback; pb == nil || pb.State != "pause" {
		t.Errorf("playback = %+v, want pause", pb)
	}

	// Playing at 0: the song is yet to start
	elapsed := 0.0
	client.Current = mpdplayer.Playback{State: "play", Elapsed: &elapsed}
	watch.PlaybackChanged()
	if !watch.PlaybackStarting() {
		t.Error("PlaybackStarting() = false for a song yet to start")
	}
	started := 0.2
	client.Current.Elapsed = &started
	watch.PlaybackChanged()
	if watch.PlaybackStarting() {
		t.Error("PlaybackStarting() = true once the song has started")
	}

	// MountsChanged, by the CLI or mpc: the mounts, then the playback with them
	client.Calls = nil
	client.Mounts = nil
	watch.MountsChanged()
	if want := []string{"USBMounts", "Playback"}; !reflect.DeepEqual(client.Calls, want) {
		t.Errorf("client calls on mount change = %v, want %v", client.Calls, want)
	}
	if st := tu.State(); st.Mounts != nil {
		t.Errorf("mounts after the unmount = %v, want none", st.Mounts)
	}

	// A failed read leaves the playback unknown
	client.Fail = map[string]bool{"Playback": true}
	watch.PlaybackChanged()
	if pb := tu.State().Playback; pb != nil {
		t.Errorf("playback after a failed read = %+v, want none", pb)
	}

	// Disconnected: the playback is unknown until the next connection
	client.Fail = nil
	watch.Connected()
	watch.Disconnected(errFake)
	if watch.PlaybackStarting() {
		t.Error("PlaybackStarting() = true without a known playback")
	}
	if pb := tu.State().Playback; pb != nil {
		t.Errorf("playback after disconnect = %+v, want none", pb)
	}
}

// A slow read of MPD, a reconnect, must not hold the other updates of the
// state: a disc being resolved is reported at once.
func TestTunerRefreshDoesNotBlockState(t *testing.T) {
	reading, release := make(chan struct{}), make(chan struct{})
	client := &fakeClient{Reading: reading, Release: release}
	tu := newTestTuner(client, &fakeMounter{})

	done := make(chan struct{})
	go func() {
		defer close(done)
		tu.refreshPlayback()
	}()
	<-reading

	updated := make(chan struct{})
	go func() {
		defer close(updated)
		tu.store.SetDisc(&state.Disc{Device: "/dev/sr0", Status: state.Resolving})
	}()
	select {
	case <-updated:
	case <-time.After(time.Second):
		t.Fatal("the state update waited for the read of MPD")
	}
	close(release)
	<-done
	if st := tu.State(); st.Disc == nil || st.Playback == nil {
		t.Errorf("state = %+v, want the disc and the playback", st)
	}
}
