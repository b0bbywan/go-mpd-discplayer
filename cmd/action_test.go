package cmd

import (
	"context"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/b0bbywan/go-mpd-discplayer/internal/playertest"
	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
)

func TestExecuteAction(t *testing.T) {
	notADrive := filepath.Join(t.TempDir(), "sr0")
	tests := []struct {
		name    string
		action  Action
		want    []string
		wantErr bool
	}{
		{"disc play", Action{Name: ActionDiscPlay, Device: "/dev/sr1"}, []string{"GetFolders", "StartDiscPlayback /dev/sr1"}, false},
		{"disc stop", Action{Name: ActionDiscStop}, []string{"StopIfPlaying cdda:// .disc-cuer/"}, false},
		{"disc clear", Action{Name: ActionDiscClear}, []string{"StopAndRemove cdda:// .disc-cuer/"}, false},
		{"disc eject", Action{Name: ActionDiscEject, Device: notADrive}, []string{"StopAndRemove cdda:// .disc-cuer/"}, true},
		{"mount list", Action{Name: ActionMountList}, []string{"USBMounts"}, false},
		{"mount play", Action{Name: ActionMountPlay, Mount: "MYUSB"}, []string{"USBMounts", "StartUSBPlayback MYUSB"}, false},
		{"mount stop", Action{Name: ActionMountStop, Mount: "MYUSB"}, []string{"USBMounts", "StopIfPlaying MYUSB/"}, false},
		{"mount clear", Action{Name: ActionMountClear, Mount: "MYUSB"}, []string{"USBMounts", "StopAndRemove MYUSB/"}, false},
		{"mount eject", Action{Name: ActionMountEject, Mount: "MYUSB"}, []string{"USBMounts", "StopAndRemove MYUSB/", "Unmount MYUSB"}, false},
		// An unknown mount is rejected before touching the player
		{"mount play unknown", Action{Name: ActionMountPlay, Mount: "NAS"}, []string{"USBMounts"}, true},
		{"mount stop unknown", Action{Name: ActionMountStop, Mount: "NAS"}, []string{"USBMounts"}, true},
		{"mount clear unknown", Action{Name: ActionMountClear, Mount: "NAS"}, []string{"USBMounts"}, true},
		{"mount eject unknown", Action{Name: ActionMountEject, Mount: "MYUSB2"}, []string{"USBMounts"}, true},
		{"stream play", Action{Name: ActionStreamPlay, URL: "http://radio/stream"}, []string{"StartPlayback http://radio/stream"}, false},
		{"play", Action{Name: ActionPlay}, []string{"Play"}, false},
		{"pause", Action{Name: ActionPause}, []string{"Pause"}, false},
		{"next", Action{Name: ActionNext}, []string{"Next"}, false},
		{"previous", Action{Name: ActionPrevious}, []string{"Previous"}, false},
		{"stop", Action{Name: ActionStop}, []string{"Stop"}, false},
		{"status", Action{Name: ActionStatus}, []string{"Status"}, false},
		{"unknown", Action{Name: "rewind"}, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &playertest.Client{Mounts: []mpdplayer.Mount{{Name: "MYUSB", Storage: "udisks://x"}}}
			err := ExecuteAction(context.Background(), playertest.NewUnready(client, nil, nil), io.Discard, tt.action)
			if (err != nil) != tt.wantErr {
				t.Errorf("error = %v, wantErr %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(client.Calls, tt.want) {
				t.Errorf("client calls = %v, want %v", client.Calls, tt.want)
			}
		})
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
			client := &playertest.Client{FoldersErr: playertest.ErrFake, Fail: map[string]bool{"StopAndRemove": true}}
			// The eject itself fails on a path that is not a drive
			if err := ExecuteAction(context.Background(), playertest.NewUnready(client, nil, nil), io.Discard, Action{Name: tt.action, Device: notADrive}); err == nil {
				t.Error("error = nil")
			}
			if !reflect.DeepEqual(client.Calls, tt.want) {
				t.Errorf("client calls = %v, want %v", client.Calls, tt.want)
			}
		})
	}
}

func TestPrintMounts(t *testing.T) {
	client := &playertest.Client{Mounts: []mpdplayer.Mount{
		{Name: "MYUSB", Storage: "udisks://a"},
		{Name: "OTHER", Storage: "udisks://b"},
	}}
	var out strings.Builder
	if err := ExecuteAction(context.Background(), playertest.NewUnready(client, nil, nil), &out, Action{Name: ActionMountList}); err != nil {
		t.Fatal(err)
	}
	if want := "MYUSB\tudisks://a\nOTHER\tudisks://b\n"; out.String() != want {
		t.Errorf("output = %q, want %q", out.String(), want)
	}
}

func ptr(f float64) *float64 { return &f }

func TestPrintStatus(t *testing.T) {
	usb := []mpdplayer.Mount{{Name: "MUSIC", Storage: "udisks://a"}}
	tests := []struct {
		name     string
		playback mpdplayer.Playback
		mounts   []mpdplayer.Mount
		want     string
	}{
		{"disc", mpdplayer.Playback{State: "play", Source: mpdplayer.SourceDisc,
			Title: "Bruxelles", Artist: "Benabar", Album: "Reprise des negociations",
			Position: 4, Length: 12, Elapsed: ptr(102.3), Duration: ptr(224)}, usb,
			"state: play\nsource: disc\ntitle: Bruxelles\nartist: Benabar\nalbum: Reprise des negociations\n" +
				"position: 4\nlength: 12\nelapsed: 102.3\nduration: 224\nmounts: MUSIC\tudisks://a\n"},
		{"mount", mpdplayer.Playback{State: "pause", Source: mpdplayer.SourceMount, Mount: "MUSIC",
			Position: 1, Length: 1, Elapsed: ptr(0)}, usb,
			"state: pause\nsource: mount\nmount: MUSIC\nposition: 1\nlength: 1\nelapsed: 0\nmounts: MUSIC\tudisks://a\n"},
		{"stream", mpdplayer.Playback{State: "play", Source: mpdplayer.SourceStream, URL: "https://radio/live",
			Title: "Live", Name: "Radio", Position: 1, Length: 1, Elapsed: ptr(12)}, nil,
			"state: play\nsource: stream\ntitle: Live\nname: Radio\nurl: https://radio/live\nposition: 1\nlength: 1\nelapsed: 12\n"},
		{"stopped", mpdplayer.Playback{State: "stop"}, nil, "state: stop\nlength: 0\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &playertest.Client{Current: tt.playback, Mounts: tt.mounts}
			var out strings.Builder
			if err := ExecuteAction(context.Background(), playertest.NewUnready(client, nil, nil), &out, Action{Name: ActionStatus}); err != nil {
				t.Fatal(err)
			}
			if out.String() != tt.want {
				t.Errorf("output =\n%s\nwant\n%s", out.String(), tt.want)
			}
		})
	}
}
