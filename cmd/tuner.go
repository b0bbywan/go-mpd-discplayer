package cmd

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"

	"github.com/b0bbywan/go-mpd-discplayer/api"
	"github.com/b0bbywan/go-mpd-discplayer/hwcontrol/detect"
	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
	"github.com/b0bbywan/go-mpd-discplayer/notifications"
	"github.com/b0bbywan/go-mpd-discplayer/state"
)

// Tuner is the daemon: it plays the devices plugged in and serves the web
// API, driving the Player.
type Tuner struct {
	ctx      context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	player   *Player
	handlers []Handler
	store    state.Store
	discFile state.DiscFile // "" without a runtime directory, a restart then reads the TOC again

	// refreshMu makes the reads of MPD into the state go one at a time, so
	// they are stored in the order they were read. Unlike the store lock, it
	// is held across MPD calls: a slow reconnect delays the next read, never
	// the other updates of the state.
	refreshMu sync.Mutex
}

// The API drives the Tuner. Each action is written out, so that none reaches
// the Player without the Tuner seeing it.
var _ api.Player = (*Tuner)(nil)

// NewTuner returns the Tuner driving player until ctx is done. cancel ends it
// when the device detection fails.
func NewTuner(ctx context.Context, cancel context.CancelFunc, player *Player) *Tuner {
	discFile, err := state.RuntimeDiscFile(AppName)
	if err != nil {
		log.Printf("warning: the disc is not kept across restarts: %v", err)
	}
	t := &Tuner{ctx: ctx, cancel: cancel, player: player, discFile: discFile}
	t.newDiscHandler()
	t.newUSBHandler()
	return t
}

// Start runs the scheduler and the device detection.
func (t *Tuner) Start() {
	t.player.StartScheduler()

	t.wg.Add(1)
	go func() {
		defer t.wg.Done()
		t.player.Client.Watch(t.ctx, t.mpdWatch())
	}()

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

// State returns what the tuner knows about its media.
func (t *Tuner) State() state.State {
	return t.store.Load()
}

// refreshMounts copies the USB storages mounted in MPD into the state. On
// error the state keeps the previous list.
func (t *Tuner) refreshMounts() {
	t.refreshMu.Lock()
	defer t.refreshMu.Unlock()
	mounts, err := t.player.Mounts()
	if err != nil {
		log.Printf("warning: failed to refresh the mounts: %v", err)
		return
	}
	t.store.Update(func(st state.State) state.State {
		st.Mounts = mounts
		return st
	})
}

// mpdWatch keeps the state in step with MPD.
func (t *Tuner) mpdWatch() mpdplayer.Watch {
	// The mounts first: they tell the songs played from a USB storage
	refreshAll := func() {
		t.refreshMounts()
		t.refreshPlayback()
	}
	return mpdplayer.Watch{
		// MPD may have kept mounts from a previous run, or changed them while
		// it could not be reached
		Connected:       refreshAll,
		PlaybackChanged: t.refreshPlayback,
		PlaybackStarting: func() bool {
			pb := t.State().Playback
			return pb != nil && pb.Starting()
		},
		// Mounted or unmounted by another client: the CLI, mpc
		MountsChanged: refreshAll,
		Disconnected: func(err error) {
			log.Printf("warning: lost the connection to MPD: %v", err)
			t.setPlayback(nil)
		},
	}
}

// refreshPlayback copies the playback MPD reports into the state, nil when
// it cannot be read. The mounts of the state tell the songs played from a
// USB storage: only refreshMounts writes them, and not meanwhile.
func (t *Tuner) refreshPlayback() {
	t.refreshMu.Lock()
	defer t.refreshMu.Unlock()
	var next *mpdplayer.Playback
	if pb, err := t.player.playback(t.State().Mounts); err != nil {
		log.Printf("warning: failed to refresh the playback: %v", err)
	} else {
		next = &pb
	}
	t.storePlayback(next)
}

// setPlayback stores pb as the playback, after any read of MPD under way.
func (t *Tuner) setPlayback(pb *mpdplayer.Playback) {
	t.refreshMu.Lock()
	defer t.refreshMu.Unlock()
	t.storePlayback(pb)
}

func (t *Tuner) storePlayback(pb *mpdplayer.Playback) {
	t.store.Update(func(st state.State) state.State {
		st.Playback = pb
		return st
	})
}

// checkMount fails with mpdplayer.ErrUnknownMount unless name is a USB
// storage of the state, or with mpdplayer.ErrMPD while MPD cannot be reached to
// tell.
func (t *Tuner) checkMount(name string) error {
	st := t.State()
	err := findMount(st.Mounts, name)
	if err != nil && st.Playback == nil {
		return errMountsUnknown
	}
	return err
}

// The actions of the web API, done by the Player. The mounts are read from
// the state.

func (t *Tuner) StopDisc() error              { return t.player.StopDisc() }
func (t *Tuner) ClearDisc() error             { return t.player.ClearDisc() }
func (t *Tuner) EjectDisc(drive string) error { return t.player.EjectDisc(drive) }
func (t *Tuner) PlayURL(url string) error     { return t.player.PlayURL(url) }
func (t *Tuner) Stop() error                  { return t.player.Stop() }

// PlayDisc plays the disc in drive, the drive holding an audio disc when
// empty, keeping it in the state. The end of the API request does not cancel
// it, only the end of the tuner does.
func (t *Tuner) PlayDisc(drive string) error {
	drive, err := audioDiscDrive(drive)
	if err != nil {
		return err
	}
	return t.playDisc(t.ctx, drive)
}

// Mounts lists the USB storages of the state.
func (t *Tuner) Mounts() ([]mpdplayer.Mount, error) {
	return t.State().Mounts, nil
}

// PlayMount plays the USB storage mounted as name. Like PlayDisc, only the end
// of the tuner cancels it.
func (t *Tuner) PlayMount(name string) error {
	if err := t.checkMount(name); err != nil {
		return err
	}
	return t.player.playMount(t.ctx, name)
}

func (t *Tuner) StopMount(name string) error {
	if err := t.checkMount(name); err != nil {
		return err
	}
	return t.player.stopMount(name)
}

func (t *Tuner) ClearMount(name string) error {
	if err := t.checkMount(name); err != nil {
		return err
	}
	return t.player.clearMount(name)
}

func (t *Tuner) EjectMount(name string) error {
	if err := t.checkMount(name); err != nil {
		return err
	}
	err := t.player.ejectMount(name)
	t.refreshMounts()
	return err
}

// errNoPlayback is the status asked while MPD cannot be reached.
var errNoPlayback = fmt.Errorf("%w: no connection to MPD", mpdplayer.ErrMPD)

// Status returns the playback and the mounts of the state, without asking
// MPD. It fails with mpdplayer.ErrMPD while MPD cannot be reached.
func (t *Tuner) Status() (mpdplayer.Status, error) {
	st := t.State()
	if st.Playback == nil {
		return mpdplayer.Status{}, errNoPlayback
	}
	return mpdplayer.Status{Playback: *st.Playback, Mounts: st.Mounts}, nil
}
