// Package state holds what the tuner knows: the disc in the drive, the USB
// storages mounted in MPD, the playback MPD reports and the webradios saved.
package state

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

// DiscStatus tells whether the disc metadata is known yet.
type DiscStatus string

const (
	// Resolving is a disc just inserted, whose CUE sheet is being resolved.
	// Only its device is known.
	Resolving DiscStatus = "resolving"
	// Ready is a disc whose CUE sheet is resolved, or that has none.
	Ready DiscStatus = "ready"
)

// Disc is the audio disc in the drive.
type Disc struct {
	ID     string // FreeDB disc id, also the cache directory name, "" until resolved
	Device string
	Status DiscStatus
	Album  string
	Artist string
	Date   string
	Genre  string
	Tracks []string // track titles, in order
	// CoverModTime is the modification time of the cached cover, zero
	// without one. It changes with the cover.
	CoverModTime time.Time
}

// State is a snapshot of what the tuner knows. The values it reaches (the
// disc, the mounts, the playback) are never modified in place: writers
// replace them.
type State struct {
	Disc     *Disc // nil without an audio disc in the drive
	Mounts   []mpdplayer.Mount
	Playback *mpdplayer.Playback // nil while MPD cannot be reached
	// Webradios are the ones of the webradio playlist, nil when its folder is
	// unknown.
	Webradios []webradios.Webradio
	// Stream is the last webradio the tuner has started, saved or not, nil
	// before the first one. MPD may play something else since.
	Stream *webradios.Webradio
}

// PlayingWebradio is the webradio of the current stream: the one saved with its
// URL, else the one the tuner has started. It is nil for a stream started by
// another client, and without a stream.
func (st State) PlayingWebradio() *webradios.Webradio {
	if st.Playback == nil || st.Playback.Source != mpdplayer.SourceStream {
		return nil
	}
	for i, w := range st.Webradios {
		if w.URL == st.Playback.URL {
			return &st.Webradios[i]
		}
	}
	if st.Stream != nil && st.Stream.URL == st.Playback.URL {
		return st.Stream
	}
	return nil
}

// Store holds the current State and tells its subscribers of each change.
// Reads are lock-free; writes go one at a time. The zero value is an empty
// store.
type Store struct {
	mu   sync.Mutex // held by the writes, guards subs too
	ptr  atomic.Pointer[State]
	subs map[*Subscriber]struct{}
}

// Load returns the current state.
func (s *Store) Load() State {
	if st := s.ptr.Load(); st != nil {
		return *st
	}
	return State{}
}

// SetDisc replaces the disc, nil when it is removed.
func (s *Store) SetDisc(disc *Disc) {
	s.update(DiscChanged, func(st *State) { st.Disc = disc })
}

// SetMounts replaces the USB storages mounted in MPD.
func (s *Store) SetMounts(mounts []mpdplayer.Mount) {
	s.update(MountsChanged, func(st *State) { st.Mounts = mounts })
}

// SetPlayback replaces the playback, nil while MPD cannot be reached.
func (s *Store) SetPlayback(pb *mpdplayer.Playback) {
	s.update(PlaybackChanged, func(st *State) { st.Playback = pb })
}

// SetWebradios replaces the webradios.
func (s *Store) SetWebradios(list []webradios.Webradio) {
	s.update(WebradiosChanged, func(st *State) { st.Webradios = list })
}

// SetStream replaces the last webradio started. It tells of a change of the
// playback, whose name and cover it gives.
func (s *Store) SetStream(w *webradios.Webradio) {
	s.update(PlaybackChanged, func(st *State) { st.Stream = w })
}

// update applies change to a copy of the state, then publishes event once the
// new state can be read. Updates are serialized, so change always sees the
// result of the previous one.
func (s *Store) update(event Event, change func(*State)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.Load()
	change(&next)
	s.ptr.Store(&next)
	for sub := range s.subs {
		sub.add(event)
	}
}
