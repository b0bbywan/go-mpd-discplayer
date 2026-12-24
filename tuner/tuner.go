// Package tuner keeps the state of the media the player plays.
package tuner

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/b0bbywan/go-mpd-discplayer/hwcontrol/detect"
	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
	"github.com/b0bbywan/go-mpd-discplayer/notifications"
	"github.com/b0bbywan/go-mpd-discplayer/player"
	"github.com/b0bbywan/go-mpd-discplayer/state"
	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

// queueSize is more events than a machine has devices: receive never waits for
// the queue, not to miss a removal.
const queueSize = 64

const setupRetryInterval = time.Second

// queuedEvent is a device event waiting for its turn. ctx ends when its device
// is removed, meanwhile or while it is handled.
type queuedEvent struct {
	ctx context.Context
	detect.DeviceEvent
}

// Tuner is the stateful side of the Player: it keeps the state of the media,
// follows MPD and the devices, and cancels what an action or a removal takes
// over. The web API drives it.
type Tuner struct {
	ctx         context.Context
	cancel      context.CancelFunc
	wg          sync.WaitGroup
	player      *player.Player
	directories webradios.Directories
	handlers    []handler
	store       state.Store
	discFile    state.DiscFile // "" without a runtime directory, a restart then reads the TOC again

	// ready is closed once MPD has answered and the player works in its
	// folders. The device events wait for it in their queue. An action of the
	// web API on the CUE cache or the webradios has to check isReady first: the
	// player is being set up until then.
	ready chan struct{}

	// refreshMu makes the reads of MPD into the state go one at a time, so
	// they are stored in the order they were read. Unlike the store lock, it
	// is held across MPD calls: a slow reconnect delays the next read, never
	// the other updates of the state.
	refreshMu sync.Mutex

	adds addContexts

	// plays are the contexts playback starts with, under those of adds. They
	// end sooner, when an action takes over the playback: the last one wins,
	// while the disc is still resolved and the USB storage mounted.
	plays addContexts

	// discMu makes the changes of the disc go one at a time: the web API plays
	// and ejects a disc while the device events are handled. It is held until
	// the disc is resolved, so cancel its add before waiting for it.
	discMu sync.Mutex

	// webradiosMu makes the changes of the webradio playlist go one at a time,
	// each reading it, then writing it.
	webradiosMu sync.Mutex
}

// errNotReady is an action asked before MPD has answered for the first time.
var errNotReady = fmt.Errorf("%w: no connection to MPD yet", mpdplayer.ErrMPD)

// New returns the Tuner driving p until ctx is done, searching the webradios in
// directories, and keeping the disc across restarts in discFile, unless it is "".
func New(ctx context.Context, p *player.Player, directories webradios.Directories, discFile state.DiscFile) *Tuner {
	ctx, cancel := context.WithCancel(ctx)
	t := &Tuner{ctx: ctx, cancel: cancel, player: p, directories: directories, discFile: discFile, ready: make(chan struct{})}
	t.newDiscHandler()
	t.newUSBHandler()
	return t
}

// Setup readies the Tuner for a single action, without following MPD nor the
// devices: call it in place of Start. It fails while MPD cannot be reached.
func (t *Tuner) Setup() error {
	if err := t.player.SetupFolders(); err != nil {
		return err
	}
	close(t.ready)
	return nil
}

// Start follows MPD and handles the device events, until ctx is done or, for
// the devices, events is closed.
func (t *Tuner) Start(events <-chan detect.DeviceEvent) {
	t.wg.Add(1)
	go func() {
		defer t.wg.Done()
		t.player.Watch(t.ctx, t.mpdWatch())
	}()

	t.wg.Add(1)
	go func() {
		defer t.wg.Done()
		t.run(events)
	}()
}

// Close stops the Tuner and waits for it to end. The Player is left to its
// owner to close.
func (t *Tuner) Close() {
	t.cancel()
	t.wg.Wait()
}

