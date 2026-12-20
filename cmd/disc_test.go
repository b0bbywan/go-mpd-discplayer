package cmd

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/b0bbywan/go-disc-cuer/cue"
	"github.com/b0bbywan/go-disc-cuer/types"

	"github.com/b0bbywan/go-mpd-discplayer/hwcontrol/detect"
	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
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

// newDiscTestTuner returns a tuner with cuer and a disc file in a temporary
// directory.
func newDiscTestTuner(t *testing.T, client *fakeClient, cuer *fakeCuer) *Tuner {
	t.Helper()
	tu := newTestTuner(client, &fakeMounter{})
	tu.player.Cuer = cuer
	tu.discFile = state.DiscFile(filepath.Join(t.TempDir(), "disc.json"))
	return tu
}

// assertDiscFile checks the disc file holds want, or is missing for nil.
func assertDiscFile(t *testing.T, tu *Tuner, want *state.SavedDisc) {
	t.Helper()
	got, err := tu.discFile.Load()
	if want == nil {
		if !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("disc file = %+v (error %v), want none", got, err)
		}
		return
	}
	if err != nil || got != *want {
		t.Errorf("disc file = %+v (error %v), want %+v", got, err, *want)
	}
}

func seedDiscFile(t *testing.T, tu *Tuner, saved state.SavedDisc) {
	t.Helper()
	if err := tu.discFile.Save(saved); err != nil {
		t.Fatal(err)
	}
}

var savedDisc = &state.SavedDisc{ID: "9c0bf40c", Device: testDrive}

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
		wantFile *state.SavedDisc
		wantCall []string
		wantErr  error
	}{
		{"known", &fakeCuer{res: testResult}, testDrive, "", readyDisc, savedDisc,
			[]string{"StartDiscPlayback /dev/sr1 /cache/9c0bf40c/playlist.cue"}, nil},
		// The file of a previous disc never stands for this one
		{"unknown", &fakeCuer{err: errFake}, testDrive, "", unknownDisc, nil,
			[]string{"StartDiscPlayback /dev/sr1"}, nil},
		// The disc is in the drive all the same
		{"playback error", &fakeCuer{res: testResult}, testDrive, "StartDiscPlayback", readyDisc, savedDisc,
			[]string{"StartDiscPlayback /dev/sr1 /cache/9c0bf40c/playlist.cue"}, errFake},
		// No TOC: nothing to play, the disc of the state and its file stay
		{"empty drive", &fakeCuer{err: errFake}, emptyDrive, "", unknownDisc, &state.SavedDisc{ID: "old", Device: testDrive}, nil, detect.ErrNoDisc},
	}
	for _, tt := range tests {
		// The disc event and the API action keep the disc alike
		for _, via := range []string{"insert", "api"} {
			t.Run(tt.name+"_"+via, func(t *testing.T) {
				client := &fakeClient{fail: map[string]bool{tt.fail: true}}
				tu := newDiscTestTuner(t, client, tt.cuer)
				tu.store.SetDisc(unknownDisc)
				seedDiscFile(t, tu, state.SavedDisc{ID: "old", Device: testDrive})
				tt.cuer.onResolve = func() {
					assertDisc(t, tu, &state.Disc{Device: tt.drive, Status: state.Resolving})
				}

				var err error
				if via == "insert" {
					err = tu.playDisc(context.Background(), tt.drive)
				} else {
					err = tu.PlayDisc(tt.drive)
				}
				if tt.wantErr == nil && err != nil || tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
					t.Errorf("error = %v, want %v", err, tt.wantErr)
				}
				assertDisc(t, tu, tt.wantDisc)
				assertDiscFile(t, tu, tt.wantFile)
				assertCalls(t, client, tt.wantCall...)
			})
		}
	}
}

// noTrackCount fails the test when the TOC is read.
func noTrackCount(t *testing.T) {
	t.Helper()
	prev := readTrackCount
	readTrackCount = func(drive string) (int, error) {
		t.Errorf("TOC of %s read", drive)
		return 0, errFake
	}
	t.Cleanup(func() { readTrackCount = prev })
}

// canceledCuer returns a cuer whose context ends while it resolves the disc.
func canceledCuer(t *testing.T) (context.Context, *fakeCuer) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return ctx, &fakeCuer{err: context.Canceled, onResolve: cancel}
}

