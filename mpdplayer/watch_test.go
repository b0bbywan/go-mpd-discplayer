package mpdplayer

import (
	"context"
	"math"
	"testing"
	"time"
)

func TestWatch(t *testing.T) {
	f := newFakeMPD()
	conn, err := NewMPDConnection("tcp", f.addr(t), time.Second, ".disc-cuer")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	client := NewReconnectingMPDClient(ctx, conn)

	events := make(chan string, 10)
	done := make(chan struct{})
	go func() {
		defer close(done)
		client.Watch(ctx, Watch{
			Connected:        func() { events <- "connected" },
			PlaybackChanged:  func() { events <- "playback" },
			PlaybackStarting: func() bool { return false },
			MountsChanged:    func() { events <- "mounts" },
			PlaylistsChanged: func() { events <- "playlists" },
			Disconnected:     func(error) { events <- "disconnected" },
		})
	}()
	expect := func(want string) {
		t.Helper()
		select {
		case got := <-events:
			if got != want {
				t.Fatalf("event = %q, want %q", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no %q event", want)
		}
	}

	expect("connected")
	f.changed <- "player"
	expect("playback")
	// A mount by any client, mpc or the CLI of another process
	f.changed <- "mount"
	expect("mounts")
	// A playlist saved or edited by a client
	f.changed <- "stored_playlist"
	expect("playlists")

	// MPD restarts: the watch tells it and connects again
	f.dropConns()
	expect("disconnected")
	expect("connected")
	f.changed <- "playlist"
	expect("playback")

	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Watch() did not return once ctx was done")
	}
	select {
	case got := <-events:
		t.Errorf("event %q after ctx was done", got)
	default:
	}
	for _, cmd := range f.sent() {
		if cmd != "idle player playlist mount stored_playlist" {
			t.Errorf("sent %q, want only idle on the watched subsystems", cmd)
		}
	}
}

func TestWatchStartingSong(t *testing.T) {
	f := newFakeMPD()
	conn, err := NewMPDConnection("tcp", f.addr(t), time.Second, ".disc-cuer")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// The song starts by the second read. MPD tells no change meanwhile
	reads := make(chan int, 10)
	n := 0
	go NewReconnectingMPDClient(ctx, conn).Watch(ctx, Watch{
		Connected:        func() {},
		PlaybackChanged:  func() { n++; reads <- n },
		PlaybackStarting: func() bool { return n < 2 },
		MountsChanged:    func() {},
		Disconnected:     func(error) {},
	})
	for want := 1; want <= 2; want++ {
		select {
		case <-reads:
		case <-time.After(2 * startingInterval):
			t.Fatalf("no read %d of the starting song", want)
		}
	}
	select {
	case <-reads:
		t.Error("the song is read again once started")
	case <-time.After(3 * startingInterval / 2):
	}
}

// MPD accepts the connection but refuses idle: the watch waits before it
// connects again.
func TestWatchIdleRefused(t *testing.T) {
	f := newFakeMPD()
	f.refuseIdle = true
	conn, err := NewMPDConnection("tcp", f.addr(t), time.Second, ".disc-cuer")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()

	connected := 0
	NewReconnectingMPDClient(ctx, conn).Watch(ctx, Watch{
		Connected:        func() { connected++ },
		PlaybackChanged:  func() {},
		PlaybackStarting: func() bool { return false },
		MountsChanged:    func() {},
		Disconnected:     func(error) {},
	})
	if connected != 2 {
		t.Errorf("connected %d times in 1.5s, want 2", connected)
	}
}

func TestWatchRetries(t *testing.T) {
	// Nothing listens there: the watch keeps trying until ctx is done
	conn, err := NewMPDConnection("tcp", "127.0.0.1:1", time.Second, ".disc-cuer")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	client := NewReconnectingMPDClient(ctx, conn)

	called := false
	client.Watch(ctx, Watch{
		Connected:        func() { called = true },
		PlaybackChanged:  func() { called = true },
		PlaybackStarting: func() bool { called = true; return false },
		MountsChanged:    func() { called = true },
		Disconnected:     func(error) { called = true },
	})
	if called {
		t.Error("no function should be called without a connection")
	}
}

func TestWatchRetryWait(t *testing.T) {
	for failures, want := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 5 * time.Second, 5 * time.Second} {
		if got := watchRetryWait(failures, 5*time.Second); got != want {
			t.Errorf("watchRetryWait(%d) = %v, want %v", failures, got, want)
		}
	}
	// MPD down for hours: the wait stays at max, never overflowing to 0
	for _, failures := range []int{34, 63, 64, 1000, math.MaxInt} {
		if got := watchRetryWait(failures, 30*time.Second); got != 30*time.Second {
			t.Errorf("watchRetryWait(%d) = %v, want 30s", failures, got)
		}
	}
}
