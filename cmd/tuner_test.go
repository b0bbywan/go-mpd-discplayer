package cmd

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
	"github.com/b0bbywan/go-mpd-discplayer/state"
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
				player: &Player{},
				handlers: []Handler{
					recordingHandler(detect.DeviceDisc, &calls, nil),
					recordingHandler(detect.DeviceUSB, &calls, nil),
				},
			}
			tu.dispatch(detect.DeviceEvent{Type: tt.event, Device: fakeDevice{tt.kind}})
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
		player:   &Player{},
		handlers: []Handler{recordingHandler(detect.DeviceUSB, &calls, errors.New("boom"))},
	}
	// The error is logged, the dispatcher keeps going
	tu.dispatch(detect.DeviceEvent{Type: detect.DeviceAdded, Device: fakeDevice{detect.DeviceUSB}})
	tu.dispatch(detect.DeviceEvent{Type: detect.DeviceRemoved, Device: fakeDevice{detect.DeviceUSB}})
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
	tu := &Tuner{
		ctx:      context.Background(),
		player:   &Player{},
		handlers: []Handler{recordingHandler(detect.DeviceUSB, &calls, nil)},
	}
	events := make(chan detect.DeviceEvent, 2)
	events <- detect.DeviceEvent{Type: detect.DevicePresent, Device: fakeDevice{detect.DeviceUSB}}
	events <- detect.DeviceEvent{Type: detect.DeviceRemoved, Device: fakeDevice{detect.DeviceUSB}}
	close(events)

	runUntilDone(t, tu, events)
	if want := []string{"usb:present", "usb:remove"}; !reflect.DeepEqual(calls, want) {
		t.Errorf("calls = %v, want %v", calls, want)
	}
}

func TestRunStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	runUntilDone(t, &Tuner{ctx: ctx}, make(chan detect.DeviceEvent))
}

func TestTunerClose(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	tu := NewTuner(ctx, cancel, &Player{})
	tu.Close()
	if ctx.Err() == nil {
		t.Error("Close() should cancel the context")
	}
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
		{"PlayURL", func(p api.Player) error { return p.PlayURL("http://radio/stream") }, []string{"StartPlayback http://radio/stream"}, false},
		{"Stop", func(p api.Player) error { return p.Stop() }, []string{"Stop"}, false},
		// The mounts come from the state, MPD is not asked for them
		{"Mounts", func(p api.Player) error { _, err := p.Mounts(); return err }, nil, false},
		{"Status", func(p api.Player) error { _, err := p.Status(); return err }, []string{"Playback MYUSB"}, false},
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
			tu.store.Update(func(st state.State) state.State {
				st.Mounts = []mpdplayer.Mount{{Name: "MYUSB", Storage: "udisks://x"}}
				return st
			})
			err := tt.action(tu)
			if (err != nil) != tt.wantErr {
				t.Errorf("error = %v, wantErr %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(client.calls, tt.want) {
				t.Errorf("client calls = %v, want %v", client.calls, tt.want)
			}
		})
	}
}

func TestTunerUnknownMountError(t *testing.T) {
	tu := newTestTuner(&fakeClient{}, &fakeMounter{})
	if err := tu.StopMount("MYUSB"); !errors.Is(err, mpdplayer.ErrUnknownMount) {
		t.Errorf("StopMount() = %v, want ErrUnknownMount", err)
	}
}

func TestRefreshMounts(t *testing.T) {
	usb := []mpdplayer.Mount{{Name: "MYUSB", Storage: "udisks://x"}}
	client := &fakeClient{mounts: usb}
	tu := newTestTuner(client, &fakeMounter{relPath: "MYUSB"})

	if err := callHandler(t, tu, detect.DeviceUSB, detect.DeviceAdded); err != nil {
		t.Fatal(err)
	}
	if got := tu.State().Mounts; !reflect.DeepEqual(got, usb) {
		t.Errorf("state mounts = %v, want %v", got, usb)
	}

	// MPD unreachable: the state keeps the previous list
	client.mounts = nil
	client.fail = map[string]bool{"USBMounts": true}
	tu.refreshMounts()
	if got := tu.State().Mounts; !reflect.DeepEqual(got, usb) {
		t.Errorf("state mounts after a failed refresh = %v, want %v", got, usb)
	}

	client.fail = nil
	tu.refreshMounts()
	if got := tu.State().Mounts; got != nil {
		t.Errorf("state mounts after unmount = %v, want none", got)
	}
}
