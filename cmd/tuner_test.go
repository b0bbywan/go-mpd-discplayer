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

// apiPlayer is the Player with the PlayDisc and the PlayMount of the API.
type apiPlayer struct{ *Player }

func (p apiPlayer) PlayDisc(drive string) error {
	return p.Player.PlayDisc(context.Background(), drive)
}

func (p apiPlayer) PlayMount(name string) error {
	return p.Player.PlayMount(context.Background(), name)
}

// Until the Tuner keeps a state, each of its actions is the Player one.
func TestTunerActions(t *testing.T) {
	notADrive := filepath.Join(t.TempDir(), "sr0")
	actions := map[string]func(api.Player) error{
		"PlayDisc":   func(p api.Player) error { return p.PlayDisc("/dev/sr1") },
		"StopDisc":   func(p api.Player) error { return p.StopDisc() },
		"ClearDisc":  func(p api.Player) error { return p.ClearDisc() },
		"EjectDisc":  func(p api.Player) error { return p.EjectDisc(notADrive) },
		"Mounts":     func(p api.Player) error { _, err := p.Mounts(); return err },
		"PlayMount":  func(p api.Player) error { return p.PlayMount("MYUSB") },
		"StopMount":  func(p api.Player) error { return p.StopMount("MYUSB") },
		"ClearMount": func(p api.Player) error { return p.ClearMount("MYUSB") },
		"EjectMount": func(p api.Player) error { return p.EjectMount("MYUSB") },
		"PlayURL":    func(p api.Player) error { return p.PlayURL("http://radio/stream") },
		"Stop":       func(p api.Player) error { return p.Stop() },
		"Status":     func(p api.Player) error { _, err := p.Status(); return err },
	}
	mounts := []mpdplayer.Mount{{Name: "MYUSB", Storage: "udisks://x"}}
	for name, action := range actions {
		t.Run(name, func(t *testing.T) {
			viaPlayer := &fakeClient{mounts: mounts}
			viaTuner := &fakeClient{mounts: mounts}
			wantErr := action(apiPlayer{newTestPlayer(viaPlayer, &fakeMounter{})})
			err := action(newTestTuner(viaTuner, &fakeMounter{}))
			if (err != nil) != (wantErr != nil) {
				t.Errorf("error = %v, Player error = %v", err, wantErr)
			}
			if !reflect.DeepEqual(viaTuner.calls, viaPlayer.calls) {
				t.Errorf("client calls = %v, Player calls = %v", viaTuner.calls, viaPlayer.calls)
			}
		})
	}
}
