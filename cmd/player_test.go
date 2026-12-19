package cmd

import (
	"context"
	"io"
	"testing"
	"time"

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
func recordingHandler(kind detect.DeviceKind, calls *[]string, err error) *BasicHandler {
	record := func(name string) func(context.Context, detect.Device) error {
		return func(_ context.Context, dev detect.Device) error {
			*calls = append(*calls, string(dev.Kind())+":"+name)
			return err
		}
	}
	return NewBasicHandler(kind, record("add"), record("remove"), record("present"))
}

func TestBasicHandler(t *testing.T) {
	h := NewBasicHandler(detect.DeviceUSB, nil, nil, nil)
	if !h.Handles(detect.DeviceUSB) || h.Handles(detect.DeviceDisc) {
		t.Error("Handles() should only accept its own kind")
	}
	dev := fakeDevice{detect.DeviceUSB}
	ctx := context.Background()
	if h.OnAdd(ctx, dev) != nil || h.OnRemove(ctx, dev) != nil || h.OnPresent(ctx, dev) != nil {
		t.Error("callbacks left nil should do nothing")
	}
}

func TestCloseWithoutServices(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	p := &Player{cancel: cancel}
	p.Close()
	if ctx.Err() == nil {
		t.Error("Close() should cancel the context")
	}
}

func TestExecuteActionUnknown(t *testing.T) {
	if err := (&Player{}).ExecuteAction(context.Background(), io.Discard, Action{Name: "rewind"}); err == nil {
		t.Error("an unknown action should fail")
	}
}

func TestScheduler(t *testing.T) {
	if newScheduler(nil) != nil {
		t.Error("no schedule should give no scheduler")
	}
	var nilScheduler *scheduler
	nilScheduler.Close() // must not panic

	p := &Player{}
	p.StartScheduler() // must not panic without a scheduler
	p.StopScheduler()

	called := make(chan struct{}, 1)
	s := newScheduler([]*ScheduleUri{
		{schedule: "not a cron", uri: "bad", callback: func() {}},
		{schedule: "@every 1s", uri: "good", callback: func() {
			select {
			case called <- struct{}{}:
			default:
			}
		}},
	})
	if s == nil {
		t.Fatal("an invalid cron should not disable the valid ones")
	}
	defer s.Close()
	if n := len(s.c.Entries()); n != 1 {
		t.Errorf("%d cron entries, want 1", n)
	}
	s.c.Start()
	select {
	case <-called:
	case <-time.After(3 * time.Second):
		t.Error("the valid schedule never ran")
	}
}
