package cmd

import (
	"context"
	"errors"
	"log"
	"sync"

	"github.com/b0bbywan/go-mpd-discplayer/api"
	"github.com/b0bbywan/go-mpd-discplayer/hwcontrol/detect"
	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
	"github.com/b0bbywan/go-mpd-discplayer/notifications"
)

// Tuner is the daemon: it plays the devices plugged in and serves the web
// API, driving the Player.
type Tuner struct {
	ctx      context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	player   *Player
	handlers []Handler
}

// The API drives the Tuner. Each action is written out, so that none reaches
// the Player without the Tuner seeing it.
var _ api.Player = (*Tuner)(nil)

// NewTuner returns the Tuner driving player until ctx is done. cancel ends it
// when the device detection fails.
func NewTuner(ctx context.Context, cancel context.CancelFunc, player *Player) *Tuner {
	t := &Tuner{ctx: ctx, cancel: cancel, player: player}
	t.newDiscHandler()
	t.newUSBHandler()
	return t
}

// Start runs the scheduler and the device detection.
func (t *Tuner) Start() {
	t.player.StartScheduler()

	detector := detect.NewUdevDetector()
	events := make(chan detect.DeviceEvent)

	t.wg.Add(1)
	go func() {
		defer t.wg.Done()
		defer close(events)
		if err := detector.Run(t.ctx, events); err != nil {
			log.Printf("Failed to run udev detector: %s", err)
			t.cancel()
		}
	}()

	t.wg.Add(1)
	go func() {
		defer t.wg.Done()
		t.run(events)
	}()
}

// Close stops the device detection and waits for it to end. The Player is
// left to its owner to close.
func (t *Tuner) Close() {
	t.cancel()
	t.wg.Wait()
}

func (t *Tuner) run(events <-chan detect.DeviceEvent) {
	for {
		select {
		case <-t.ctx.Done():
			log.Println("ending dispatch")
			return
		case ev, ok := <-events:
			if !ok {
				log.Println("event channel closed, exiting")
				return
			}
			t.dispatch(ev)
		}
	}
}

func (t *Tuner) dispatch(ev detect.DeviceEvent) {
	var err error
	for _, h := range t.handlers {
		if !h.Handles(ev.Device.Kind()) {
			continue
		}
		switch ev.Type {
		case detect.DeviceAdded:
			t.player.NotifyEvent(notifications.EventAdd)
			err = h.OnAdd(t.ctx, ev.Device)
		case detect.DeviceRemoved:
			t.player.NotifyEvent(notifications.EventRemove)
			err = h.OnRemove(t.ctx, ev.Device)
		case detect.DevicePresent:
			err = h.OnPresent(t.ctx, ev.Device)
		}
		if errors.Is(err, context.Canceled) {
			log.Printf("[dispatcher] %s %s interrupted: %s", ev.Type, ev.Device.Kind(), err)
			continue
		}
		if err != nil {
			t.player.NotifyEvent(notifications.EventError)
			log.Printf("[dispatcher] Error during callback execution %s %s: %s", ev.Type, ev.Device.Kind(), err)
		}
	}
}

// The actions of the web API, done by the Player. The end of the API request
// does not cancel PlayDisc nor PlayMount, only the end of the tuner does.

func (t *Tuner) PlayDisc(drive string) error        { return t.player.PlayDisc(t.ctx, drive) }
func (t *Tuner) StopDisc() error                    { return t.player.StopDisc() }
func (t *Tuner) ClearDisc() error                   { return t.player.ClearDisc() }
func (t *Tuner) EjectDisc(drive string) error       { return t.player.EjectDisc(drive) }
func (t *Tuner) Mounts() ([]mpdplayer.Mount, error) { return t.player.Mounts() }
func (t *Tuner) PlayMount(name string) error        { return t.player.PlayMount(t.ctx, name) }
func (t *Tuner) StopMount(name string) error        { return t.player.StopMount(name) }
func (t *Tuner) ClearMount(name string) error       { return t.player.ClearMount(name) }
func (t *Tuner) EjectMount(name string) error       { return t.player.EjectMount(name) }
func (t *Tuner) PlayURL(url string) error           { return t.player.PlayURL(url) }
func (t *Tuner) Stop() error                        { return t.player.Stop() }
func (t *Tuner) Status() (mpdplayer.Status, error)  { return t.player.Status() }
