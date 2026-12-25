package cmd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/spf13/viper"

	"github.com/b0bbywan/go-disc-cuer/cue"

	"github.com/b0bbywan/go-mpd-discplayer/hwcontrol/detect"
	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
	"github.com/b0bbywan/go-mpd-discplayer/state"
)

// Over TCP, MPD answers without telling its folders.
func TestSetupFoldersUnknown(t *testing.T) {
	p := newTestPlayer(&fakeClient{}, &fakeMounter{})
	var libraries []string
	p.newCuer = func(library string) cueResolver {
		libraries = append(libraries, library)
		return &fakeCuer{}
	}
	if err := p.setupFolders(); err != nil {
		t.Fatal(err)
	}
	if want := []string{defaultMpdFolder}; !slices.Equal(libraries, want) {
		t.Errorf("cuer built in %q, want %q", libraries, want)
	}
	if p.Webradios != "" {
		t.Errorf("webradios = %q, want none", p.Webradios)
	}
}

// newUnreadyTuner is a tuner MPD has not answered yet. It gets cuer once MPD
// has.
func newUnreadyTuner(t *testing.T, client *fakeClient, cuer cueResolver) *Tuner {
	t.Helper()
	noTrackCount(t)
	p := &Player{
		Client:     client,
		newCuer:    func(string) cueResolver { return cuer },
		newMounter: func(string) (deviceMounter, error) { return &fakeMounter{relPath: "KEY"}, nil },
	}
	tu := NewTuner(context.Background(), func() {}, p)
	tu.discFile = ""
	return tu
}

func TestTunerSetsUpOnFirstConnection(t *testing.T) {
	playlists := t.TempDir()
	if err := state.NewWebradioFile(playlists).Write([]state.Webradio{radioA}); err != nil {
		t.Fatal(err)
	}
	client := &fakeClient{folders: mpdplayer.Folders{Music: "/music", Playlists: playlists}}
	tu := newUnreadyTuner(t, client, nil)
	watch := tu.mpdWatch()

	watch.Connected()
	// The folders first: building the mounter clears the stale mounts
	assertCalls(t, client, "GetFolders", "USBMounts", "Playback")
	assertWebradios(t, tu, radioA)

	client.calls = nil
	watch.Connected()
	assertCalls(t, client, "USBMounts", "Playback")
}

// The watch stays connected when the setup fails, on the other connection: no
// other Connected would come.
func TestTunerSetupRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := &fakeClient{}
		tu := newUnreadyTuner(t, client, nil)
		newMounter, failed := tu.player.newMounter, false
		tu.player.newMounter = func(library string) (deviceMounter, error) {
			if !failed {
				failed = true
				return nil, errFake
			}
			return newMounter(library)
		}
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
				cuer := &fakeCuer{res: &cue.Result{ID: "x", CuePath: "/cache/x/playlist.cue"}}
				tu := newUnreadyTuner(t, client, cuer)
				events, finish := startRun(t, tu)
				for _, ev := range tt.events {
					events <- ev
				}
				synctest.Wait()
				assertCalls(t, client)
				if cuer.calls != nil {
					t.Errorf("cuer calls before MPD = %v, want none", cuer.calls)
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
	runUntilDone(t, NewTuner(ctx, cancel, &Player{}), make(chan detect.DeviceEvent))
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

// The web API runs while the player is set up: the race detector tells of an
// action reading it before the tuner is ready.
func TestActionsBeforeMPD(t *testing.T) {
	tu := newUnreadyTuner(t, &fakeClient{folders: mpdplayer.Folders{Playlists: t.TempDir()}}, &fakeCuer{})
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

func TestExecuteActionWithoutMPD(t *testing.T) {
	notADrive := filepath.Join(t.TempDir(), "sr0")
	tests := []struct {
		action string
		want   []string
	}{
		// It fails before reading the disc
		{ActionDiscPlay, []string{"GetFolders"}},
		// The disc is ejected without asking for the folders
		{ActionDiscEject, []string{"StopAndRemove cdda:// .disc-cuer/"}},
	}
	for _, tt := range tests {
		t.Run(tt.action, func(t *testing.T) {
			client := &fakeClient{foldersErr: errFake, fail: map[string]bool{"StopAndRemove": true}}
			p := &Player{Client: client}
			// The eject itself fails on a path that is not a drive
			if err := p.ExecuteAction(context.Background(), io.Discard, Action{Name: tt.action, Device: notADrive}); err == nil {
				t.Error("error = nil")
			}
			assertCalls(t, client, tt.want...)
		})
	}
}

// serveMPD answers on the Unix socket at path as an MPD with these folders.
func serveMPD(t *testing.T, path string, folders mpdplayer.Folders) {
	t.Helper()
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				_, _ = fmt.Fprint(conn, "OK MPD 0.24.0\n")
				for in := bufio.NewScanner(conn); in.Scan(); {
					if strings.HasPrefix(in.Text(), "config") {
						_, _ = fmt.Fprintf(conn, "music_directory: %s\nplaylist_directory: %s\n", folders.Music, folders.Playlists)
					}
					_, _ = fmt.Fprint(conn, "OK\n")
				}
			}()
		}
	}()
}

// writeConfig makes conf the config of the test.
func writeConfig(t *testing.T, conf string) {
	t.Helper()
	viper.Reset()
	t.Cleanup(viper.Reset)
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".config", AppName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestNewPlayerBeforeMPD(t *testing.T) {
	const id = "900af30a"
	tests := []struct {
		name, extra, wantCache string
	}{
		{"cache in the library", "", "/music/.disc-cuer"},
		{"library configured", "MPDLibraryFolder: /library\n", "/library/.disc-cuer"},
		{"cache configured", "cacheLocation: /cache\n", "/cache"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			socket := filepath.Join(t.TempDir(), "mpd.socket")
			writeConfig(t, fmt.Sprintf("MPDConnection:\n  Type: unix\n  Address: %s\n  ReconnectWait: 1\nAudioBackend: none\nMountConfig: symlink\n%s", socket, tt.extra))
			ctx, cancel := context.WithCancel(context.Background())
			p, err := NewPlayer(ctx, cancel)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(p.Close)
			if err := p.setupFolders(); !errors.Is(err, mpdplayer.ErrMPD) {
				t.Fatalf("setupFolders() error = %v before MPD, want ErrMPD", err)
			}
			if p.Cuer != nil || p.Mounter != nil || p.Webradios != "" {
				t.Fatalf("before MPD: cuer %v, mounter %v, webradios %q, want none", p.Cuer, p.Mounter, p.Webradios)
			}

			serveMPD(t, socket, mpdplayer.Folders{Music: "/music", Playlists: "/playlists"})
			if err := p.setupFolders(); err != nil {
				t.Fatal(err)
			}
			if got, want := p.Cuer.CuePath(id), filepath.Join(tt.wantCache, id, "playlist.cue"); got != want {
				t.Errorf("sheet = %s, want %s", got, want)
			}
			if got, want := p.Webradios, state.NewWebradioFile("/playlists"); got != want {
				t.Errorf("webradios = %q, want %q", got, want)
			}
		})
	}
}

// A wrong config is told at startup, not once MPD answers.
func TestNewPlayerInvalidMountConfig(t *testing.T) {
	writeConfig(t, "AudioBackend: none\nMountConfig: nfs\n")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := NewPlayer(ctx, cancel); err == nil {
		t.Error("NewPlayer() error = nil with an unknown MountConfig")
	}
}
