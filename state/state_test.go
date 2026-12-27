package state

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

func TestStoreZeroValue(t *testing.T) {
	var s Store
	if st := s.Load(); st.Disc != nil || st.Mounts != nil {
		t.Errorf("Load() on an empty store = %+v, want the zero State", st)
	}
}

func TestStoreUpdate(t *testing.T) {
	var s Store
	disc := &Disc{Device: "/dev/sr0", Status: Resolving}
	s.SetDisc(disc)
	mounts := []mpdplayer.Mount{{Name: "MUSIC", Storage: "udisks://x"}}
	s.SetMounts(mounts)
	pb := &mpdplayer.Playback{State: "play"}
	s.SetPlayback(pb)

	want := State{Disc: disc, Mounts: mounts, Playback: pb}
	if got := s.Load(); !reflect.DeepEqual(got, want) {
		t.Errorf("Load() = %+v, want %+v", got, want)
	}
}

func TestPlayingWebradio(t *testing.T) {
	const url = "https://radio.example/live"
	saved := webradios.Webradio{URL: url, Name: "Saved"}
	started := &webradios.Webradio{URL: url, Name: "Started"}
	stream := &mpdplayer.Playback{Source: mpdplayer.SourceStream, URL: url}
	tests := []struct {
		name string
		st   State
		want string
	}{
		{"saved", State{Playback: stream, Webradios: []webradios.Webradio{saved}, Stream: started}, "Saved"},
		{"not saved", State{Playback: stream, Stream: started}, "Started"},
		{"started by another client", State{Playback: &mpdplayer.Playback{Source: mpdplayer.SourceStream, URL: "https://other.example/live"}, Stream: started}, ""},
		{"no longer a stream", State{Playback: &mpdplayer.Playback{Source: mpdplayer.SourceDisc}, Stream: started}, ""},
		{"MPD unreachable", State{Stream: started}, ""},
	}
	for _, tt := range tests {
		got := ""
		if w := tt.st.PlayingWebradio(); w != nil {
			got = w.Name
		}
		if got != tt.want {
			t.Errorf("%s: PlayingWebradio() = %q, want %q", tt.name, got, tt.want)
		}
	}
}

// Writers of different parts never undo each other.
func TestStoreUpdatesAreSerialized(t *testing.T) {
	for range 100 {
		var s Store
		var wg sync.WaitGroup
		wg.Go(func() { s.SetDisc(&Disc{}) })
		wg.Go(func() { s.SetMounts([]mpdplayer.Mount{{}}) })
		wg.Go(func() { s.SetPlayback(&mpdplayer.Playback{}) })
		wg.Wait()
		if st := s.Load(); st.Disc == nil || st.Mounts == nil || st.Playback == nil {
			t.Fatalf("Load() = %+v, want the three parts", st)
		}
	}
}

func TestSubscriber(t *testing.T) {
	var s Store
	sub := s.Subscribe()
	other := s.Subscribe()
	woken := func() bool {
		select {
		case <-sub.Wake():
			return true
		default:
			return false
		}
	}
	if woken() {
		t.Error("woken without a change")
	}

	// Several changes before the reader comes: woken once, each event once
	s.SetDisc(nil)
	s.SetPlayback(nil)
	s.SetDisc(&Disc{})
	if !woken() {
		t.Fatal("not woken by a change")
	}
	want := map[Event]bool{DiscChanged: true, PlaybackChanged: true}
	if got := sub.Take(); !reflect.DeepEqual(got, want) {
		t.Errorf("Take() = %v, want %v", got, want)
	}
	if woken() || len(sub.Take()) != 0 {
		t.Error("events left once taken")
	}

	s.SetMounts(nil)
	if !woken() || !sub.Take()[MountsChanged] {
		t.Error("no mounts event")
	}

	// Closed, it is told nothing more; the others still are
	sub.Close()
	s.SetDisc(nil)
	if woken() {
		t.Error("woken once closed")
	}
	if got := other.Take(); len(got) != 3 {
		t.Errorf("Take() of the other subscriber = %v, want the three events", got)
	}
}

func TestDiscFile(t *testing.T) {
	f := DiscFile(filepath.Join(t.TempDir(), "app", "disc.json"))

	if _, err := f.Load(); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Load() of a missing file error = %v, want fs.ErrNotExist", err)
	}

	want := SavedDisc{ID: "9c0bf40c", Device: "/dev/sr0"}
	if err := f.Save(want); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	got, err := f.Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got != want {
		t.Errorf("Load() = %+v, want %+v", got, want)
	}

	if err := f.Remove(); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	if _, err := f.Load(); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Load() after Remove() error = %v, want fs.ErrNotExist", err)
	}
	if err := f.Remove(); err != nil {
		t.Errorf("Remove() of a missing file error = %v, want nil", err)
	}
}

func TestDiscFileCorrupted(t *testing.T) {
	f := DiscFile(filepath.Join(t.TempDir(), "disc.json"))
	if err := os.WriteFile(string(f), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Load(); err == nil || errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Load() of a corrupted file error = %v, want a decode error", err)
	}
}

func TestRuntimeDiscFile(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")
	f, err := RuntimeDiscFile("mpd-discplayer")
	if err != nil {
		t.Fatalf("RuntimeDiscFile() error = %v", err)
	}
	if want := DiscFile("/run/user/1000/mpd-discplayer/disc.json"); f != want {
		t.Errorf("RuntimeDiscFile() = %q, want %q", f, want)
	}

	t.Setenv("XDG_RUNTIME_DIR", "")
	if _, err := RuntimeDiscFile("mpd-discplayer"); err == nil {
		t.Error("RuntimeDiscFile() without XDG_RUNTIME_DIR expected error, got nil")
	}
}