// The disc of the state and its file are left for the next start, and nothing
// plays: the disc is not an unknown one.
func TestPlayDiscCanceled(t *testing.T) {
	for _, via := range []string{"insert", "api"} {
		t.Run(via, func(t *testing.T) {
			noTrackCount(t)
			ctx, cuer := canceledCuer(t)
			client := &fakeClient{}
			tu := newDiscTestTuner(t, client, cuer)
			tu.ctx = ctx
			tu.store.SetDisc(readyDisc)
			seedDiscFile(t, tu, *savedDisc)

			var err error
			if via == "insert" {
				err = tu.playDisc(ctx, testDrive)
			} else {
				err = tu.PlayDisc(testDrive)
			}
			if !errors.Is(err, context.Canceled) {
				t.Errorf("error = %v, want context.Canceled", err)
			}
			assertDisc(t, tu, readyDisc)
			assertDiscFile(t, tu, savedDisc)
			assertCalls(t, client)
		})
	}
}

func TestPresentDiscCanceled(t *testing.T) {
	noTrackCount(t)
	ctx, cuer := canceledCuer(t)
	tu := newDiscTestTuner(t, &fakeClient{}, cuer)
	seedDiscFile(t, tu, *savedDisc)

	if err := tu.presentDisc(ctx, testDrive); !errors.Is(err, context.Canceled) {
		t.Errorf("presentDisc() error = %v, want context.Canceled", err)
	}
	assertDisc(t, tu, nil)
	assertDiscFile(t, tu, savedDisc)
}

// ctx may end once the disc is resolved, or while the TOC of an unknown one is
// read: nothing plays either.
func TestPlayDiscCanceledOnceResolved(t *testing.T) {
	for _, known := range []bool{true, false} {
		t.Run(fmt.Sprintf("known=%t", known), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cuer := &fakeCuer{err: errFake}
			if known {
				cuer = &fakeCuer{res: testResult, onResolve: cancel}
			}
			prev := readTrackCount
			readTrackCount = func(string) (int, error) {
				cancel()
				return 3, nil
			}
			t.Cleanup(func() { readTrackCount = prev })
			client := &fakeClient{}
			tu := newTestTuner(client, &fakeMounter{})
			tu.player.Cuer = cuer
			tu.store.SetDisc(readyDisc)

			if err := tu.playDisc(ctx, testDrive); !errors.Is(err, context.Canceled) {
				t.Errorf("error = %v, want context.Canceled", err)
			}
			assertDisc(t, tu, readyDisc)
			assertCalls(t, client)
		})
	}
}

func TestRemoveDisc(t *testing.T) {
	tests := []struct {
		name     string
		disc     *state.Disc
		removed  string
		wantDisc *state.Disc
		wantFile *state.SavedDisc
		wantCall []string
	}{
		{"its drive", readyDisc, testDrive, nil, nil, []string{"StopAndRemove cdda:// .disc-cuer/"}},
		// Ejecting an empty drive leaves the disc of another one playing
		{"another drive", readyDisc, "/dev/sr0", readyDisc, savedDisc, nil},
		// The disc may have come while the daemon was not watching
		{"no disc known", nil, testDrive, nil, nil, []string{"StopAndRemove cdda:// .disc-cuer/"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &fakeClient{}
			tu := newDiscTestTuner(t, client, &fakeCuer{})
			tu.store.SetDisc(tt.disc)
			seedDiscFile(t, tu, *savedDisc)

			if err := tu.removeDisc(tt.removed); err != nil {
				t.Fatalf("removeDisc() error = %v", err)
			}
			assertDisc(t, tu, tt.wantDisc)
			assertDiscFile(t, tu, tt.wantFile)
			assertCalls(t, client, tt.wantCall...)
		})
	}
}

