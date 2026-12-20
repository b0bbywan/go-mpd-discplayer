package mpdplayer

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/fhs/gompd/v2/mpd"
)

// mountSubsystem and playlistsSubsystem are the MPD subsystems of the mounts
// and of the playlists.
const (
	mountSubsystem     = "mount"
	playlistsSubsystem = "stored_playlist"
)

// watchedSubsystems are the MPD subsystems watched: the playback depends on
// the player state and current song, and the queue; the mounts on mount.
var watchedSubsystems = []string{"player", "playlist", mountSubsystem, playlistsSubsystem}

// startingInterval is the wait between two reads of a song yet to start.
const startingInterval = time.Second

// minWatchTime is how long a watch connection lasts at least when it works.
const minWatchTime = time.Second

// errWatchClosed is a watch connection closed by MPD.
var errWatchClosed = errors.New("watch connection closed")

// Watch is told about the MPD playback and mounts. Its functions are called
// one at a time, from the goroutine running ReconnectingMPDClient.Watch.
type Watch struct {
	// Connected is called each time the watch connects to MPD. The playback
	// and the mounts may have changed while it was not.
	Connected func()
	// PlaybackChanged is called each time the playback or the queue changes.
	PlaybackChanged func()
	// PlaybackStarting tells whether the current song is yet to start, as
	// Playback.Starting does. PlaybackChanged is then called every second: MPD
	// does not tell when the sound comes.
	PlaybackStarting func() bool
	// MountsChanged is called each time a storage is mounted or unmounted in
	// MPD, by any client.
	MountsChanged func()
	// PlaylistsChanged is called each time a client changes a playlist
	// through MPD. A playlist file written by another program is not told.
	PlaylistsChanged func()
	// Disconnected is called when the connection to MPD is lost.
	Disconnected func(err error)
}

// Watch watches the MPD playback and mounts on its own connection until ctx
// is done. A lost connection is opened again at once, then waiting twice as
// long after each failure, up to the reconnect wait. A connection lost sooner
// than minWatchTime is a failure too: MPD may accept it but refuse idle, for
// lack of permission.
func (rc *ReconnectingMPDClient) Watch(ctx context.Context, w Watch) {
	for failures := 0; ctx.Err() == nil; {
		start := time.Now()
		connected, err := rc.watchOnce(ctx, w)
		if ctx.Err() != nil {
			return
		}
		if connected {
			w.Disconnected(err)
			if time.Since(start) >= minWatchTime {
				failures = 0
				continue
			}
		} else {
			log.Printf("warning: failed to watch MPD: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(watchRetryWait(failures, rc.mpcConfig.ReconnectWait)):
		}
		failures++
	}
}

// watchOnce watches MPD until the connection is lost or ctx is done. It
// reports whether it connected.
func (rc *ReconnectingMPDClient) watchOnce(ctx context.Context, w Watch) (bool, error) {
	watcher, err := mpd.NewWatcher(rc.mpcConfig.Type, rc.mpcConfig.Address, "", watchedSubsystems...)
	if err != nil {
		return false, err
	}
	w.Connected()
	for {
		var starting <-chan time.Time
		if w.PlaybackStarting() {
			starting = time.After(startingInterval)
		}
		select {
		case <-starting:
			w.PlaybackChanged()
		case <-ctx.Done():
			// Close may never return: when it sends noidle just before the
			// watcher goes back to idle, MPD ignores it and idles on
			go func() { _ = watcher.Close() }()
			return true, nil
		case subsystem, ok := <-watcher.Event:
			if !ok {
				// Only Close closes the channels: not expected while watching
				return true, errWatchClosed
			}
			switch subsystem {
			case mountSubsystem:
				w.MountsChanged()
			case playlistsSubsystem:
				w.PlaylistsChanged()
			default:
				w.PlaybackChanged()
			}
		case err := <-watcher.Error:
			// The connection is lost: idle fails at once, Close returns once
			// the watcher has sent that failure
			closeWatcher(watcher)
			return true, err
		}
	}
}

// closeWatcher closes watcher after a lost connection. Its goroutine may
// try idle once more and send that failure on Error before it sees Close,
// while Close waits for that goroutine to end: with nobody reading Error,
// both would wait forever. Reading Error and Event until the watcher
// closes them lets its goroutine end, and Close return.
func closeWatcher(watcher *mpd.Watcher) {
	go func() {
		for range watcher.Error {
		}
	}()
	go func() {
		for range watcher.Event {
		}
	}()
	_ = watcher.Close()
}

// watchRetryWait is the wait before the next watch connection, after
// failures failed ones: 1s, then twice as long each time, up to max. It
// doubles one step at a time, so no count of failures can overflow it.
func watchRetryWait(failures int, max time.Duration) time.Duration {
	wait := time.Second
	for i := 0; i < failures && wait < max; i++ {
		wait *= 2
	}
	return min(wait, max)
}
