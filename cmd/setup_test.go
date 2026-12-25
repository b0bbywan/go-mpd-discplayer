package cmd

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/viper"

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

func TestNewPlayerFolders(t *testing.T) {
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
			serveMPD(t, socket, mpdplayer.Folders{Music: "/music", Playlists: "/playlists"})
			ctx, cancel := context.WithCancel(context.Background())
			p, err := NewPlayer(ctx, cancel)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(p.Close)
			if got, want := p.Cuer.CuePath(id), filepath.Join(tt.wantCache, id, "playlist.cue"); got != want {
				t.Errorf("sheet = %s, want %s", got, want)
			}
			if got, want := p.Webradios, state.NewWebradioFile("/playlists"); got != want {
				t.Errorf("webradios = %q, want %q", got, want)
			}
		})
	}
}

func TestNewPlayerInvalidMountConfig(t *testing.T) {
	writeConfig(t, "AudioBackend: none\nMountConfig: nfs\n")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := NewPlayer(ctx, cancel); err == nil {
		t.Error("NewPlayer() error = nil with an unknown MountConfig")
	}
}
