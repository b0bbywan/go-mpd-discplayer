// Package playertest has the fakes of what a player.Player drives, for the
// tests of the player and of what is built on it.
package playertest

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/jochenvg/go-udev"

	"github.com/b0bbywan/go-disc-cuer/cue"
	"github.com/b0bbywan/go-disc-cuer/types"

	"github.com/b0bbywan/go-mpd-discplayer/mpdplayer"
	"github.com/b0bbywan/go-mpd-discplayer/player"
)

// ErrFake is the error of the fakes told to fail.
var ErrFake = errors.New("fake error")

// Client records the MPD operations in Calls, as "name arg". Operations listed
// in Fail return ErrFake.
type Client struct {
	Calls  []string
	Fail   map[string]bool
	Mounts []mpdplayer.Mount
	// Current and Queued are what Playback and QueuedDisc return
	Current mpdplayer.Playback
	Queued  mpdplayer.QueuedDisc
	// Folders and FoldersErr are what GetFolders returns
	Folders    mpdplayer.Folders
	FoldersErr error
	// Reading, when set, is told of each read of the playback, which then
	// waits until Release is closed
	Reading chan<- struct{}
	Release <-chan struct{}
}

func (c *Client) record(name, arg string) error {
	call := name
	if arg != "" {
		call += " " + arg
	}
	c.Calls = append(c.Calls, call)
	if c.Fail[name] {
		return ErrFake
	}
	return nil
}

func (c *Client) StartDiscPlayback(ctx context.Context, device, cuePath string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return c.record("StartDiscPlayback", strings.TrimSpace(device+" "+cuePath))
}
func (c *Client) StartUSBPlayback(_ context.Context, label string) error {
	return c.record("StartUSBPlayback", label)
}
func (c *Client) StartPlayback(uri string) error { return c.record("StartPlayback", uri) }
func (c *Client) StartPlaylistEntry(name string, pos int) error {
	return c.record("StartPlaylistEntry", fmt.Sprintf("%s %d", name, pos))
}
func (c *Client) Play() error     { return c.record("Play", "") }
func (c *Client) Pause() error    { return c.record("Pause", "") }
func (c *Client) Next() error     { return c.record("Next", "") }
func (c *Client) Previous() error { return c.record("Previous", "") }
func (c *Client) Stop() error     { return c.record("Stop", "") }
func (c *Client) StopIfPlaying(prefixes ...string) error {
	return c.record("StopIfPlaying", strings.Join(prefixes, " "))
}
func (c *Client) StopAndRemove(prefixes ...string) error {
	return c.record("StopAndRemove", strings.Join(prefixes, " "))
}
func (c *Client) DiscPrefixes() []string { return []string{"cdda://", ".disc-cuer/"} }
func (c *Client) CueURIs(cuePath string) []string {
	return []string{".disc-cuer" + strings.TrimPrefix(cuePath, "/cache"), cuePath}
}
func (c *Client) Unmount(label string) error { return c.record("Unmount", label) }
func (c *Client) UpdateDB(uri string) error  { return c.record("UpdateDB", uri) }
func (c *Client) Disconnect()                { _ = c.record("Disconnect", "") }

func (c *Client) USBMounts() ([]mpdplayer.Mount, error) {
	return c.Mounts, c.record("USBMounts", "")
}

func (c *Client) Status() (mpdplayer.Status, error) {
	return mpdplayer.Status{Playback: c.Current, Mounts: c.Mounts}, c.record("Status", "")
}

func (c *Client) QueuedDisc() (mpdplayer.QueuedDisc, error) {
	return c.Queued, c.record("QueuedDisc", "")
}

func (c *Client) SongCover(uri string) ([]byte, error) {
	return []byte("image"), c.record("SongCover", uri)
}

func (c *Client) GetFolders(mpdplayer.Folders) (mpdplayer.Folders, error) {
	_ = c.record("GetFolders", "")
	return c.Folders, c.FoldersErr
}

// Watch returns at once, the tests calling the watch themselves.
func (c *Client) Watch(context.Context, mpdplayer.Watch) {}

// Playback records the names of the mounts it is given.
func (c *Client) Playback(mounts []mpdplayer.Mount) (mpdplayer.Playback, error) {
	names := make([]string, len(mounts))
	for i, m := range mounts {
		names[i] = m.Name
	}
	if c.Reading != nil {
		c.Reading <- struct{}{}
		<-c.Release
	}
	return c.Current, c.record("Playback", strings.Join(names, " "))
}

// Cuer resolves every disc to Res, or fails with Err, calling OnResolve first
// when set. Its cache, under CacheDir or else /cache, holds the sheet of Info,
// or none with CachedErr. It records in Calls the calls reading a drive or the
// sheets.
type Cuer struct {
	Res       *cue.Result
	Err       error
	OnResolve func()
	Info      *types.DiscInfo
	CachedErr error
	CacheDir  string
	Calls     []string
}

func (c *Cuer) Resolve(_ context.Context, opts cue.Options) (*cue.Result, error) {
	c.Calls = append(c.Calls, "Resolve "+opts.Device)
	if c.OnResolve != nil {
		c.OnResolve()
	}
	return c.Res, c.Err
}

func (c *Cuer) Cached(id string) (*types.DiscInfo, error) {
	c.Calls = append(c.Calls, "Cached "+id)
	return c.Info, c.CachedErr
}

func (c *Cuer) CuePath(id string) string {
	return filepath.Join(c.cache(), id, "playlist.cue")
}

func (c *Cuer) CoverPath(id string) string {
	return filepath.Join(c.cache(), id, "cover.jpg")
}

func (c *Cuer) cache() string {
	if c.CacheDir == "" {
		return "/cache"
	}
	return c.CacheDir
}

// Mounter mounts every device as RelPath, or fails with Err, recording the
// calls in Calls.
type Mounter struct {
	RelPath string
	Err     error
	Calls   []string
}

func (m *Mounter) Mount(context.Context, *udev.Device) (string, error) {
	m.Calls = append(m.Calls, "Mount")
	return m.RelPath, m.Err
}

func (m *Mounter) Unmount(*udev.Device) (string, error) {
	m.Calls = append(m.Calls, "Unmount")
	return m.RelPath, m.Err
}

// EmptyDrive is a drive without disc: its TOC cannot be read. Every other drive
// holds a disc of 3 tracks.
const EmptyDrive = "/dev/empty"

func trackCount(drive string) (int, error) {
	if drive == EmptyDrive {
		return 0, ErrFake
	}
	return 3, nil
}

// NewUnready returns a player whose folders are not set up yet. It gets cuer,
// nil for none, and mounter once they are. opts change its config.
func NewUnready(client player.Client, cuer player.Cuer, mounter player.Mounter, opts ...func(*player.Config)) *player.Player {
	cfg := player.Config{
		Client:     client,
		TrackCount: trackCount,
		NewCuer:    func(string) player.Cuer { return cuer },
		NewMounter: func(string) (player.Mounter, error) { return mounter, nil },
	}
	for _, opt := range opts {
		opt(&cfg)
	}
	return player.New(cfg)
}

// New returns a player whose folders are set up, client having recorded
// nothing yet.
func New(client *Client, cuer player.Cuer, mounter player.Mounter, opts ...func(*player.Config)) *player.Player {
	p := NewUnready(client, cuer, mounter, opts...)
	if err := p.SetupFolders(); err != nil {
		panic(err)
	}
	client.Calls = nil
	return p
}
