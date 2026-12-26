package tuner

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/b0bbywan/go-disc-cuer/cue"

	"github.com/b0bbywan/go-mpd-discplayer/hwcontrol/detect"
	"github.com/b0bbywan/go-mpd-discplayer/internal/playertest"
	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
	"github.com/b0bbywan/go-mpd-discplayer/player"
	"github.com/b0bbywan/go-mpd-discplayer/state"
	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

func TestAddContexts(t *testing.T) {
	parent, cancelParent := context.WithCancel(context.Background())
	defer cancelParent()
	var adds addContexts
	adds.cancel("/dev/sr0") // nothing to cancel

	disc, usb := adds.context(parent, "/dev/sr0"), adds.context(parent, "/dev/sdb1")
	if adds.context(parent, "/dev/sr0") != disc {
		t.Error("a medium still there should keep its context")
	}
	adds.cancel("/dev/sr0")
	if disc.Err() == nil || usb.Err() != nil {
		t.Errorf("after the removal of the disc: disc %v, usb %v, want only the disc canceled", disc.Err(), usb.Err())
	}
	if next := adds.context(parent, "/dev/sr0"); next.Err() != nil {
		t.Errorf("context of the next disc: %v", next.Err())
	}

	// A mount goes away with its device, and gets a new context with the next
	mount := adds.context(usb, "KEY")
	adds.cancel("/dev/sdb1")
	if mount.Err() == nil {
		t.Error("the context of the mount should end with its device")
	}
	if next := adds.context(adds.context(parent, "/dev/sdb1"), "KEY"); next.Err() != nil {
		t.Errorf("context of the next mount: %v", next.Err())
	}
}

func TestDispatchSkipsRemovedDevice(t *testing.T) {
	var calls []string
	tu := &Tuner{player: player.New(player.Config{}), handlers: []handler{recordingHandler(detect.DeviceDisc, &calls, nil)}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	tu.dispatch(ctx, detect.DeviceEvent{Type: detect.DeviceAdded, Device: fakeDevice{detect.DeviceDisc}})
	if calls != nil {
		t.Errorf("calls = %v, want none", calls)
	}
}

// waitingCuer tells on resolving that it resolves a disc, then waits for ctx
// to end.
type waitingCuer struct {
	fakeCuer
	resolving chan struct{}
}

func (c *waitingCuer) Resolve(ctx context.Context, _ cue.Options) (*cue.Result, error) {
	c.resolving <- struct{}{}
	<-ctx.Done()
	return nil, ctx.Err()
}

// waitingClient tells on updating that it waits for the database update of a
// USB storage, then waits for ctx to end.
type waitingClient struct {
	*fakeClient
	updating chan struct{}
}

func (c *waitingClient) StartUSBPlayback(ctx context.Context, label string) error {
	c.updating <- struct{}{}
	<-ctx.Done()
	return ctx.Err()
}

func wait[T any](t *testing.T, what string, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		t.Fatalf("timeout waiting for %s", what)
		panic("unreachable")
	}
}

func newWaitingTuner(t *testing.T) (*Tuner, *fakeClient, <-chan struct{}, <-chan struct{}) {
	t.Helper()
	client := &fakeClient{Mounts: []mpdplayer.Mount{{Name: "KEY", Storage: "udisks://x"}}}
	cuer := &waitingCuer{resolving: make(chan struct{}, 1)}
	waiting := &waitingClient{client, make(chan struct{}, 1)}
	p := playertest.NewUnready(waiting, cuer, &fakeMounter{RelPath: "KEY"}, noTrackCount(t))
	if err := p.SetupFolders(); err != nil {
		t.Fatal(err)
	}
	client.Calls = nil
	return newReadyTuner(p, testDiscFile(t)), client, cuer.resolving, waiting.updating
}

// startRun runs the tuner on the returned events. The returned function closes
// them and waits for the tuner to have handled them all.
func startRun(t *testing.T, tu *Tuner) (chan<- detect.DeviceEvent, func()) {
	t.Helper()
	events, done := make(chan detect.DeviceEvent), make(chan struct{})
	go func() {
		defer close(done)
		tu.run(events)
	}()
	return events, func() {
		t.Helper()
		close(events)
		wait(t, "the end of the events", done)
	}
}