// run handles the events one at a time, in their order, once MPD has answered.
func (t *Tuner) run(events <-chan detect.DeviceEvent) {
	queue := make(chan queuedEvent, queueSize)
	t.wg.Add(1)
	go func() {
		defer t.wg.Done()
		defer close(queue)
		t.receive(events, queue)
	}()

	if !t.isReady() {
		log.Println("Waiting for MPD to handle the devices...")
	}
	select {
	case <-t.ctx.Done():
	case <-t.ready:
	}

	for {
		select {
		case <-t.ctx.Done():
			log.Println("ending dispatch")
			return
		case ev, ok := <-queue:
			if !ok {
				log.Println("event channel closed, exiting")
				return
			}
			t.dispatch(ev.ctx, ev.DeviceEvent)
		}
	}
}

// receive queues the events as soon as they come, without waiting for the one
// being handled: the removal of a device cancels its add, handled or queued.
// The removal then takes its turn, and clears what the add had started.
func (t *Tuner) receive(events <-chan detect.DeviceEvent, queue chan<- queuedEvent) {
	for {
		select {
		case <-t.ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				return
			}
			ctx := t.ctx
			if ev.Type == detect.DeviceRemoved {
				t.adds.cancel(ev.Device.Path())
			} else {
				ctx = t.adds.context(t.ctx, ev.Device.Path())
			}
			select {
			case <-t.ctx.Done():
				return
			case queue <- queuedEvent{ctx, ev}:
			}
		}
	}
}

