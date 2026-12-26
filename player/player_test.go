package player_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/b0bbywan/go-disc-cuer/cue"

	"github.com/b0bbywan/go-mpd-discplayer/internal/playertest"
	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
	"github.com/b0bbywan/go-mpd-discplayer/player"
	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

func TestActions(t *testing.T) {
	notADrive := filepath.Join(t.TempDir(), "sr0")
	tests := []struct {
		name    string
		action  func(p *player.Player) error
		want    []string
		wantErr bool
	}{
		{"PlayDisc", func(p *player.Player) error { return p.PlayDisc(context.Background(), "/dev/sr1") }, []string{"StartDiscPlayback /dev/sr1"}, false},
		{"PlayStream", func(p *player.Player) error { return p.PlayStream("http://radio/stream") }, []string{"StartPlayback http://radio/stream"}, false},
		{"Stop", (*player.Player).Stop, []string{"Stop"}, false},
		{"StopDisc", (*player.Player).StopDisc, []string{"StopIfPlaying cdda:// .disc-cuer/"}, false},
		{"ClearDisc", (*player.Player).ClearDisc, []string{"StopAndRemove cdda:// .disc-cuer/"}, false},
		// Playback is stopped before ejecting, even when the eject fails
		{"EjectDisc", func(p *player.Player) error { return p.EjectDisc(notADrive) }, []string{"StopAndRemove cdda:// .disc-cuer/"}, true},
		// The mounts are left to the caller to check
		{"PlayMount", func(p *player.Player) error { return p.PlayMount(context.Background(), "MYUSB") }, []string{"StartUSBPlayback MYUSB"}, false},
		{"StopMount", func(p *player.Player) error { return p.StopMount("MYUSB") }, []string{"StopIfPlaying MYUSB/"}, false},
		{"ClearMount", func(p *player.Player) error { return p.ClearMount("MYUSB") }, []string{"StopAndRemove MYUSB/"}, false},
		{"EjectMount", func(p *player.Player) error { return p.EjectMount("MYUSB") }, []string{"StopAndRemove MYUSB/", "Unmount MYUSB"}, false},
		{"UpdateMount", func(p *player.Player) error { return p.UpdateMount("MYUSB") }, []string{"UpdateDB MYUSB"}, false},
		{"CheckMount", func(p *player.Player) error { return p.CheckMount("MYUSB") }, []string{"USBMounts"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &playertest.Client{Mounts: []mpdplayer.Mount{{Name: "MYUSB", Storage: "udisks://x"}}}
			err := tt.action(playertest.New(client, nil, nil))
			if (err != nil) != tt.wantErr {
				t.Errorf("error = %v, wantErr %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(client.Calls, tt.want) {
				t.Errorf("client calls = %v, want %v", client.Calls, tt.want)
			}
		})
	}
}

func TestPlayDiscResolvesCue(t *testing.T) {
	tests := []struct {
		name string
		cuer player.Cuer
		want []string
	}{
		{"resolved", &playertest.Cuer{Res: &cue.Result{CuePath: "/cache/x/playlist.cue"}}, []string{"StartDiscPlayback /dev/sr1 /cache/x/playlist.cue"}},
		// Without a CUE sheet the tracks are played without metadata
		{"resolve error", &playertest.Cuer{Err: playertest.ErrFake}, []string{"StartDiscPlayback /dev/sr1"}},
		// An HTTP timeout is not the end of the context
		{"resolve timeout", &playertest.Cuer{Err: context.DeadlineExceeded}, []string{"StartDiscPlayback /dev/sr1"}},
		{"no cuer", nil, []string{"StartDiscPlayback /dev/sr1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &playertest.Client{}
			if err := playertest.New(client, tt.cuer, nil).PlayDisc(context.Background(), "/dev/sr1"); err != nil {
				t.Fatalf("PlayDisc() error = %v", err)
			}
			if !reflect.DeepEqual(client.Calls, tt.want) {
				t.Errorf("client calls = %v, want %v", client.Calls, tt.want)
			}
		})
	}
}

func TestPlayDiscCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	client := &playertest.Client{}
	p := playertest.New(client, &playertest.Cuer{Err: context.Canceled}, nil)
	if err := p.PlayDisc(ctx, "/dev/sr1"); !errors.Is(err, context.Canceled) {
		t.Errorf("PlayDisc() error = %v, want context.Canceled", err)
	}
	if len(client.Calls) != 0 {
		t.Errorf("client calls = %v, want none", client.Calls)
	}
}

