package mpdplayer

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/fhs/gompd/v2/mpd"
)

// mountSubsystem is the MPD subsystem of the mounts.
const mountSubsystem = "mount"

// watchedSubsystems are the MPD subsystems watched: the playback depends on
// the player state and current song, and the queue; the mounts on mount.
var watchedSubsystems = []string{"player", "playlist", mountSubsystem}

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
	// MountsChanged is called each time a storage is mounted or unmounted in
	// MPD, by any client.
	MountsChanged func()
	// Disconnected is called when the connection to MPD is lost.
	Disconnected func(err error)
}

// Watch watches the MPD playback and mounts on its own connection until ctx
// is done. A lost connection is opened again at once, then waiting twice as
// long after each failure, up to the reconnect wait.
func (rc *ReconnectingMPDClient) Watch(ctx context.Context, w Watch) {
	for failures := 0; ctx.Err() == nil; {
		connected, err := rc.watchOnce(ctx, w)
		if ctx.Err() != nil {
			return
		}
		if connected {
			failures = 0
			w.Disconnected(err)
			continue
		}
		log.Printf("warning: failed to watch MPD: %v", err)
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
		select {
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
			if subsystem == mountSubsystem {
				w.MountsChanged()
			} else {
				w.PlaybackChanged()
			}
		case err := <-watcher.Error:
			// The connection is lost: idle fails at once, Close returns
			_ = watcher.Close()
			return true, err
		}
	}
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