// A removal cancels the add of its device at once, then clears it.
func TestRemovalCancelsAdd(t *testing.T) {
	tests := []struct {
		kind detect.DeviceKind
		want []string
	}{
		{detect.DeviceDisc, []string{"StopAndRemove cdda:// .disc-cuer/"}},
		{detect.DeviceUSB, []string{"USBMounts", "USBMounts", "StopAndRemove KEY/"}},
	}
	for _, tt := range tests {
		t.Run(string(tt.kind), func(t *testing.T) {
			tu, client, resolving, updating := newWaitingTuner(t)
			events, finish := startRun(t, tu)

			events <- detect.DeviceEvent{Type: detect.DeviceAdded, Device: fakeDevice{tt.kind}}
			if tt.kind == detect.DeviceDisc {
				wait(t, "the disc to be resolving", resolving)
			} else {
				wait(t, "the database update", updating)
			}
			events <- detect.DeviceEvent{Type: detect.DeviceRemoved, Device: fakeDevice{tt.kind}}
			finish()

			assertDisc(t, tu, nil)
			assertDiscFile(t, tu, nil)
			assertCalls(t, client, tt.want...)
		})
	}
}

// Removed before its turn, a device is not added at all. The one being added
// meanwhile is left alone.
func TestRemovalCancelsQueuedAdd(t *testing.T) {
	tu, client, resolving, _ := newWaitingTuner(t)
	events, finish := startRun(t, tu)

	events <- detect.DeviceEvent{Type: detect.DeviceAdded, Device: fakeDevice{detect.DeviceDisc}}
	wait(t, "the disc to be resolving", resolving)
	events <- detect.DeviceEvent{Type: detect.DeviceAdded, Device: fakeDevice{detect.DeviceUSB}}
	events <- detect.DeviceEvent{Type: detect.DeviceRemoved, Device: fakeDevice{detect.DeviceUSB}}
	// Taken only once the removal of the USB storage has been received
	events <- detect.DeviceEvent{Type: detect.DevicePresent, Device: fakeDevice{"other"}}
	assertDisc(t, tu, &state.Disc{Device: fakePath(detect.DeviceDisc), Status: state.Resolving})
	events <- detect.DeviceEvent{Type: detect.DeviceRemoved, Device: fakeDevice{detect.DeviceDisc}}
	finish()

	assertCalls(t, client, "USBMounts", "StopAndRemove KEY/", "StopAndRemove cdda:// .disc-cuer/")
}

// The actions of the web API are canceled as the adds are, by a removal as by
// an eject.
func TestRemovalCancelsAPIPlay(t *testing.T) {
	notADrive := filepath.Join(t.TempDir(), "sr0")
	removal := func(kind detect.DeviceKind) func(*testing.T, *Tuner) {
		return func(t *testing.T, tu *Tuner) {
			events, finish := startRun(t, tu)
			events <- detect.DeviceEvent{Type: detect.DeviceRemoved, Device: fakeDevice{kind}}
			finish()
		}
	}
	tests := []struct {
		name   string
		play   func(*Tuner) error
		remove func(*testing.T, *Tuner)
		want   []string
	}{
		{"disc removed", func(tu *Tuner) error { return tu.PlayDisc(fakePath(detect.DeviceDisc)) },
			removal(detect.DeviceDisc), []string{"StopAndRemove cdda:// .disc-cuer/"}},
		{"disc ejected", func(tu *Tuner) error { return tu.PlayDisc(notADrive) },
			// The eject itself fails on a path that is not a drive
			func(_ *testing.T, tu *Tuner) { _ = tu.EjectDisc(notADrive) }, []string{"StopAndRemove cdda:// .disc-cuer/"}},
		{"mount removed", func(tu *Tuner) error { return tu.PlayMount("KEY") },
			removal(detect.DeviceUSB), []string{"USBMounts", "StopAndRemove KEY/"}},
		{"mount ejected", func(tu *Tuner) error { return tu.PlayMount("KEY") },
			func(_ *testing.T, tu *Tuner) { _ = tu.EjectMount("KEY") }, []string{"StopAndRemove KEY/", "Unmount KEY", "USBMounts"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tu, client, resolving, updating := newWaitingTuner(t)
			// Plugged in at startup, as the mount of the state tells
			if _, _, err := tu.mountUSB(tu.adds.context(tu.ctx, fakePath(detect.DeviceUSB)), fakeDevice{detect.DeviceUSB}); err != nil {
				t.Fatal(err)
			}
			tu.refreshMounts()
			client.Calls = nil

			played := make(chan error, 1)
			go func() { played <- tt.play(tu) }()
			select {
			case <-resolving:
			case <-updating:
			case <-time.After(5 * time.Second):
				t.Fatal("nothing is being played")
			}
			tt.remove(t, tu)
			if err := wait(t, "the end of the play", played); !errors.Is(err, context.Canceled) {
				t.Errorf("play error = %v, want context.Canceled", err)
			}
			assertCalls(t, client, tt.want...)
		})
	}
}