func TestUnknownMountError(t *testing.T) {
	p := playertest.New(&playertest.Client{}, nil, nil)
	if err := p.CheckMount("MYUSB"); !errors.Is(err, mpdplayer.ErrUnknownMount) {
		t.Errorf("CheckMount() = %v, want ErrUnknownMount", err)
	}
}

func TestMountBeforeSetup(t *testing.T) {
	mounter := &playertest.Mounter{RelPath: "KEY"}
	p := playertest.NewUnready(&playertest.Client{}, nil, mounter)
	if _, err := p.MountUSB(context.Background(), nil); err == nil {
		t.Error("MountUSB() error = nil before SetupFolders")
	}
	if _, err := p.UnmountUSB(nil); err == nil {
		t.Error("UnmountUSB() error = nil before SetupFolders")
	}
	if err := p.SetupFolders(); err != nil {
		t.Fatal(err)
	}
	if name, err := p.MountUSB(context.Background(), nil); err != nil || name != "KEY" {
		t.Errorf("MountUSB() = %q, %v, want KEY", name, err)
	}
}

func TestDiscCover(t *testing.T) {
	cuer := &playertest.Cuer{CacheDir: t.TempDir()}
	cover := cuer.CoverPath("9c0bf40c")
	if err := os.MkdirAll(filepath.Dir(cover), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cover, []byte("jpeg"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := playertest.New(&playertest.Client{}, cuer, nil)

	got, err := p.DiscCover("9c0bf40c")
	if err != nil || got != cover {
		t.Errorf("DiscCover() = %q, %v, want %q", got, err, cover)
	}
	if _, err := p.DiscCover("00000000"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("DiscCover() of a disc without cover error = %v, want fs.ErrNotExist", err)
	}
}

func TestWithoutCueCache(t *testing.T) {
	p := playertest.New(&playertest.Client{}, nil, nil)
	if _, err := p.DiscCover("9c0bf40c"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("DiscCover() error = %v, want fs.ErrNotExist", err)
	}
	if modTime := p.CoverModTime("9c0bf40c"); !modTime.IsZero() {
		t.Errorf("CoverModTime() = %v, want none", modTime)
	}
	if _, err := p.CachedDisc("9c0bf40c"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("CachedDisc() error = %v, want fs.ErrNotExist", err)
	}
	if id := p.QueuedDiscID(mpdplayer.QueuedDisc{CuePath: "/cache/9c0bf40c/playlist.cue"}); id != "" {
		t.Errorf("QueuedDiscID() = %q, want none", id)
	}
}

// Over TCP, MPD answers without telling its folders.
func TestSetupFoldersUnknown(t *testing.T) {
	var libraries []string
	p := player.New(player.Config{
		Client: &playertest.Client{},
		NewCuer: func(library string) player.Cuer {
			libraries = append(libraries, library)
			return &playertest.Cuer{}
		},
		NewMounter: func(string) (player.Mounter, error) { return &playertest.Mounter{}, nil },
	})
	if err := p.SetupFolders(); err != nil {
		t.Fatal(err)
	}
	if want := []string{player.DefaultMusicFolder}; !slices.Equal(libraries, want) {
		t.Errorf("cuer built in %q, want %q", libraries, want)
	}
	if _, err := p.ReadWebradios(); !errors.Is(err, webradios.ErrNoFolder) {
		t.Errorf("ReadWebradios() error = %v, want ErrNoFolder", err)
	}
	if err := p.WriteWebradios(nil); !errors.Is(err, webradios.ErrNoFolder) {
		t.Errorf("WriteWebradios() error = %v, want ErrNoFolder", err)
	}
}

func TestCloseWithoutServices(t *testing.T) {
	player.New(player.Config{}).Close() // must not panic
}
