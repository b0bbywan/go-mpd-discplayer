package mpdplayer

import (
	"bytes"
	"errors"
	"slices"
	"testing"
	"time"
)

func TestSongCover(t *testing.T) {
	const song = "MYUSB/Album/a \"live\".flac"
	// More than one chunk, with the bytes ending a line or a response in it
	embedded := bytes.Repeat([]byte("\xff\xd8\nOK\n\x00"), coverChunkSize/4)
	folder := []byte("folder image")
	tests := []struct {
		name             string
		pictures, covers map[string][]byte
		noBinaryLimit    bool
		want             []byte
	}{
		{"embedded", map[string][]byte{song: embedded}, nil, false, embedded},
		{"embedded before the folder", map[string][]byte{song: embedded}, map[string][]byte{song: folder}, false, embedded},
		{"folder", nil, map[string][]byte{song: folder}, false, folder},
		{"empty picture", map[string][]byte{song: {}}, map[string][]byte{song: folder}, false, folder},
		{"MPD without binarylimit", nil, map[string][]byte{song: folder}, true, folder},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeMPD()
			f.pictures, f.covers, f.noBinaryLimit = tt.pictures, tt.covers, tt.noBinaryLimit
			got, err := f.start(t).SongCover(song)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, tt.want) {
				t.Errorf("SongCover() = %d bytes, want %d", len(got), len(tt.want))
			}
		})
	}
}

func TestSongCoverErrors(t *testing.T) {
	f := newFakeMPD()
	client := f.start(t)
	if _, err := client.SongCover("a.flac"); !errors.Is(err, ErrNoCover) || errors.Is(err, ErrMPD) {
		t.Errorf("SongCover() without cover error = %v, want ErrNoCover only", err)
	}
	if want := []string{"readpicture a.flac 0", "albumart a.flac 0"}; !slices.Equal(f.sent()[1:], want) {
		t.Errorf("commands = %v, want %v after binarylimit", f.sent(), want)
	}

	f.refuseCovers = true
	if _, err := client.SongCover("a.flac"); !errors.Is(err, ErrMPD) || errors.Is(err, ErrNoCover) {
		t.Errorf("SongCover() refused error = %v, want ErrMPD only", err)
	}

	conn, err := NewMPDConnection("tcp", "127.0.0.1:1", time.Second, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewReconnectingMPDClient(t.Context(), conn).SongCover("a.flac"); !errors.Is(err, ErrMPD) {
		t.Errorf("SongCover() without MPD error = %v, want ErrMPD", err)
	}
}

// Reading a cover leaves the shared connection to the other actions.
func TestSongCoverWhileBusy(t *testing.T) {
	f := newFakeMPD()
	f.covers = map[string][]byte{"a.flac": []byte("image")}
	client := f.start(t)
	client.mu.Lock()
	defer client.mu.Unlock()

	done := make(chan error, 1)
	go func() {
		_, err := client.SongCover("a.flac")
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("SongCover() waits for the shared connection")
	}
}
