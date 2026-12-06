package cmd

import (
	"errors"
	"reflect"
	"testing"

	"github.com/b0bbywan/go-disc-cuer/cue"
	"github.com/b0bbywan/go-disc-cuer/types"

	"github.com/b0bbywan/go-mpd-discplayer/hwcontrol/detect"
	"github.com/b0bbywan/go-mpd-discplayer/state"
)

const testDrive = "/dev/sr1"

var testInfo = &types.DiscInfo{
	Artist:      "Benabar",
	Title:       "Reprise des negociations",
	ReleaseDate: "2005",
	Genre:       "Chanson",
	Tracks:      []string{"Le diner", "Bruxelles"},
}

var testResult = &cue.Result{ID: "9c0bf40c", CuePath: "/cache/9c0bf40c/playlist.cue", Info: testInfo}

// readyDisc is the state of the disc of testInfo in testDrive.
var readyDisc = &state.Disc{
	ID:     "9c0bf40c",
	Device: testDrive,
	Status: state.Ready,
	Album:  "Reprise des negociations",
	Artist: "Benabar",
	Date:   "2005",
	Genre:  "Chanson",
	Tracks: []string{"Le diner", "Bruxelles"},
}

// unknownDisc is the state of a disc unknown to the metadata sources, in
// testDrive: its 3 tracks without titles.
var unknownDisc = &state.Disc{Device: testDrive, Status: state.Ready, Tracks: []string{"", "", ""}}

func newDiscTestTuner(client *fakeClient, cuer *fakeCuer) *Tuner {
	tu := newTestTuner(client, &fakeMounter{})
	tu.player.Cuer = cuer
	return tu
}

func assertDisc(t *testing.T, tu *Tuner, want *state.Disc) {
	t.Helper()
	if got := tu.State().Disc; !reflect.DeepEqual(got, want) {
		t.Errorf("disc = %+v, want %+v", got, want)
	}
}

// assertCalls checks the client calls, none standing for an empty list.
func assertCalls(t *testing.T, client *fakeClient, want ...string) {
	t.Helper()
	if len(client.calls) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(client.calls, want) {
		t.Errorf("client calls = %v, want %v", client.calls, want)
	}
}

func TestPlayDiscKeepsDisc(t *testing.T) {
	tests := []struct {
		name     string
		cuer     *fakeCuer
		drive    string
		fail     string
		wantDisc *state.Disc
		wantCall []string
		wantErr  error
	}{
		{"known", &fakeCuer{res: testResult}, testDrive, "", readyDisc,
			[]string{"StartDiscPlayback /dev/sr1 /cache/9c0bf40c/playlist.cue"}, nil},
		{"unknown", &fakeCuer{err: errFake}, testDrive, "", unknownDisc,
			[]string{"StartDiscPlayback /dev/sr1"}, nil},
		// The disc is in the drive all the same
		{"playback error", &fakeCuer{res: testResult}, testDrive, "StartDiscPlayback", readyDisc,
			[]string{"StartDiscPlayback /dev/sr1 /cache/9c0bf40c/playlist.cue"}, errFake},
		// No TOC: nothing to play, the disc of the state stays
		{"empty drive", &fakeCuer{err: errFake}, emptyDrive, "", unknownDisc, nil, detect.ErrNoDisc},
	}
	for _, tt := range tests {
		// The disc event and the API action keep the disc alike
		for _, via := range []string{"insert", "api"} {
			t.Run(tt.name+"_"+via, func(t *testing.T) {
				client := &fakeClient{fail: map[string]bool{tt.fail: true}}
				tu := newDiscTestTuner(client, tt.cuer)
				tu.setDisc(unknownDisc)
				tt.cuer.onResolve = func() {
					assertDisc(t, tu, &state.Disc{Device: tt.drive, Status: state.Resolving})
				}

				var err error
				if via == "insert" {
					err = tu.playDisc(tt.drive)
				} else {
					err = tu.PlayDisc(tt.drive)
				}
				if tt.wantErr == nil && err != nil || tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
					t.Errorf("error = %v, want %v", err, tt.wantErr)
				}
				assertDisc(t, tu, tt.wantDisc)
				assertCalls(t, client, tt.wantCall...)
			})
		}
	}
}

func TestRemoveDisc(t *testing.T) {
	tests := []struct {
		name     string
		disc     *state.Disc
		removed  string
		wantDisc *state.Disc
		wantCall []string
	}{
		{"its drive", readyDisc, testDrive, nil, []string{"StopAndRemove cdda:// .disc-cuer/"}},
		// Ejecting an empty drive leaves the disc of another one playing
		{"another drive", readyDisc, "/dev/sr0", readyDisc, nil},
		// The disc may have come while the daemon was not watching
		{"no disc known", nil, testDrive, nil, []string{"StopAndRemove cdda:// .disc-cuer/"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &fakeClient{}
			tu := newDiscTestTuner(client, &fakeCuer{})
			tu.setDisc(tt.disc)

			if err := tu.removeDisc(tt.removed); err != nil {
				t.Fatalf("removeDisc() error = %v", err)
			}
			assertDisc(t, tu, tt.wantDisc)
			assertCalls(t, client, tt.wantCall...)
		})
	}
}
