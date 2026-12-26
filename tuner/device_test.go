package tuner

import (
	"context"
	"testing"

	"github.com/jochenvg/go-udev"

	"github.com/b0bbywan/go-mpd-discplayer/hwcontrol/detect"
)

type fakeDevice struct {
	kind detect.DeviceKind
}

func (d fakeDevice) Path() string                  { return fakePath(d.kind) }
func (d fakeDevice) Kind() detect.DeviceKind       { return d.kind }
func (d fakeDevice) DetectEvent() detect.EventType { return detect.InvalidEvent }
func (d fakeDevice) Udev() *udev.Device            { return nil }

// fakePath is the path of the fake device of kind.
func fakePath(kind detect.DeviceKind) string { return "/dev/fake-" + string(kind) }

// recordingHandler records the callbacks it gets, as "kind:callback".
func recordingHandler(kind detect.DeviceKind, calls *[]string, err error) *basicHandler {
	record := func(name string) func(context.Context, detect.Device) error {
		return func(_ context.Context, dev detect.Device) error {
			*calls = append(*calls, string(dev.Kind())+":"+name)
			return err
		}
	}
	return newBasicHandler(kind, record("add"), record("remove"), record("present"))
}

func TestBasicHandler(t *testing.T) {
	h := newBasicHandler(detect.DeviceUSB, nil, nil, nil)
	if !h.Handles(detect.DeviceUSB) || h.Handles(detect.DeviceDisc) {
		t.Error("Handles() should only accept its own kind")
	}
	dev := fakeDevice{detect.DeviceUSB}
	ctx := context.Background()
	if h.OnAdd(ctx, dev) != nil || h.OnRemove(ctx, dev) != nil || h.OnPresent(ctx, dev) != nil {
		t.Error("callbacks left nil should do nothing")
	}
}