func TestPresentDisc(t *testing.T) {
	playing := mpdplayer.Playback{State: "play", Source: mpdplayer.SourceDisc}
	// The queue MPD loaded from the cached sheet of testInfo
	loaded := mpdplayer.QueuedDisc{
		CuePath: "/cache/9c0bf40c/playlist.cue",
		Album:   "Reprise des negociations", Artist: "Benabar", Date: "2005", Genre: "Chanson",
		Tracks: []string{"Le diner", "Bruxelles"},
	}
	// The same, from MPD before 0.24, which does not tell the sheet it loaded
	untold := loaded
	untold.CuePath = ""
	taggedDisc := &state.Disc{
		Device: testDrive, Status: state.Ready,
		Album: "Reprise des negociations", Artist: "Benabar", Date: "2005", Genre: "Chanson",
		Tracks: []string{"Le diner", "Bruxelles"},
	}
	// An unknown disc, 2 tracks played from the drive, without titles
	cdda := mpdplayer.QueuedDisc{Tracks: []string{"", ""}}
	cddaDisc := &state.Disc{Device: testDrive, Status: state.Ready, Tracks: []string{"", ""}}
	inLibrary := loaded
	inLibrary.CuePath = ".disc-cuer/9c0bf40c/playlist.cue"
	foreign := loaded
	foreign.CuePath = "/elsewhere/9c0bf40c/playlist.cue"
	tests := []struct {
		name       string
		saved      *state.SavedDisc
		playback   mpdplayer.Playback
		queued     mpdplayer.QueuedDisc
		cachedErr  error
		failStatus bool
		failQueue  bool
		wantDisc   *state.Disc
		wantFile   *state.SavedDisc
		wantCuer   []string
		wantClient []string
		wantErr    bool
	}{
		{
			name:       "playing from the sheet MPD loaded: TOC left alone, file written",
			playback:   playing,
			queued:     loaded,
			wantDisc:   readyDisc,
			wantFile:   savedDisc,
			wantCuer:   []string{"Cached 9c0bf40c"},
			wantClient: []string{"Playback", "QueuedDisc"},
		},
		{
			name:       "playing from the sheet MPD loaded from its library",
			playback:   playing,
			queued:     inLibrary,
			wantDisc:   readyDisc,
			wantFile:   savedDisc,
			wantCuer:   []string{"Cached 9c0bf40c"},
			wantClient: []string{"Playback", "QueuedDisc"},
		},
		{
			name:       "paused from the sheet MPD loaded",
			playback:   mpdplayer.Playback{State: "pause", Source: mpdplayer.SourceDisc},
			queued:     loaded,
			wantDisc:   readyDisc,
			wantFile:   savedDisc,
			wantCuer:   []string{"Cached 9c0bf40c"},
			wantClient: []string{"Playback", "QueuedDisc"},
		},
		{
			name:       "MPD before 0.24: the sheet of the disc file, the queue holding its titles",
			saved:      savedDisc,
			playback:   playing,
			queued:     untold,
			wantDisc:   readyDisc,
			wantFile:   savedDisc,
			wantCuer:   []string{"Cached 9c0bf40c"},
			wantClient: []string{"Playback", "QueuedDisc"},
		},
		{
			name:       "MPD before 0.24 without disc file: read from the track tags",
			playback:   playing,
			queued:     untold,
			wantDisc:   taggedDisc,
			wantClient: []string{"Playback", "QueuedDisc"},
		},
		{
			name:       "disc file of another drive: read from the track tags",
			saved:      &state.SavedDisc{ID: "9c0bf40c", Device: "/dev/sr0"},
			playback:   playing,
			queued:     untold,
			wantDisc:   taggedDisc,
			wantClient: []string{"Playback", "QueuedDisc"},
		},
		{
			// A disc file left from a known disc never names an unknown one
			name:       "unknown disc played from the drive, stale disc file: no id",
			saved:      savedDisc,
			playback:   playing,
			queued:     cdda,
			wantDisc:   cddaDisc,
			wantCuer:   []string{"Cached 9c0bf40c"},
			wantClient: []string{"Playback", "QueuedDisc"},
		},
		{
			name:       "queue edited since the sheet was loaded: read from the track tags",
			playback:   playing,
			queued:     mpdplayer.QueuedDisc{CuePath: loaded.CuePath, Album: loaded.Album, Tracks: []string{"Le diner"}},
			wantDisc:   &state.Disc{Device: testDrive, Status: state.Ready, Album: "Reprise des negociations", Tracks: []string{"Le diner"}},
			wantCuer:   []string{"Cached 9c0bf40c"},
			wantClient: []string{"Playback", "QueuedDisc"},
		},
		{
			name:       "sheet loaded from outside the cache: read from the track tags",
			playback:   playing,
			queued:     foreign,
			wantDisc:   taggedDisc,
			wantClient: []string{"Playback", "QueuedDisc"},
		},
		{
			name:       "cached sheet gone: read from the track tags",
			playback:   playing,
			queued:     loaded,
			cachedErr:  errFake,
			wantDisc:   taggedDisc,
			wantCuer:   []string{"Cached 9c0bf40c"},
			wantClient: []string{"Playback", "QueuedDisc"},
		},
		{
			name:       "queue unreadable: device only",
			playback:   playing,
			failQueue:  true,
			wantDisc:   &state.Disc{Device: testDrive, Status: state.Ready},
			wantClient: []string{"Playback", "QueuedDisc"},
		},
		{
			// The disc file is not trusted when the disc does not play
			name:       "disc stopped: TOC read",
			saved:      &state.SavedDisc{ID: "old", Device: testDrive},
			playback:   mpdplayer.Playback{State: "stop", Source: mpdplayer.SourceDisc},
			wantDisc:   readyDisc,
			wantFile:   savedDisc,
			wantCuer:   []string{"Resolve /dev/sr1"},
			wantClient: []string{"Playback"},
		},
		{
			name:       "another source playing: TOC read",
			playback:   mpdplayer.Playback{State: "play", Source: mpdplayer.SourceStream},
			wantDisc:   readyDisc,
			wantFile:   savedDisc,
			wantCuer:   []string{"Resolve /dev/sr1"},
			wantClient: []string{"Playback"},
		},
		{
			// MPD started after the daemon: the disc file is kept for it
			name:       "MPD unreachable: TOC read",
			saved:      &state.SavedDisc{ID: "old", Device: testDrive},
			failStatus: true,
			wantDisc:   readyDisc,
			wantFile:   savedDisc,
			wantCuer:   []string{"Resolve /dev/sr1"},
			wantClient: []string{"Playback"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &fakeClient{playback: tt.playback, queued: tt.queued,
				fail: map[string]bool{"Playback": tt.failStatus, "QueuedDisc": tt.failQueue}}
			cuer := &fakeCuer{res: testResult, info: testInfo, cachedErr: tt.cachedErr}
			tu := newDiscTestTuner(t, client, cuer)
			if tt.saved != nil {
				seedDiscFile(t, tu, *tt.saved)
			}

			if err := tu.presentDisc(context.Background(), testDrive); (err != nil) != tt.wantErr {
				t.Errorf("presentDisc() error = %v, wantErr %v", err, tt.wantErr)
			}
			assertDisc(t, tu, tt.wantDisc)
			assertDiscFile(t, tu, tt.wantFile)
			if !reflect.DeepEqual(cuer.calls, tt.wantCuer) {
				t.Errorf("cuer calls = %v, want %v", cuer.calls, tt.wantCuer)
			}
			// Playback never starts at startup
			assertCalls(t, client, tt.wantClient...)
		})
	}
}