func (t *Tuner) dispatch(ctx context.Context, ev detect.DeviceEvent) {
	if err := ctx.Err(); err != nil {
		log.Printf("[dispatcher] %s %s skipped: %s", ev.Type, ev.Device.Kind(), err)
		return
	}
	var err error
	for _, h := range t.handlers {
		if !h.Handles(ev.Device.Kind()) {
			continue
		}
		switch ev.Type {
		case detect.DeviceAdded:
			t.player.NotifyEvent(notifications.EventAdd)
			err = h.OnAdd(ctx, ev.Device)
		case detect.DeviceRemoved:
			t.player.NotifyEvent(notifications.EventRemove)
			err = h.OnRemove(ctx, ev.Device)
		case detect.DevicePresent:
			err = h.OnPresent(ctx, ev.Device)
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

// Subscribe tells of each change of the state.
func (t *Tuner) Subscribe() *state.Subscriber {
	return t.store.Subscribe()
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
	t.store.SetMounts(mounts)
}

// isReady reports whether MPD has answered since the tuner started. It stays
// so when the connection is lost afterwards.
func (t *Tuner) isReady() bool {
	select {
	case <-t.ready:
		return true
	default:
		return false
	}
}

// setupFolders sets the folders of the player up, trying again until it works:
// the watch being connected, nothing else would call it again. It reports
// false when the tuner ends first.
func (t *Tuner) setupFolders() bool {
	for {
		err := t.player.SetupFolders()
		if err == nil {
			return true
		}
		log.Printf("warning: failed to set the folders of MPD up: %v", err)
		select {
		case <-t.ctx.Done():
			return false
		case <-time.After(setupRetryInterval):
		}
	}
}

// mpdWatch keeps the state in step with MPD.
func (t *Tuner) mpdWatch() mpdplayer.Watch {
	// The mounts first: they tell the songs played from a USB storage
	refreshAll := func() {
		t.refreshMounts()
		t.refreshPlayback()
	}
	return mpdplayer.Watch{
		Connected: func() {
			first := !t.isReady()
			// Before the mounts: building the mounter clears the stale ones
			if first && !t.setupFolders() {
				return
			}
			// MPD may have kept mounts from a previous run, or changed them
			// while it could not be reached
			refreshAll()
			if first {
				close(t.ready)
				t.refreshWebradios()
			}
		},
		PlaybackChanged: t.refreshPlayback,
		PlaybackStarting: func() bool {
			pb := t.State().Playback
			return pb != nil && pb.Starting()
		},
		// Mounted or unmounted by another client: the CLI, mpc
		MountsChanged: refreshAll,
		// The webradios may have been changed by another client
		PlaylistsChanged: t.refreshWebradios,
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
	if pb, err := t.player.Playback(t.State().Mounts); err != nil {
		log.Printf("warning: failed to refresh the playback: %v", err)
	} else {
		next = &pb
	}
	t.store.SetPlayback(next)
}

// setPlayback stores pb as the playback, after any read of MPD under way.
func (t *Tuner) setPlayback(pb *mpdplayer.Playback) {
	t.refreshMu.Lock()
	defer t.refreshMu.Unlock()
	t.store.SetPlayback(pb)
}

// errMountsUnknown is a mount missing from the state while MPD cannot be
// reached: it may be mounted all the same.
var errMountsUnknown = fmt.Errorf("%w: mounts unknown, no connection to MPD", mpdplayer.ErrMPD)

// checkMount fails with mpdplayer.ErrUnknownMount unless name is a USB
// storage of the state, or with mpdplayer.ErrMPD while MPD cannot be reached to
// tell.
func (t *Tuner) checkMount(name string) error {
	st := t.State()
	err := player.FindMount(st.Mounts, name)
	if err != nil && st.Playback == nil {
		return errMountsUnknown
	}
	return err
}

// The actions of the web API, done by the Player. The mounts are checked
// against the state. Each action is written out, so that none reaches the
// Player without the Tuner seeing it.

func (t *Tuner) StopDisc() error {
	t.cancelDiscPlay()
	return t.player.StopDisc()
}

func (t *Tuner) ClearDisc() error {
	t.cancelDiscPlay()
	return t.player.ClearDisc()
}

func (t *Tuner) PlayStream(w webradios.Webradio) error {
	t.plays.cancelAll()
	return t.startWebradio(w, func() error { return t.player.PlayStream(w.URL) })
}

func (t *Tuner) Play() error {
	t.plays.cancelAll()
	return t.player.Play()
}

func (t *Tuner) Pause() error {
	t.plays.cancelAll()
	return t.player.Pause()
}

func (t *Tuner) Next() error {
	t.plays.cancelAll()
	return t.player.Next()
}

func (t *Tuner) Previous() error {
	t.plays.cancelAll()
	return t.player.Previous()
}

func (t *Tuner) Stop() error {
	t.plays.cancelAll()
	return t.player.Stop()
}

// cancelDiscPlay keeps the disc of the state from starting to play.
func (t *Tuner) cancelDiscPlay() {
	if disc := t.State().Disc; disc != nil {
		t.plays.cancel(disc.Device)
	}
}

func (t *Tuner) DiscCover(id string) (string, error) {
	if !t.isReady() {
		return "", errNotReady
	}
	return t.player.DiscCover(id)
}

func (t *Tuner) SongCover(uri string) ([]byte, error) {
	return t.player.SongCover(uri)
}

// PlayDisc plays the disc in drive, the drive holding an audio disc when
// empty, keeping it in the state. The end of the API request does not cancel
// it, only a later action, the removal of the disc or the end of the tuner
// does.
func (t *Tuner) PlayDisc(drive string) error {
	// It would be kept in the state without its metadata
	if !t.isReady() {
		return errNotReady
	}
	drive, err := player.AudioDiscDrive(drive)
	if err != nil {
		return err
	}
	return t.playDisc(t.adds.context(t.ctx, drive), drive)
}

// EjectDisc cancels the add of the disc in drive, then clears its tracks and
// ejects it. An empty drive stands for the drive holding a disc, or the only
// drive when empty.
func (t *Tuner) EjectDisc(drive string) error {
	drive, err := player.EjectDrive(drive)
	if err != nil {
		return err
	}
	t.adds.cancel(drive)
	t.discMu.Lock()
	defer t.discMu.Unlock()
	return t.player.EjectDisc(drive)
}

// PlayMount plays the USB storage mounted as name. Like PlayDisc, only a later
// action, the removal of the storage or the end of the tuner cancels it.
func (t *Tuner) PlayMount(name string) error {
	if err := t.checkMount(name); err != nil {
		return err
	}
	return t.player.PlayMount(t.plays.context(t.adds.context(t.ctx, name), name), name)
}

func (t *Tuner) StopMount(name string) error {
	if err := t.checkMount(name); err != nil {
		return err
	}
	t.plays.cancel(name)
	return t.player.StopMount(name)
}

func (t *Tuner) ClearMount(name string) error {
	if err := t.checkMount(name); err != nil {
		return err
	}
	t.plays.cancel(name)
	return t.player.ClearMount(name)
}

// EjectMount cancels the add of the USB storage mounted as name, then clears
// its files and unmounts it.
func (t *Tuner) EjectMount(name string) error {
	if err := t.checkMount(name); err != nil {
		return err
	}
	t.adds.cancel(name)
	err := t.player.EjectMount(name)
	t.refreshMounts()
	return err
}
