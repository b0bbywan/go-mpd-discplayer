package ui

import (
	"reflect"
	"testing"
	"time"

	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
	"github.com/b0bbywan/go-mpd-discplayer/state"
	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

func seconds(s float64) *float64 { return &s }

func TestPlayerViewSource(t *testing.T) {
	tests := []struct {
		name string
		pb   *mpdplayer.Playback
		want playerView
	}{
		{"MPD unreachable", nil, playerView{Offline: true}},
		{"no song", &mpdplayer.Playback{State: "stop"}, playerView{Empty: true}},
		{"unknown disc", &mpdplayer.Playback{State: "pause", Source: mpdplayer.SourceDisc, File: "cdda:///2", Position: 2, Length: 9},
			playerView{Source: "Audio CD", Icon: "disc", Position: 2, Skip: true}},
		{"untagged file", &mpdplayer.Playback{State: "play", Source: mpdplayer.SourceMount, Mount: "KEY", File: "KEY/dir/a.mp3", Length: 1},
			playerView{Source: "USB", Icon: "usb", Mount: "KEY", Title: "a.mp3", Playing: true}},
		{"stream", &mpdplayer.Playback{State: "play", Source: mpdplayer.SourceStream, Name: "FIP", Title: "Song", Artist: "Artist", URL: "https://radio.example/live", Elapsed: seconds(3), Length: 1},
			playerView{Source: "Webradio", Icon: "radio", Title: "FIP", Details: "Artist · Song", Playing: true, Live: true,
				Webradio: webradios.Webradio{URL: "https://radio.example/live"}.ID()}},
		{"stream without name", &mpdplayer.Playback{State: "stop", Source: mpdplayer.SourceStream, URL: "https://radio.example/live", Length: 1},
			playerView{Source: "Webradio", Icon: "radio", Title: "radio.example", Stopped: true}},
		{"library, stopped", &mpdplayer.Playback{State: "stop", Source: mpdplayer.SourceLibrary, File: "a.flac", Title: "Song", Album: "Album", Length: 3},
			playerView{Source: "Library", Icon: "music", Title: "Song", Details: "Album", Stopped: true, Skip: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := newPlayerView(state.State{Playback: tt.pb}, time.Now())
			got.Cover = "" // TestPlaybackCoverURL of the API
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("newPlayerView() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestProgressView(t *testing.T) {
	at := time.Unix(1000, 0)
	now := at.Add(10 * time.Second)
	tests := []struct {
		name        string
		state       string
		elapsed     *float64
		duration    *float64
		wantElapsed string
		wantTicking bool
		wantPercent float64
	}{
		// The time since MPD was read counts only while it plays
		{"playing", "play", seconds(20), seconds(120), "0:30", true, 25},
		{"paused", "pause", seconds(30), seconds(120), "0:30", false, 25},
		{"past the end", "play", seconds(115), seconds(120), "2:00", true, 100},
		{"unknown duration", "play", seconds(60), nil, "1:10", true, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pb := mpdplayer.Playback{At: at, State: tt.state, Elapsed: tt.elapsed, Duration: tt.duration}
			p := newProgressView(pb, now)
			if p.ElapsedText() != tt.wantElapsed || p.Ticking != tt.wantTicking || p.Percent() != tt.wantPercent {
				t.Errorf("progress = %s, ticking %t, %v%%, want %s, %t, %v%%",
					p.ElapsedText(), p.Ticking, p.Percent(), tt.wantElapsed, tt.wantTicking, tt.wantPercent)
			}
		})
	}
	if p := newProgressView(mpdplayer.Playback{State: "play"}, now); p != nil {
		t.Errorf("progress = %+v without the time played, want none", p)
	}
}

// The state is on the medium the song comes from, unless stopped.
func TestPlayingState(t *testing.T) {
	view := func(pb mpdplayer.Playback) []string {
		st := state.State{
			Playback: &pb,
			Disc:     &state.Disc{Device: "/dev/sr0"},
			Mounts:   []mpdplayer.Mount{{Name: "A"}, {Name: "B"}},
		}
		mounts := newMountsView(st).Mounts
		return []string{newDiscView(st).Playing, mounts[0].Playing, mounts[1].Playing}
	}
	tests := []struct {
		name string
		pb   mpdplayer.Playback
		want []string
	}{
		{"disc", mpdplayer.Playback{State: "play", Source: mpdplayer.SourceDisc}, []string{"play", "", ""}},
		{"mount", mpdplayer.Playback{State: "pause", Source: mpdplayer.SourceMount, Mount: "B"}, []string{"", "", "pause"}},
		{"stopped", mpdplayer.Playback{State: "stop", Source: mpdplayer.SourceMount, Mount: "B"}, []string{"", "", ""}},
		{"library", mpdplayer.Playback{State: "play", Source: mpdplayer.SourceLibrary}, []string{"", "", ""}},
	}
	for _, tt := range tests {
		if got := view(tt.pb); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: states = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestWebradiosView(t *testing.T) {
	fip := webradios.Webradio{URL: "https://radio.example/fip", Name: "FIP", Country: "France", Genre: "Jazz", Image: "https://radio.example/fip.png"}
	other := webradios.Webradio{URL: "http://added.example/live", Image: "fip.webp"}
	st := state.State{
		Playback:  &mpdplayer.Playback{State: "pause", Source: mpdplayer.SourceStream, URL: fip.URL, Name: "FIP - the stream"},
		Webradios: []webradios.Webradio{fip, other},
	}
	want := webradiosView{Available: true, Webradios: []webradioView{
		{ID: fip.ID(), Name: "FIP", URL: fip.URL, Image: fip.Image, Details: "France · Jazz", Playing: "pause"},
		// Added by another client: no name, a logo that is not a URL
		{ID: other.ID(), Name: "added.example", URL: other.URL},
	}}
	if got := newWebradiosView(st); !reflect.DeepEqual(got, want) {
		t.Errorf("newWebradiosView() = %+v, want %+v", got, want)
	}
	// The name saved, not the one the stream sends
	if got := newPlayerView(st, time.Now()); got.Title != "FIP" || got.Cover != fip.Image {
		t.Errorf("player title %q, cover %q, want the name and logo of the webradio", got.Title, got.Cover)
	}
	// Played without being saved
	st.Webradios, st.Stream = nil, &fip
	if got := newPlayerView(st, time.Now()); got.Title != "FIP" || got.Cover != fip.Image {
		t.Errorf("player title %q, cover %q, want the name and logo of the webradio played", got.Title, got.Cover)
	}
	if got := newWebradiosView(state.State{}); got.Available {
		t.Error("webradios available without their playlist")
	}
}
