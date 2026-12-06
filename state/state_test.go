package state

import (
	"reflect"
	"sync"
	"testing"

	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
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
	s.Update(func(st State) State {
		st.Disc = disc
		return st
	})
	mounts := []mpdplayer.Mount{{Name: "MUSIC", Storage: "udisks://x"}}
	s.Update(func(st State) State {
		st.Mounts = mounts
		return st
	})

	want := State{Disc: disc, Mounts: mounts}
	if got := s.Load(); !reflect.DeepEqual(got, want) {
		t.Errorf("Load() = %+v, want %+v", got, want)
	}
}

func TestStoreUpdatesAreSerialized(t *testing.T) {
	var s Store
	var wg sync.WaitGroup
	for range 100 {
		wg.Go(func() {
			s.Update(func(st State) State {
				st.Mounts = append(st.Mounts[:len(st.Mounts):len(st.Mounts)], mpdplayer.Mount{})
				return st
			})
		})
	}
	wg.Wait()
	if n := len(s.Load().Mounts); n != 100 {
		t.Errorf("%d mounts after 100 updates, want 100", n)
	}
}