// writeCover writes the cover of the disc id in the cache of cuer, modified
// at modTime.
func writeCover(t *testing.T, cuer *fakeCuer, id string, modTime time.Time) string {
	t.Helper()
	cuer.cacheDir = t.TempDir()
	cover := cuer.CoverPath(id)
	if err := os.MkdirAll(filepath.Dir(cover), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cover, []byte("jpeg"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(cover, modTime, modTime); err != nil {
		t.Fatal(err)
	}
	return cover
}

func TestKeepDiscCover(t *testing.T) {
	modTime := time.Date(2026, 10, 24, 17, 46, 2, 0, time.UTC)
	cuer := &fakeCuer{res: testResult}
	writeCover(t, cuer, "9c0bf40c", modTime)
	tu := newDiscTestTuner(t, &fakeClient{}, cuer)

	if err := tu.playDisc(context.Background(), testDrive); err != nil {
		t.Fatal(err)
	}
	if got := tu.State().Disc.CoverModTime; !got.Equal(modTime) {
		t.Errorf("CoverModTime = %v, want %v", got, modTime)
	}
	// The disc given is left as it is
	if !readyDisc.CoverModTime.IsZero() {
		t.Error("keepDisc() modified the disc it was given")
	}

	// Unknown disc: no id, no cover
	cuer.res, cuer.err = nil, errFake
	if err := tu.playDisc(context.Background(), testDrive); err != nil {
		t.Fatal(err)
	}
	if got := tu.State().Disc.CoverModTime; !got.IsZero() {
		t.Errorf("CoverModTime of an unknown disc = %v, want none", got)
	}
}

func TestDiscCover(t *testing.T) {
	cuer := &fakeCuer{}
	cover := writeCover(t, cuer, "9c0bf40c", time.Now())
	p := newTestPlayer(&fakeClient{}, &fakeMounter{})
	p.Cuer = cuer

	got, err := p.DiscCover("9c0bf40c")
	if err != nil || got != cover {
		t.Errorf("DiscCover() = %q, %v, want %q", got, err, cover)
	}
	if _, err := p.DiscCover("00000000"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("DiscCover() of a disc without cover error = %v, want fs.ErrNotExist", err)
	}
	p.Cuer = nil
	if _, err := p.DiscCover("9c0bf40c"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("DiscCover() without cue cache error = %v, want fs.ErrNotExist", err)
	}
}
