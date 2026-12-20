package state

import "sync"

// Event tells which part of the State has changed.
type Event string

const (
	DiscChanged      Event = "disc"
	MountsChanged    Event = "mounts"
	PlaybackChanged  Event = "playback"
	WebradiosChanged Event = "webradios"
)

// Subscriber receives the events of a Store. It keeps those not taken yet,
// each once: however slow its reader, none is lost and the writers never wait.
type Subscriber struct {
	store *Store
	wake  chan struct{}

	mu      sync.Mutex
	pending map[Event]bool
}

// Subscribe returns a new Subscriber, to close once done with it.
func (s *Store) Subscribe() *Subscriber {
	sub := &Subscriber{store: s, wake: make(chan struct{}, 1), pending: map[Event]bool{}}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.subs == nil {
		s.subs = map[*Subscriber]struct{}{}
	}
	s.subs[sub] = struct{}{}
	return sub
}

// Close ends the subscription.
func (sub *Subscriber) Close() {
	sub.store.mu.Lock()
	defer sub.store.mu.Unlock()
	delete(sub.store.subs, sub)
}

// Wake receives once there are events to take.
func (sub *Subscriber) Wake() <-chan struct{} {
	return sub.wake
}

// Take returns the events since the last call. The state, read afterwards,
// holds all their changes.
func (sub *Subscriber) Take() map[Event]bool {
	sub.mu.Lock()
	defer sub.mu.Unlock()
	events := sub.pending
	sub.pending = map[Event]bool{}
	return events
}

func (sub *Subscriber) add(event Event) {
	sub.mu.Lock()
	sub.pending[event] = true
	sub.mu.Unlock()
	select {
	case sub.wake <- struct{}{}:
	default: // already woken, Take returns this event too
	}
}
