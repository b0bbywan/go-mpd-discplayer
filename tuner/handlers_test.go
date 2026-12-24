package tuner

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/b0bbywan/go-mpd-discplayer/hwcontrol/detect"
	"github.com/b0bbywan/go-mpd-discplayer/internal/playertest"
	"github.com/b0bbywan/go-mpd-discplayer/player"
	"github.com/b0bbywan/go-mpd-discplayer/state"
)

type (
	fakeClient  = playertest.Client
	fakeCuer    = playertest.Cuer
	fakeMounter = playertest.Mounter
)

var errFake = playertest.ErrFake

// newReadyTuner is a tuner of p MPD has already answered.
func newReadyTuner(p *player.Player, discFile state.DiscFile) *Tuner {
	tu := New(context.Background(), p, discFile)
	close(tu.ready)
	return tu
}

// newTestTuner is a ready tuner without cuer nor disc file. opts change the
// config of its player.
func newTestTuner(client *fakeClient, mounter *fakeMounter, opts ...func(*player.Config)) *Tuner {
	return newReadyTuner(playertest.New(client, nil, mounter, opts...), "")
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
			client := &fakeClient{Fail: map[string]bool{tt.fail: true}}
			mounter := &fakeMounter{RelPath: "KEY", Err: tt.mountErr}
			tu := newTestTuner(client, mounter)

			err := callHandler(t, tu, tt.kind, tt.event)
			if (err != nil) != tt.wantErr {
				t.Errorf("error = %v, wantErr %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(mounter.Calls, tt.wantMounter) {
				t.Errorf("mounter calls = %v, want %v", mounter.Calls, tt.wantMounter)
			}
			if !reflect.DeepEqual(client.Calls, tt.wantClient) {
				t.Errorf("client calls = %v, want %v", client.Calls, tt.wantClient)
			}
		})
	}
}