// A storage mounted by another client has no add to be canceled with: its
// removal cancels its play all the same.
func TestRemovalCancelsPlayOfForeignMount(t *testing.T) {
	tu, client, _, updating := newWaitingTuner(t)
	tu.refreshMounts()
	client.Calls = nil

	played := make(chan error, 1)
	go func() { played <- tu.PlayMount("KEY") }()
	wait(t, "the database update", updating)
	events, finish := startRun(t, tu)
	events <- detect.DeviceEvent{Type: detect.DeviceRemoved, Device: fakeDevice{detect.DeviceUSB}}
	finish()
	if err := wait(t, "the end of the play", played); !errors.Is(err, context.Canceled) {
		t.Errorf("play error = %v, want context.Canceled", err)
	}
	assertCalls(t, client, "USBMounts", "StopAndRemove KEY/")
}

// An action taking over the playback while a disc is being resolved keeps it
// from starting. The disc itself is still there: it is kept in the state.
func TestActionCancelsDiscPlay(t *testing.T) {
	tests := []struct {
		name   string
		action func(*Tuner) error
		want   []string
	}{
		{"play", (*Tuner).Play, []string{"Play"}},
		{"pause", (*Tuner).Pause, []string{"Pause"}},
		{"next", (*Tuner).Next, []string{"Next"}},
		{"previous", (*Tuner).Previous, []string{"Previous"}},
		{"stop", (*Tuner).Stop, []string{"Stop"}},
		{"stream", func(tu *Tuner) error { return tu.PlayStream(webradios.Webradio{URL: "http://radio/stream"}) }, []string{"StartPlayback http://radio/stream"}},
		{"disc stop", (*Tuner).StopDisc, []string{"StopIfPlaying cdda:// .disc-cuer/"}},
		{"disc clear", (*Tuner).ClearDisc, []string{"StopAndRemove cdda:// .disc-cuer/"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &fakeClient{}
			cuer := &fakeCuer{Res: testResult}
			tu := newDiscTestTuner(t, client, cuer)
			cuer.OnResolve = func() {
				if err := tt.action(tu); err != nil {
					t.Error(err)
				}
			}
			if err := tu.PlayDisc(testDrive); !errors.Is(err, context.Canceled) {
				t.Errorf("PlayDisc() error = %v, want context.Canceled", err)
			}
			assertDisc(t, tu, readyDisc)
			assertDiscFile(t, tu, savedDisc)
			assertCalls(t, client, tt.want...)

			// The next play is not canceled
			cuer.OnResolve, client.Calls = nil, nil
			if err := tu.PlayDisc(testDrive); err != nil {
				t.Errorf("next PlayDisc() error = %v", err)
			}
			assertCalls(t, client, "StartDiscPlayback /dev/sr1 "+testResult.CuePath)
		})
	}
}

// So does an action during the database update of a USB storage, which is left
// mounted. One on the disc leaves it alone.
func TestActionCancelsMountPlay(t *testing.T) {
	tests := []struct {
		name   string
		action func(*Tuner) error
		want   string
	}{
		{"play", (*Tuner).Play, "Play"},
		{"pause", (*Tuner).Pause, "Pause"},
		{"next", (*Tuner).Next, "Next"},
		{"previous", (*Tuner).Previous, "Previous"},
		{"stop", (*Tuner).Stop, "Stop"},
		{"stream", func(tu *Tuner) error { return tu.PlayStream(webradios.Webradio{URL: "http://radio/stream"}) }, "StartPlayback http://radio/stream"},
		{"mount stop", func(tu *Tuner) error { return tu.StopMount("KEY") }, "StopIfPlaying KEY/"},
		{"mount clear", func(tu *Tuner) error { return tu.ClearMount("KEY") }, "StopAndRemove KEY/"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tu, client, _, updating := newWaitingTuner(t)
			added := make(chan error, 1)
			go func() { added <- callHandler(t, tu, detect.DeviceUSB, detect.DeviceAdded) }()
			wait(t, "the database update", updating)

			if err := tu.StopDisc(); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-added:
				t.Fatalf("the stop of the disc ended the add: %v", err)
			case <-time.After(50 * time.Millisecond):
			}
			if err := tt.action(tu); err != nil {
				t.Fatal(err)
			}
			if err := wait(t, "the end of the add", added); !errors.Is(err, context.Canceled) {
				t.Errorf("add error = %v, want context.Canceled", err)
			}
			assertCalls(t, client, "USBMounts", "StopIfPlaying cdda:// .disc-cuer/", tt.want)
		})
	}
}

// A mount ejected from the web API during its add does not play afterwards.
func TestEjectMountCancelsAdd(t *testing.T) {
	tu, client, _, updating := newWaitingTuner(t)
	events, finish := startRun(t, tu)
	events <- detect.DeviceEvent{Type: detect.DeviceAdded, Device: fakeDevice{detect.DeviceUSB}}
	wait(t, "the database update", updating)
	if err := tu.EjectMount("KEY"); err != nil {
		t.Fatal(err)
	}
	finish()
	assertCalls(t, client, "USBMounts", "StopAndRemove KEY/", "Unmount KEY", "USBMounts")
}
