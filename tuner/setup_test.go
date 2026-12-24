package tuner

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/b0bbywan/go-disc-cuer/cue"

	"github.com/b0bbywan/go-mpd-discplayer/hwcontrol/detect"
	"github.com/b0bbywan/go-mpd-discplayer/internal/playertest"
	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
	"github.com/b0bbywan/go-mpd-discplayer/player"
	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

// newUnreadyTuner is a tuner MPD has not answered yet. It gets cuer once MPD
// has.
func newUnreadyTuner(t *testing.T, client *fakeClient, cuer player.Cuer) *Tuner {
	t.Helper()
	p := playertest.NewUnready(client, cuer, &fakeMounter{RelPath: "KEY"}, noTrackCount(t))
	return New(context.Background(), p, nil, "")
}

func TestTunerSetsUpOnFirstConnection(t *testing.T) {
	playlists := t.TempDir()
	if err := webradios.NewFile(playlists).Write([]webradios.Webradio{radioA}); err != nil {
		t.Fatal(err)
	}
	client := &fakeClient{Folders: mpdplayer.Folders{Music: "/music", Playlists: playlists}}
	tu := newUnreadyTuner(t, client, nil)
	watch := tu.mpdWatch()

	watch.Connected()
	// The folders first: building the mounter clears the stale mounts
	assertCalls(t, client, "GetFolders", "USBMounts", "Playback")
	assertWebradios(t, tu, radioA)

	client.Calls = nil
	watch.Connected()
	assertCalls(t, client, "USBMounts", "Playback")
}

// The watch stays connected when the setup fails, on the other connection: no
// other Connected would come.
func TestTunerSetupRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := &fakeClient{}
		failed := false
		tu := New(context.Background(), player.New(player.Config{
			Client:  client,
			NewCuer: func(string) player.Cuer { return nil },
			NewMounter: func(string) (player.Mounter, error) {
				if !failed {
					failed = true
					return nil, errFake
				}
				return &fakeMounter{}, nil
			},
		}), nil, "")
		done := make(chan struct{})
		go func() {
			defer close(done)
			tu.mpdWatch().Connected()
		}()
		synctest.Wait()
		if tu.isReady() {
			t.Fatal("ready although the setup failed")
		}
		<-done
		if !tu.isReady() {
			t.Error("not ready once the setup worked")
		}
		assertCalls(t, client, "GetFolders", "GetFolders", "USBMounts", "Playback")
	})
}

// The devices plugged in while MPD is awaited are handled once it answers: a
// disc then plays, with its metadata.
func TestDevicesWaitForMPD(t *testing.T) {
	added := detect.DeviceEvent{Type: detect.DeviceAdded, Device: fakeDevice{detect.DeviceDisc}}
	removed := detect.DeviceEvent{Type: detect.DeviceRemoved, Device: fakeDevice{detect.DeviceDisc}}
	play := "StartDiscPlayback " + fakePath(detect.DeviceDisc) + " /cache/x/playlist.cue"
	tests := []struct {
		name   string
		events []detect.DeviceEvent
		want   []string
	}{
		{"inserted", []detect.DeviceEvent{added}, []string{play}},
		{"removed meanwhile", []detect.DeviceEvent{added, removed}, []string{"StopAndRemove cdda:// .disc-cuer/"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client := &fakeClient{}
				cuer := &fakeCuer{Res: &cue.Result{ID: "x", CuePath: "/cache/x/playlist.cue"}}
				tu := newUnreadyTuner(t, client, cuer)
				events, finish := startRun(t, tu)
				for _, ev := range tt.events {
					events <- ev
				}
				synctest.Wait()
				assertCalls(t, client)
				if cuer.Calls != nil {
					t.Errorf("cuer calls before MPD = %v, want none", cuer.Calls)
				}

				tu.mpdWatch().Connected()
				finish()
				assertCalls(t, client, append([]string{"GetFolders", "USBMounts", "Playback"}, tt.want...)...)
			})
		})
	}
}

func TestRunStopsWhileWaitingForMPD(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	runUntilDone(t, New(ctx, player.New(player.Config{}), nil, ""), make(chan detect.DeviceEvent))
}

// Played before MPD answers, the disc would be kept without its metadata.
func TestPlayDiscBeforeMPD(t *testing.T) {
	client := &fakeClient{}
	tu := newUnreadyTuner(t, client, nil)
	if err := tu.PlayDisc(testDrive); !errors.Is(err, mpdplayer.ErrMPD) {
		t.Errorf("PlayDisc() error = %v, want ErrMPD", err)
	}
	assertDisc(t, tu, nil)
	assertCalls(t, client)
}

func TestSetupForOneAction(t *testing.T) {
	client := &fakeClient{FoldersErr: mpdplayer.ErrMPD}
	tu := newUnreadyTuner(t, client, &fakeCuer{Res: testResult})
	if err := tu.Setup(); !errors.Is(err, mpdplayer.ErrMPD) {
		t.Errorf("Setup() error = %v without MPD, want ErrMPD", err)
	}
	if tu.isReady() {
		t.Error("ready although the setup failed")
	}

	client.FoldersErr = nil
	if err := tu.Setup(); err != nil {
		t.Fatal(err)
	}
	if err := tu.PlayDisc(testDrive); err != nil {
		t.Errorf("PlayDisc() error = %v", err)
	}
	assertCalls(t, client, "GetFolders", "GetFolders", "StartDiscPlayback /dev/sr1 /cache/9c0bf40c/playlist.cue")
}

// The web API runs while the player is set up: the race detector tells of an
// action reading it before the tuner is ready.
func TestActionsBeforeMPD(t *testing.T) {
	tu := newUnreadyTuner(t, &fakeClient{Folders: mpdplayer.Folders{Playlists: t.TempDir()}}, &fakeCuer{})
	actions := map[string]func() error{
		"add webradio":  func() error { _, err := tu.AddWebradio(radioA); return err },
		"play webradio": func() error { return tu.PlayWebradio(radioA.ID()) },
		"disc cover":    func() error { _, err := tu.DiscCover("x"); return err },
	}
	for name, action := range actions {
		if err := action(); !errors.Is(err, mpdplayer.ErrMPD) {
			t.Errorf("%s: error = %v, want ErrMPD", name, err)
		}
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		tu.mpdWatch().Connected()
	}()
	for !tu.isReady() {
		for _, action := range actions {
			_ = action()
		}
	}
	<-done
	if _, err := tu.AddWebradio(radioB); err != nil {
		t.Errorf("AddWebradio() error = %v once ready", err)
	}
}
