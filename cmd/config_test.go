package cmd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/viper"

	"github.com/b0bbywan/go-mpd-discplayer/api"
	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
	"github.com/b0bbywan/go-mpd-discplayer/webradios"
)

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
			defer cancel()
			p, err := NewPlayer(ctx)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(p.Close)
			if err := p.SetupFolders(); !errors.Is(err, mpdplayer.ErrMPD) {
				t.Fatalf("SetupFolders() error = %v before MPD, want ErrMPD", err)
			}
			// The id of a sheet of the cache only
			sheet := mpdplayer.QueuedDisc{CuePath: filepath.Join(tt.wantCache, id, "playlist.cue")}
			if got := p.QueuedDiscID(sheet); got != "" {
				t.Fatalf("QueuedDiscID() = %q before MPD, want none", got)
			}
			if _, err := p.ReadWebradios(); !errors.Is(err, webradios.ErrNoFolder) {
				t.Fatalf("ReadWebradios() error = %v before MPD, want ErrNoFolder", err)
			}

			playlists := t.TempDir()
			want := []webradios.Webradio{{URL: "https://radio.example/live", Name: "Radio"}}
			if err := webradios.NewFile(playlists).Write(want); err != nil {
				t.Fatal(err)
			}
			serveMPD(t, socket, mpdplayer.Folders{Music: "/music", Playlists: playlists})
			if err := p.SetupFolders(); err != nil {
				t.Fatal(err)
			}
			if got := p.QueuedDiscID(sheet); got != id {
				t.Errorf("QueuedDiscID(%s) = %q, want %s", sheet.CuePath, got, id)
			}
			if got, err := p.ReadWebradios(); err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("ReadWebradios() = %+v, %v, want %+v", got, err, want)
			}
		})
	}
}

func TestDaemonConfig(t *testing.T) {
	tests := []struct {
		name, conf    string
		wantAPI       *api.Config
		wantSchedules map[string]string
	}{
		{"default", "", nil, map[string]string{}},
		{"API enabled", "API:\n  Enabled: true\n", &api.Config{Bind: "127.0.0.1", Port: 8019}, map[string]string{}},
		{"API configured", "API:\n  Enabled: true\n  Bind: 0.0.0.0\n  Port: 0\n  Socket: /run/api.sock\n",
			&api.Config{Bind: "0.0.0.0", Socket: "/run/api.sock"}, map[string]string{}},
		{"schedule", "Schedule:\n  \"0 8 * * *\": http://radio.example/live\n", nil,
			map[string]string{"0 8 * * *": "http://radio.example/live"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			writeConfig(t, tt.conf)
			if err := readConfig(); err != nil {
				t.Fatal(err)
			}
			if got := apiConfig(); !reflect.DeepEqual(got, tt.wantAPI) {
				t.Errorf("apiConfig() = %+v, want %+v", got, tt.wantAPI)
			}
			if got := schedules(); !reflect.DeepEqual(got, tt.wantSchedules) {
				t.Errorf("schedules() = %v, want %v", got, tt.wantSchedules)
			}
		})
	}
}

// A wrong config is told at startup, not once MPD answers.
func TestNewPlayerInvalidMountConfig(t *testing.T) {
	writeConfig(t, "AudioBackend: none\nMountConfig: nfs\n")
	if _, err := NewPlayer(context.Background()); err == nil {
		t.Error("NewPlayer() error = nil with an unknown MountConfig")
	}
}
